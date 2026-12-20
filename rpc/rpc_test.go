//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type testItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func assertErrCode(t *testing.T, err error, want errcode.Code) {
	t.Helper()
	got, ok := errcode.CodeOf(err)
	if !ok || got != want {
		t.Fatalf("errcode.CodeOf(%v) = (%q, %v), want (%q, true)", err, got, ok, want)
	}
}

func assertPanicCode(t *testing.T, want errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatalf("expected panic with %q, got none", want)
		}
		err, ok := rec.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T: %v", rec, rec)
		}
		assertErrCode(t, err, want)
	}()
	fn()
}

func TestRegistryValidationAndCompleteness(t *testing.T) {
	t.Run("invalid names", func(t *testing.T) {
		bad := []string{
			"",
			".leadingdot",
			"-leadingdash",
			"bad/slash",
			"bad space",
			strings.Repeat("a", 129),
		}
		for _, name := range bad {
			reg := NewRegistry()
			assertPanicCode(t, errcode.RPCInvalidName, func() {
				Query[string, string](reg, name)
			})
		}
	})

	t.Run("duplicate name", func(t *testing.T) {
		reg := NewRegistry()
		Query[string, string](reg, "users.get")
		assertPanicCode(t, errcode.RPCDupName, func() {
			Action[string, string](reg, "users.get")
		})
	})

	t.Run("missing handler panics on ValidateCompleteness", func(t *testing.T) {
		reg := NewRegistry()
		Query[string, string](reg, "items.get")
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			reg.ValidateCompleteness()
		})
	})

	t.Run("valid name at max length", func(t *testing.T) {
		reg := NewRegistry()
		name := "a" + strings.Repeat("b._-", 31) + "xyz" // 1 + 124 + 3 = 128
		q := Query[string, string](reg, name)
		Handle(reg, q, func(_ context.Context, in string) (string, error) {
			return in, nil
		})
		reg.ValidateCompleteness()
	})
}

func TestStatusError(t *testing.T) {
	err := Error(http.StatusUnprocessableEntity, "validation_failed", "invalid input",
		map[string]string{"email": "required"},
		map[string]string{"name": "too short"},
	)
	var se *StatusError
	if !errors.As(err, &se) {
		t.Fatalf("expected *StatusError, got %T", err)
	}
	if se.HTTPStatus() != http.StatusUnprocessableEntity {
		t.Fatalf("HTTPStatus got %d, want %d", se.HTTPStatus(), http.StatusUnprocessableEntity)
	}
	if got := se.FieldErrors(); got["email"] != "required" || got["name"] != "too short" {
		t.Fatalf("FieldErrors got %v", got)
	}
	if !strings.Contains(se.Error(), "validation_failed") {
		t.Fatalf("Error() got %q", se.Error())
	}
}

func TestHTTPHandlerSecurityLimitsAndErrors(t *testing.T) {
	reg := NewRegistry()
	getItem := Query[string, testItem](reg, "items.get", AllowGET(), MaxGETBytes(128))
	pubItem := Query[string, testItem](reg, "items.pub", AllowGET(), PublicCacheable())
	saveItem := Action[testItem, testItem](reg, "items.save", WithMaxBodyBytes(64))
	slowQuery := Query[string, string](reg, "items.slow", WithTimeout(20*time.Millisecond))
	boomQuery := Query[string, string](reg, "items.boom")
	errQuery := Query[string, string](reg, "items.statuserr")

	Handle(reg, getItem, func(_ context.Context, id string) (testItem, error) {
		return testItem{ID: id, Name: "Item-" + id}, nil
	})
	Handle(reg, pubItem, func(_ context.Context, id string) (testItem, error) {
		return testItem{ID: id, Name: "Pub-" + id}, nil
	})
	Handle(reg, saveItem, func(_ context.Context, in testItem) (testItem, error) {
		return in, nil
	})
	Handle(reg, slowQuery, func(ctx context.Context, _ string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
			return "ok", nil
		}
	})
	Handle(reg, boomQuery, func(_ context.Context, _ string) (string, error) {
		return "", errors.New("secret database password leaked")
	})
	Handle(reg, errQuery, func(_ context.Context, _ string) (string, error) {
		return "", Error(http.StatusBadRequest, "bad_item", "nope", map[string]string{"id": "invalid"})
	})

	var loggedMu sync.Mutex
	var loggedReqID string
	var loggedErr error

	h := reg.HTTPHandler(
		WithTrustedOrigins("https://trusted.example"),
		WithBuildID("build-123"),
		WithErrorLogger(func(reqID string, err error) {
			loggedMu.Lock()
			loggedReqID = reqID
			loggedErr = err
			loggedMu.Unlock()
		}),
	)

	srv := httptest.NewServer(h)
	defer srv.Close()

	t.Run("CSRF blocks cross-site POST with 403", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.save", strings.NewReader(`{"id":"1","name":"a"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status got %d, want 403", resp.StatusCode)
		}
		if got := resp.Header.Get("X-FW-Build"); got != "build-123" {
			t.Fatalf("X-FW-Build got %q, want build-123", got)
		}
	})

	t.Run("trusted origin allowed on POST", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.save", strings.NewReader(`{"id":"1","name":"a"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://trusted.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status got %d, want 200", resp.StatusCode)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control got %q, want no-store", got)
		}
	})

	t.Run("Content-Type validation rejects non-JSON POST", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.save", strings.NewReader(`{"id":"1"}`))
		req.Header.Set("Content-Type", "text/plain")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("status got %d, want 415", resp.StatusCode)
		}
	})

	t.Run("body over MaxBodyBytes returns 413", func(t *testing.T) {
		big := `{"id":"1","name":"` + strings.Repeat("x", 100) + `"}`
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.save", strings.NewReader(big))
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("status got %d, want 413", resp.StatusCode)
		}
	})

	t.Run("JSON depth > 64 rejected with 400", func(t *testing.T) {
		deep := strings.Repeat("[", 65) + "1" + strings.Repeat("]", 65)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.get", strings.NewReader(deep))
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status got %d, want 400", resp.StatusCode)
		}
	})

	t.Run("GET query Cache-Control private vs public and Sec-Fetch-Site", func(t *testing.T) {
		ctx := WithBaseURL(context.Background(), srv.URL)
		out, err := getItem.Call(ctx, "42")
		if err != nil || out.Name != "Item-42" {
			t.Fatalf("getItem.Call got (%v, %v)", out, err)
		}

		// Direct HTTP GET check for Cache-Control
		resp, err := srv.Client().Get(srv.URL + `/_fw/rpc/items.get?in=%227%22`)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != "private" {
			t.Fatalf("private Cache-Control got %q", got)
		}

		resp2, err := srv.Client().Get(srv.URL + `/_fw/rpc/items.pub?in=%227%22`)
		if err != nil {
			t.Fatal(err)
		}
		resp2.Body.Close()
		if got := resp2.Header.Get("Cache-Control"); got != "public" {
			t.Fatalf("public Cache-Control got %q", got)
		}

		// Cross-site GET blocked
		req, _ := http.NewRequest(http.MethodGet, srv.URL+`/_fw/rpc/items.get?in=%227%22`, nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp3, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp3.Body.Close()
		if resp3.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-site GET status got %d, want 403", resp3.StatusCode)
		}

		// GET on Action forbidden
		resp4, err := srv.Client().Get(srv.URL + `/_fw/rpc/items.save?in=%7B%7D`)
		if err != nil {
			t.Fatal(err)
		}
		resp4.Body.Close()
		if resp4.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET on Action status got %d, want 405", resp4.StatusCode)
		}
	})

	t.Run("sanitized 500 with request_id vs StatusError", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/items.boom", strings.NewReader(`"x"`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status got %d, want 500", resp.StatusCode)
		}
		if strings.Contains(string(body), "password") {
			t.Fatalf("internal error leaked to client: %s", body)
		}
		var parsed map[string]string
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed["code"] != "internal_error" || parsed["request_id"] == "" {
			t.Fatalf("unexpected sanitized body: %v", parsed)
		}
		loggedMu.Lock()
		gotID := loggedReqID
		gotErr := loggedErr
		loggedMu.Unlock()
		if gotID != parsed["request_id"] || gotErr == nil {
			t.Fatalf("expected server log with request_id=%q, got (%q, %v)", parsed["request_id"], gotID, gotErr)
		}

		// StatusError serializes fields
		ctx := WithBaseURL(context.Background(), srv.URL)
		_, err = errQuery.Call(ctx, "x")
		var se *StatusError
		if !errors.As(err, &se) || se.Code != "bad_item" || se.FieldErrors()["id"] != "invalid" {
			t.Fatalf("expected StatusError with fields, got %v", err)
		}
	})

	t.Run("timeout returns 504", func(t *testing.T) {
		ctx := WithBaseURL(context.Background(), srv.URL)
		_, err := slowQuery.Call(ctx, "x")
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusGatewayTimeout {
			t.Fatalf("expected 504 StatusError, got %v", err)
		}
	})
}

func TestSSRDispatchAndHeaderBuffer(t *testing.T) {
	reg := NewRegistry()
	var seenCalls []Call
	WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			seenCalls = append(seenCalls, *call)
			return next(ctx, call, in)
		}
	})

	loadUser := Query[string, string](reg, "user.load")
	saveUser := Action[string, string](reg, "user.save")

	Handle(reg, loadUser, func(ctx context.Context, id string) (string, error) {
		if err := ResponseHeader(ctx, "X-User", id); err != nil {
			return "", err
		}
		if err := SetCookie(ctx, &http.Cookie{Name: "sid", Value: "abc"}); err != nil {
			return "", err
		}
		return "User-" + id, nil
	})
	Handle(reg, saveUser, func(_ context.Context, in string) (string, error) {
		return in, nil
	})

	buf := NewSSRHeaderBuffer()
	req := httptest.NewRequest(http.MethodGet, "https://app.example.com/profile", nil)
	ctx := WithSSRDispatch(context.Background(), reg, req)
	ctx = WithSSRHeaders(ctx, buf, "app.example.com")

	out, err := loadUser.Call(ctx, "99")
	if err != nil || out != "User-99" {
		t.Fatalf("loadUser.Call got (%q, %v)", out, err)
	}
	if len(seenCalls) != 1 || !seenCalls[0].IsSSR || seenCalls[0].Name != "user.load" {
		t.Fatalf("middleware did not receive SSR Call: %+v", seenCalls)
	}

	// Action forbidden during SSR GET
	_, err = saveUser.Call(ctx, "bad")
	assertErrCode(t, err, errcode.RPCActionInSSR)

	// Flush buffered headers and cookies
	dst := make(http.Header)
	buf.FlushTo(dst)
	if !buf.Flushed() {
		t.Fatal("expected buffer to be marked flushed")
	}
	if got := dst.Get("X-User"); got != "99" {
		t.Fatalf("X-User got %q, want 99", got)
	}
	setCookie := dst.Get("Set-Cookie")
	if !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Lax") || !strings.Contains(setCookie, "Secure") {
		t.Fatalf("cookie missing security defaults: %q", setCookie)
	}

	// Post-flush SetCookie and ResponseHeader must return FW-SSR-HEADERS-FLUSHED
	assertErrCode(t, SetCookie(ctx, &http.Cookie{Name: "late", Value: "1"}), errcode.SSRHeadersFlushed)
	assertErrCode(t, ResponseHeader(ctx, "X-Late", "1"), errcode.SSRHeadersFlushed)

	// Localhost should NOT force Secure
	localBuf := NewSSRHeaderBuffer()
	localCtx := WithSSRHeaders(context.Background(), localBuf, "localhost:8080")
	if err := SetCookie(localCtx, &http.Cookie{Name: "dev", Value: "1"}); err != nil {
		t.Fatal(err)
	}
	localDst := make(http.Header)
	localBuf.FlushTo(localDst)
	if strings.Contains(localDst.Get("Set-Cookie"), "Secure") {
		t.Fatalf("localhost cookie should not force Secure: %q", localDst.Get("Set-Cookie"))
	}
}

func TestQueryCacheDedupSWRAndInvalidate(t *testing.T) {
	reg := NewRegistry()
	freshQ := Query[map[string]int, int](reg, "calc.fresh", WithStaleTime(time.Minute))
	swrQ := Query[string, int](reg, "calc.swr", WithSWR(5*time.Millisecond, time.Minute))
	noDedupQ := Query[string, int](reg, "calc.nodedup", WithNoDedup())

	t.Run("per-runtime isolation and staleTime", func(t *testing.T) {
		var calls atomic.Int32
		rt1Ctx, rt1Owner := rx.NewRootContext(context.Background())
		defer rt1Owner.Dispose()
		rt1Ctx = WithQueryCache(rt1Ctx)
		rt1Ctx = WithTransport(rt1Ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			n := int(calls.Add(1))
			*outPtr.(*int) = in.(map[string]int)["x"] + n
			return nil
		})

		rt2Ctx, rt2Owner := rx.NewRootContext(context.Background())
		defer rt2Owner.Dispose()
		rt2Ctx = WithQueryCache(rt2Ctx)
		rt2Ctx = WithTransport(rt2Ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			n := int(calls.Add(1))
			*outPtr.(*int) = in.(map[string]int)["x"] + n
			return nil
		})

		v1, err := freshQ.Call(rt1Ctx, map[string]int{"x": 10})
		if err != nil || v1 != 11 {
			t.Fatalf("rt1 first call got (%d, %v)", v1, err)
		}
		v1b, err := freshQ.Call(rt1Ctx, map[string]int{"x": 10})
		if err != nil || v1b != 11 || calls.Load() != 1 {
			t.Fatalf("rt1 cached call got (%d, %v), calls=%d", v1b, err, calls.Load())
		}

		// rt2 has its own isolated cache
		v2, err := freshQ.Call(rt2Ctx, map[string]int{"x": 10})
		if err != nil || v2 != 12 || calls.Load() != 2 {
			t.Fatalf("rt2 isolated call got (%d, %v), calls=%d", v2, err, calls.Load())
		}

		// Invalidate rt1
		freshQ.Invalidate(rt1Ctx, map[string]int{"x": 10})
		v1c, err := freshQ.Call(rt1Ctx, map[string]int{"x": 10})
		if err != nil || v1c != 13 {
			t.Fatalf("rt1 post-invalidate got (%d, %v)", v1c, err)
		}
	})

	t.Run("in-flight dedup and ref-counted cancellation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			started := make(chan struct{})
			release := make(chan struct{})

			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ctx = WithQueryCache(ctx)
			ctx = WithTransport(ctx, func(fctx context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
				calls.Add(1)
				close(started)
				select {
				case <-fctx.Done():
					return fctx.Err()
				case <-release:
					*outPtr.(*int) = 77
					return nil
				}
			})

			c1Ctx, c1Cancel := context.WithCancel(ctx)
			var wg sync.WaitGroup
			var r1, r2 int
			var e1, e2 error

			wg.Add(2)
			go func() {
				defer wg.Done()
				r1, e1 = swrQ.Call(c1Ctx, "k")
			}()
			<-started
			go func() {
				defer wg.Done()
				r2, e2 = swrQ.Call(ctx, "k")
			}()

			// Give caller 2 a moment to join inflight, then cancel caller 1 only.
			time.Sleep(15 * time.Millisecond)
			c1Cancel()
			close(release)
			wg.Wait()

			if !errors.Is(e1, context.Canceled) {
				t.Fatalf("caller 1 expected Canceled, got (%d, %v)", r1, e1)
			}
			if e2 != nil || r2 != 77 || calls.Load() != 1 {
				t.Fatalf("caller 2 expected (77, nil) with 1 transport call, got (%d, %v, calls=%d)", r2, e2, calls.Load())
			}
		})
	})

	t.Run("SWR returns stale immediately and revalidates in background", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ctx = WithQueryCache(ctx)
			ctx = WithTransport(ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
				*outPtr.(*int) = int(calls.Add(1))
				return nil
			})

			v1, err := swrQ.Call(ctx, "swr-key")
			if err != nil || v1 != 1 {
				t.Fatalf("initial SWR call got (%d, %v)", v1, err)
			}
			time.Sleep(15 * time.Millisecond) // past 5ms staleTime

			v2, err := swrQ.Call(ctx, "swr-key")
			if err != nil || v2 != 1 {
				t.Fatalf("stale SWR call should return 1 immediately, got (%d, %v)", v2, err)
			}

			// Wait for background revalidation
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				if calls.Load() >= 2 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if calls.Load() < 2 {
				t.Fatalf("expected background revalidation, calls=%d", calls.Load())
			}
		})
	})

	t.Run("WithNoDedup runs separate flights", func(t *testing.T) {
		var calls atomic.Int32
		ctx := WithQueryCache(context.Background())
		ctx = WithTransport(ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
			*outPtr.(*int) = int(calls.Add(1))
			return nil
		})
		_, _ = noDedupQ.Call(ctx, "a")
		_, _ = noDedupQ.Call(ctx, "a")
		if calls.Load() != 2 {
			t.Fatalf("WithNoDedup calls got %d, want 2", calls.Load())
		}
	})
}

func TestQueryResourceAndActionUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "items.res", WithStaleTime(time.Minute))
		a := Action[string, string](reg, "items.act")

		var qCalls atomic.Int32
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		ctx = WithQueryCache(ctx)
		ctx = WithTransport(ctx, func(_ context.Context, name string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			if name == "items.res" {
				n := qCalls.Add(1)
				*outPtr.(*string) = in.(string) + ":" + string(rune('0'+n))
				return nil
			}
			*outPtr.(*string) = "saved:" + in.(string)
			return nil
		})

		idSig := rx.New("a")
		res := q.Resource(ctx, idSig.Get)

		waitReady := func(want string) {
			t.Helper()
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				if v, ok := res.PeekData(); ok && v == want {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			v, ok := res.PeekData()
			t.Fatalf("Resource timed out waiting for %q, got (%q, %v)", want, v, ok)
		}

		waitReady("a:1")
		idSig.Set("b")
		waitReady("b:2")

		// Invalidate triggers refetch on mounted Resource
		q.Invalidate(ctx)
		waitReady("b:3")

		act := a.Bind(ctx)
		act.Submit("hello")
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if v, ok := act.Data(rx.Untracked()); ok && v == "saved:hello" {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("Action.Bind did not resolve")
	})
}

func TestWithRetry(t *testing.T) {
	reg := NewRegistry()
	q := Query[string, string](reg, "retry.q", WithRetry(3, 5*time.Millisecond))

	var attempts atomic.Int32
	ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
		if attempts.Add(1) < 3 {
			return Error(http.StatusServiceUnavailable, "unavailable", "try again")
		}
		*outPtr.(*string) = "ok"
		return nil
	})

	out, err := q.Call(ctx, "x")
	if err != nil || out != "ok" || attempts.Load() != 3 {
		t.Fatalf("WithRetry got (%q, %v, attempts=%d)", out, err, attempts.Load())
	}
}

func TestStreamSSE(t *testing.T) {
	reg := NewRegistry()
	stream := Stream[string, string](reg, "events.sub")
	HandleStream(reg, stream, func(ctx context.Context, topic string, w *StreamWriter[string]) error {
		if last := LastEventID(ctx); last != "" {
			_ = w.SendWithID("resume", "resumed:"+last)
		}
		if err := w.SendWithID("1", topic+":one"); err != nil {
			return err
		}
		if err := w.Send(topic + ":two"); err != nil {
			return err
		}
		return nil
	})

	srv := httptest.NewServer(reg.HTTPHandler(WithPingInterval(10 * time.Millisecond)))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(WithBaseURL(context.Background(), srv.URL), 2*time.Second)
	defer cancel()

	var mu sync.Mutex
	var msgs []string
	done := make(chan struct{})

	subCancel := stream.Subscribe(ctx, "news", func(msg string) {
		mu.Lock()
		msgs = append(msgs, msg)
		if len(msgs) == 2 {
			close(done)
		}
		mu.Unlock()
	}, func(err error) {
		t.Errorf("unexpected stream error: %v", err)
	})
	defer subCancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for SSE messages, got %v", msgs)
	}
	if msgs[0] != "news:one" || msgs[1] != "news:two" {
		t.Fatalf("unexpected SSE messages: %v", msgs)
	}
}

func TestIdempotencyMiddleware(t *testing.T) {
	reg := NewRegistry()
	store := NewMemoryIdempotencyStore()
	WithMiddleware(reg, IdempotencyMiddleware(store, time.Minute))

	var execCount atomic.Int32
	create := Action[string, int](reg, "orders.create")
	Handle(reg, create, func(_ context.Context, _ string) (int, error) {
		return int(execCount.Add(1)), nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	doReq := func(idemKey string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/orders.create", strings.NewReader(`"order"`))
		req.Header.Set("Content-Type", "application/json")
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out int
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := doReq("k1"); got != 1 {
		t.Fatalf("first call got %d, want 1", got)
	}
	if got := doReq("k1"); got != 1 {
		t.Fatalf("replayed call got %d, want 1", got)
	}
	if got := doReq("k2"); got != 2 {
		t.Fatalf("new key call got %d, want 2", got)
	}
	if execCount.Load() != 2 {
		t.Fatalf("execCount got %d, want 2", execCount.Load())
	}
}

func TestIdempotencyMiddlewareCoalescesHTTPDispatch(t *testing.T) {
	reg := NewRegistry()
	WithMiddleware(reg, IdempotencyMiddleware(NewMemoryIdempotencyStore(), time.Minute))
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	create := Action[string, int](reg, "orders.coalesce")
	Handle(reg, create, func(_ context.Context, _ string) (int, error) {
		calls.Add(1)
		close(started)
		<-release
		return 42, nil
	})
	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()
	doReq := func() int {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/orders.coalesce", strings.NewReader(`"order"`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "same-key")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out int
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := make(chan int, 1)
	go func() { first <- doReq() }()
	<-started
	second := make(chan int, 1)
	go func() { second <- doReq() }()
	close(release)
	if got := <-first; got != 42 {
		t.Fatalf("first result got %d, want 42", got)
	}
	if got := <-second; got != 42 {
		t.Fatalf("coalesced result got %d, want 42", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("handler calls got %d, want 1", got)
	}
}

func TestIdempotencyMiddlewareHTTPWaiterCanCancel(t *testing.T) {
	reg := NewRegistry()
	WithMiddleware(reg, IdempotencyMiddleware(NewMemoryIdempotencyStore(), time.Minute))
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	act := Action[string, int](reg, "orders.cancel_waiter")
	Handle(reg, act, func(_ context.Context, _ string) (int, error) {
		calls.Add(1)
		close(started)
		<-release
		return 7, nil
	})
	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()
	request := func(ctx context.Context) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/_fw/rpc/orders.cancel_waiter", strings.NewReader(`"order"`))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "shared")
		resp, err := srv.Client().Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		var out int
		err = json.NewDecoder(resp.Body).Decode(&out)
		return out, err
	}
	first := make(chan error, 1)
	go func() { _, err := request(context.Background()); first <- err }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() { _, err := request(ctx); waiter <- err }()
	cancel()
	if err := <-waiter; err == nil {
		t.Fatal("canceled waiter returned nil error")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("leader request error = %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("handler calls got %d, want 1", got)
	}
}

func TestIdempotencyMiddlewareHTTPFailureClearsFlight(t *testing.T) {
	reg := NewRegistry()
	WithMiddleware(reg, IdempotencyMiddleware(NewMemoryIdempotencyStore(), time.Minute))
	var calls atomic.Int32
	act := Action[string, int](reg, "orders.retry_failure")
	Handle(reg, act, func(_ context.Context, _ string) (int, error) {
		if calls.Add(1) == 1 {
			return 0, errors.New("temporary failure")
		}
		return 9, nil
	})
	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()
	request := func() (int, int) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/orders.retry_failure", strings.NewReader(`"order"`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "retry")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out int
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if status, _ := request(); status != http.StatusInternalServerError {
		t.Fatalf("first status got %d, want %d", status, http.StatusInternalServerError)
	}
	if status, got := request(); status != http.StatusOK || got != 9 {
		t.Fatalf("retry got (%d, %d), want (%d, 9)", status, got, http.StatusOK)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("handler calls got %d, want 2", got)
	}
}

type stubBlobReader struct {
	io.Reader
	blob any
}

func (s stubBlobReader) JSBlob() (any, bool) { return s.blob, true }

func TestUploadAndMultipartFile(t *testing.T) {
	mf := MultipartFile{
		Field:       "avatar",
		Filename:    "a.txt",
		ContentType: "text/plain",
		Body:        stubBlobReader{Reader: strings.NewReader("hello"), blob: "fake-js-blob"},
	}
	if b, ok := mf.JSBlob(); !ok || b != "fake-js-blob" {
		t.Fatalf("JSBlob got (%v, %v)", b, ok)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f, hdr, err := r.FormFile("doc")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer f.Close()
		data, _ := io.ReadAll(f)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"title":    r.FormValue("title"),
			"filename": hdr.Filename,
			"content":  string(data),
		})
	}))
	defer srv.Close()

	var progressCalls int
	ctx := WithBaseURL(context.Background(), srv.URL)
	out, err := Upload[map[string]string](
		ctx,
		"/upload",
		map[string]string{"title": "report"},
		[]MultipartFile{{
			Field:       "doc",
			Filename:    "report.txt",
			ContentType: "text/plain",
			Body:        bytes.NewBufferString("payload"),
		}},
		func(sent, total int64) {
			if total > 0 && sent <= total {
				progressCalls++
			}
		},
	)
	if err != nil {
		t.Fatalf("Upload failed: %v", err)
	}
	if out["title"] != "report" || out["filename"] != "report.txt" || out["content"] != "payload" {
		t.Fatalf("unexpected upload response: %v", out)
	}
	if progressCalls == 0 {
		t.Fatal("expected onProgress callback")
	}
}

type reverseCodec struct{}

func (reverseCodec) Marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

func (reverseCodec) Unmarshal(data []byte, dst any) error {
	return json.Unmarshal(data, dst)
}

func TestAdditionalCoverageEdgeCases(t *testing.T) {
	t.Run("StatusError nil and formatting variants", func(t *testing.T) {
		var nilSE *StatusError
		if nilSE.Error() != "" || nilSE.HTTPStatus() != 0 || nilSE.FieldErrors() != nil {
			t.Fatalf("unexpected nil StatusError behavior")
		}
		if got := (&StatusError{Message: "only msg"}).Error(); got != "only msg" {
			t.Fatalf("got %q", got)
		}
		if got := (&StatusError{Code: "only_code"}).Error(); got != "only_code" {
			t.Fatalf("got %q", got)
		}
		if got := (&StatusError{Status: 418}).Error(); got != "rpc error 418" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("ActionDef HTTP Call, WithCodec, WithCacheTTL, Name", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "edge.q", WithCodec(reverseCodec{}), WithCacheTTL(time.Minute), AllowGET(), MaxGETBytes(10))
		a := Action[string, string](reg, "edge.a", WithCodec(reverseCodec{}))
		s := Stream[string, string](reg, "edge.s", WithCodec(reverseCodec{}))
		if q.Name() != "edge.q" || a.Name() != "edge.a" || s.Name() != "edge.s" {
			t.Fatalf("unexpected procedure names")
		}

		Handle(reg, q, func(_ context.Context, in string) (string, error) { return "q:" + in, nil })
		Handle(reg, a, func(_ context.Context, in string) (string, error) {
			if in == "panic" {
				panic("boom")
			}
			return "a:" + in, nil
		})
		HandleStream(reg, s, func(_ context.Context, in string, _ *StreamWriter[string]) error {
			if in == "fail" {
				return Error(http.StatusBadRequest, "stream_bad", "bad stream")
			}
			return nil
		})

		srv := httptest.NewServer(reg.HTTPHandler())
		defer srv.Close()

		ctx := WithHTTPClient(WithBaseURL(context.Background(), srv.URL), srv.Client())
		out, err := a.Call(ctx, "ok")
		if err != nil || out != "a:ok" {
			t.Fatalf("Action.Call got (%q, %v)", out, err)
		}

		// Panic in handler returns sanitized 500
		_, err = a.Call(ctx, "panic")
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusInternalServerError {
			t.Fatalf("expected 500 StatusError on panic, got %v", err)
		}

		// Unknown procedure returns 404
		resp, err := srv.Client().Post(srv.URL+"/_fw/rpc/does.not.exist", "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown proc status got %d, want 404", resp.StatusCode)
		}

		// GET exceeding MaxGETBytes returns 413
		resp2, err := srv.Client().Get(srv.URL + "/_fw/rpc/edge.q?in=" + strings.Repeat("a", 50))
		if err != nil {
			t.Fatal(err)
		}
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("GET too large status got %d, want 413", resp2.StatusCode)
		}

		// Stream error event
		errCh := make(chan error, 1)
		cancel := s.Subscribe(ctx, "fail", nil, func(err error) {
			errCh <- err
		})
		defer cancel()
		select {
		case serr := <-errCh:
			if serr == nil {
				t.Fatal("expected stream error")
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for stream error")
		}
	})

	t.Run("Resource SWR initial refreshing and Retry non-retryable", func(t *testing.T) {
		// The fake clock ages the cache entry past its stale time without a real sleep.
		synctest.Test(t, func(t *testing.T) {
			reg := NewRegistry()
			q := Query[string, string](reg, "swr.res", WithSWR(5*time.Millisecond, time.Minute))
			noRetryQ := Query[string, string](reg, "noretry.q", WithRetry(3, time.Millisecond))

			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			ctx = WithQueryCache(ctx)

			var calls atomic.Int32
			ctx = WithTransport(ctx, func(_ context.Context, name string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
				if name == "noretry.q" {
					calls.Add(1)
					return Error(http.StatusBadRequest, "bad", "no retry")
				}
				n := calls.Add(1)
				*outPtr.(*string) = "v" + string(rune('0'+n))
				return nil
			})

			_, err := noRetryQ.Call(ctx, "x")
			if err == nil || calls.Load() != 1 {
				t.Fatalf("expected 1 attempt on 400, got calls=%d err=%v", calls.Load(), err)
			}

			calls.Store(0)
			_, _ = q.Call(ctx, "k")
			time.Sleep(10 * time.Millisecond) // now stale-while-revalidate

			res := q.Resource(ctx, func(_ *rx.Track) string { return "k" })
			if st := res.State(rx.Untracked()); st != rx.ResourceRefreshing && st != rx.ResourceReady {
				t.Fatalf("expected ResourceRefreshing or ResourceReady, got %v", st)
			}
		})
	})

	t.Run("IdempotencyStore TTL expiry and MultipartFile Blob", func(t *testing.T) {
		// The fake clock expires the entry without a real sleep.
		synctest.Test(t, func(t *testing.T) {
			store := NewMemoryIdempotencyStore()
			_ = store.Set(context.Background(), "k", "v", nil, 5*time.Millisecond)
			time.Sleep(10 * time.Millisecond)
			if _, _, ok := store.Get(context.Background(), "k"); ok {
				t.Fatal("expected expired idempotency entry")
			}

			mf := MultipartFile{Field: "f", Blob: "direct-blob"}
			if b, ok := mf.JSBlob(); !ok || b != "direct-blob" {
				t.Fatalf("JSBlob got (%v, %v)", b, ok)
			}
		})
	})

	t.Run("Idempotency 4xx StatusError, decodeNativeHTTPError, and LastEventID", func(t *testing.T) {
		reg := NewRegistry()
		store := NewMemoryIdempotencyStore()
		WithMiddleware(reg, IdempotencyMiddleware(store, time.Minute))

		var calls atomic.Int32
		act := Action[string, string](reg, "idem.err")
		Handle(reg, act, func(_ context.Context, _ string) (string, error) {
			calls.Add(1)
			return "", Error(http.StatusBadRequest, "bad_req", "invalid")
		})
		st := Stream[string, string](reg, "sse.resume")
		HandleStream(reg, st, func(ctx context.Context, _ string, w *StreamWriter[string]) error {
			return w.Send(LastEventID(ctx))
		})

		srv := httptest.NewServer(reg.HTTPHandler())
		defer srv.Close()

		for i := 0; i < 2; i++ {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/idem.err", strings.NewReader(`"x"`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "err-k1")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status got %d, want 400", resp.StatusCode)
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 4xx StatusError to be cached by IdempotencyMiddleware, calls=%d", calls.Load())
		}

		// decodeNativeHTTPError fallback branches
		for _, code := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusRequestEntityTooLarge, http.StatusGatewayTimeout} {
			err := decodeNativeHTTPError(code, []byte("plain text"))
			var se *StatusError
			if !errors.As(err, &se) || se.Status != code {
				t.Fatalf("decodeNativeHTTPError(%d) got %v", code, err)
			}
		}

		// Last-Event-ID over HTTP SSE
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_fw/rpc/sse.resume", strings.NewReader(`"x"`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Last-Event-ID", "ev-42")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), "ev-42") {
			t.Fatalf("expected resumed Last-Event-ID in SSE body, got %q", body)
		}
	})

	t.Run("QueryCache Clear cancels active flight and invalidateKeys", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "clear.q", WithStaleTime(time.Minute))

		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		ctx = WithQueryCache(ctx)
		cache, _ := QueryCacheFromContext(ctx)

		started := make(chan struct{})
		ctx = WithTransport(ctx, func(fctx context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			if in.(string) == "block" {
				close(started)
				<-fctx.Done()
				return fctx.Err()
			}
			*outPtr.(*string) = "ok:" + in.(string)
			return nil
		})

		_, _ = q.Call(ctx, "k1")
		_, _ = q.Call(ctx, "k2")
		q.Invalidate(ctx, "k1")
		if _, st := cache.peek("clear.q", `"k1"`, time.Now()); st != cacheEntryMiss {
			t.Fatalf("expected k1 invalidated, got %v", st)
		}
		if _, st := cache.peek("clear.q", `"k2"`, time.Now()); st != cacheEntryFresh {
			t.Fatalf("expected k2 still fresh, got %v", st)
		}

		errCh := make(chan error, 1)
		go func() {
			_, err := q.Call(ctx, "block")
			errCh <- err
		}()
		<-started
		cache.Clear()
		select {
		case err := <-errCh:
			if err == nil {
				t.Fatal("expected error after cache.Clear()")
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for cleared flight")
		}
	})
}

func TestRetryBackoffDelayNoOverflow(t *testing.T) {
	cases := []struct {
		base    time.Duration
		attempt int
	}{
		{0, 1},
		{time.Nanosecond, 100},
		{50 * time.Millisecond, 1},
		{50 * time.Millisecond, 10},
		{50 * time.Millisecond, 30},
		{50 * time.Millisecond, 31},
		{50 * time.Millisecond, 40},
		{50 * time.Millisecond, 64},
		{50 * time.Millisecond, 1000},
		{10 * time.Second, 2},
		{10 * time.Second, 30},
		{15 * time.Second, 30},
		{20 * time.Second, 30},
		{60 * time.Second, 1},
		{time.Duration(1 << 62), 5},
	}
	for _, tc := range cases {
		d := retryBackoffDelay(tc.base, tc.attempt)
		if d <= 0 || d > maxRetryDelay {
			t.Fatalf("retryBackoffDelay(%v, %d) = %v, want in (0, %v]", tc.base, tc.attempt, d, maxRetryDelay)
		}
		// Ensure jitter bound is always strictly positive so rand.Int64N cannot panic.
		if bound := int64(d/4) + 1; bound <= 0 {
			t.Fatalf("jitter bound <= 0 for delay=%v", d)
		}
	}

	// End-to-end fetchWithRetry with high attempt count and tiny base delay must not panic.
	reg := NewRegistry()
	q := Query[string, string](reg, "test.retry.overflow", WithRetry(40, time.Nanosecond))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	reqCtx := WithTransport(ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, _ any) error {
		return Error(http.StatusServiceUnavailable, "unavailable", "transient")
	})
	_, err := q.Call(reqCtx, "x")
	if err == nil {
		t.Fatal("expected error from always-failing retry query")
	}
}

func TestQueryCacheClearPreventsInflightRepopulation(t *testing.T) {
	cache := NewQueryCache()
	meta := &procMeta{
		name:      "test.clear.gen",
		staleTime: time.Minute,
		cacheTTL:  time.Minute,
	}

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)
		// Fetcher ignores flightCtx cancellation to simulate an in-flight response
		// completing right after Clear() ran.
		_, _ = cache.getOrFetch(context.Background(), meta, "k1", func(_ context.Context) (any, error) {
			close(started)
			<-release
			return "stale-pre-clear", nil
		})
	}()

	<-started
	cache.Clear()
	close(release)
	<-done

	if val, state := cache.peek(meta.name, "k1", time.Now()); state != cacheEntryMiss {
		t.Fatalf("expected cacheEntryMiss after Clear(), got state=%v val=%v", state, val)
	}

	// Also verify noDedup path does not repopulate across Clear().
	noDedupMeta := &procMeta{
		name:      "test.clear.nodedup",
		staleTime: time.Minute,
		cacheTTL:  time.Minute,
		noDedup:   true,
	}
	started2 := make(chan struct{})
	release2 := make(chan struct{})
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		_, _ = cache.getOrFetch(context.Background(), noDedupMeta, "k2", func(_ context.Context) (any, error) {
			close(started2)
			<-release2
			return "stale-nodedup", nil
		})
	}()
	<-started2
	cache.Clear()
	close(release2)
	<-done2

	if val, state := cache.peek(noDedupMeta.name, "k2", time.Now()); state != cacheEntryMiss {
		t.Fatalf("expected cacheEntryMiss for noDedup after Clear(), got state=%v val=%v", state, val)
	}

	// Concurrent Clear + getOrFetch stress.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if (id+j)%5 == 0 {
					cache.Clear()
					continue
				}
				_, _ = cache.getOrFetch(context.Background(), meta, "stress", func(_ context.Context) (any, error) {
					return id, nil
				})
			}
		}(i)
	}
	wg.Wait()
}
