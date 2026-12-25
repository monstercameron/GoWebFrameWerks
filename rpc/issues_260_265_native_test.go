//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestIssue265HTTPStatusErrorCodes(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantCode  string
		wantRetry bool
	}{
		{"400 plain", http.StatusBadRequest, "bad", string(errcode.RPCBadRequest), false},
		{"401 html", http.StatusUnauthorized, "<html>401</html>", string(errcode.RPCUnauthorized), false},
		{"403 plain", http.StatusForbidden, "forbidden", string(errcode.RPCCSRF), false},
		{"404 html", http.StatusNotFound, "<html>not found</html>", string(errcode.RPCNotFound), false},
		{"413 plain", http.StatusRequestEntityTooLarge, "too large", string(errcode.RPCTooLarge), false},
		{"429 plain", http.StatusTooManyRequests, "slow down", string(errcode.RPCRateLimited), true},
		{"503 html", http.StatusServiceUnavailable, "<html>unavailable</html>", string(errcode.RPCUnavailable), true},
		{"504 plain", http.StatusGatewayTimeout, "timeout", string(errcode.RPCTimeout), true},
		{"500 plain", http.StatusInternalServerError, "boom", string(errcode.RPCInternal), true},
		{"502 html", http.StatusBadGateway, "<html>bad gw</html>", string(errcode.RPCInternal), true},
		{"404 json preserves framework code", http.StatusNotFound, `{"code":"FW-RPC-UNREGISTERED","message":"missing"}`, string(errcode.RPCUnregistered), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := decodeNativeHTTPError(tc.status, []byte(tc.body))
			var se *StatusError
			if !errors.As(err, &se) {
				t.Fatalf("decodeNativeHTTPError got %T, want *StatusError", err)
			}
			if se.Status != tc.status || se.Code != tc.wantCode {
				t.Errorf("got (status=%d, code=%q), want (%d, %q)", se.Status, se.Code, tc.status, tc.wantCode)
			}
			if got := batchStatusCode(tc.status); tc.body == "" || !strings.HasPrefix(tc.body, "{") {
				if got != tc.wantCode {
					t.Errorf("batchStatusCode(%d) got %q, want %q", tc.status, got, tc.wantCode)
				}
			}
			if got := isRetryableError(se); got != tc.wantRetry {
				t.Errorf("isRetryableError(status=%d) got %v, want %v", tc.status, got, tc.wantRetry)
			}
		})
	}

	t.Run("errcode retryability", func(t *testing.T) {
		if isRetryableError(errcode.New(errcode.RPCUnauthorized, "unauth", nil)) {
			t.Errorf("RPCUnauthorized should not be retryable")
		}
		if isRetryableError(errcode.New(errcode.RPCNotFound, "missing", nil)) {
			t.Errorf("RPCNotFound should not be retryable")
		}
		if !isRetryableError(errcode.New(errcode.RPCRateLimited, "limited", nil)) {
			t.Errorf("RPCRateLimited should be retryable")
		}
		if !isRetryableError(errcode.New(errcode.RPCUnavailable, "down", nil)) {
			t.Errorf("RPCUnavailable should be retryable")
		}
	})

	t.Run("full HTTP round-trip non-framework bodies", func(t *testing.T) {
		for _, status := range []int{401, 404, 429, 503} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "<h1>proxy error</h1>")
			}))
			defer srv.Close()

			reg := NewRegistry()
			q := Query[string, string](reg, "proxy.test")
			_, err := q.Call(WithBaseURL(context.Background(), srv.URL), "x")
			var se *StatusError
			if !errors.As(err, &se) {
				t.Fatalf("status %d: got %T (%v), want *StatusError", status, err, err)
			}
			wantCode := httpStatusErrorCode(status)
			if se.Status != status || se.Code != wantCode {
				t.Errorf("status %d: got (status=%d, code=%q), want (%d, %q)", status, se.Status, se.Code, status, wantCode)
			}
		}
	})
}

func TestIssue264CustomEndpointAndPrefix(t *testing.T) {
	t.Run("normalizeRPCPrefix", func(t *testing.T) {
		tests := []struct {
			in   string
			want string
		}{
			{"", DefaultRPCPrefix},
			{"   ", DefaultRPCPrefix},
			{"v1/admin/rpc", "/v1/admin/rpc/"},
			{"/v1/admin/rpc", "/v1/admin/rpc/"},
			{"/v1/admin/rpc/", "/v1/admin/rpc/"},
			{"/", "/"},
		}
		for _, tc := range tests {
			if got := normalizeRPCPrefix(tc.in); got != tc.want {
				t.Errorf("normalizeRPCPrefix(%q) got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	reg := NewRegistry()
	echo := Query[string, string](reg, "admin.echo", AllowGET())
	save := Action[string, string](reg, "admin.save")
	events := Stream[string, string](reg, "admin.events")
	up := UploadProc[string](reg, "admin.upload")

	Handle(reg, echo, func(_ context.Context, s string) (string, error) { return "q:" + s, nil })
	Handle(reg, save, func(_ context.Context, s string) (string, error) { return "a:" + s, nil })
	HandleStream(reg, events, func(_ context.Context, s string, sw *StreamWriter[string]) error {
		return sw.Send("s:" + s)
	})
	HandleUpload(reg, up, func(_ context.Context, f UploadedFile) (string, error) {
		data, err := io.ReadAll(f.Body)
		if err != nil {
			return "", err
		}
		return "u:" + f.Filename + ":" + string(data), nil
	})

	const prefix = "/v1/admin/rpc/"
	hnd := reg.HTTPHandler(WithPathPrefix("v1/admin/rpc"))
	batch := BatchHandler(reg, BatchOptions{
		HandlerOptions: []HTTPHandlerOption{WithPathPrefix(prefix)},
	})

	mux := http.NewServeMux()
	mux.Handle(prefix, hnd)
	mux.Handle("/v1/admin/batch", batch)
	mux.Handle(DefaultRPCPrefix, hnd) // Verify custom prefix rejects /_fw/rpc/.

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Default /_fw/rpc/ path must return 404 on a handler configured with a custom prefix.
	resp, err := http.Post(srv.URL+"/_fw/rpc/admin.echo", "application/json", strings.NewReader(`"hi"`))
	if err != nil {
		t.Fatalf("POST default prefix: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("default prefix status got %d, want 404", resp.StatusCode)
	}

	// Client-wide endpoint default.
	client := NewClient(WithClientEndpoint(srv.URL, "/v1/admin/rpc"))
	ctx := client.WithContext(context.Background())

	gotQ, err := echo.Call(ctx, "hello")
	if err != nil || gotQ != "q:hello" {
		t.Fatalf("echo.Call got (%q, %v), want (%q, nil)", gotQ, err, "q:hello")
	}

	// WithClientEndpoint + interceptor path.
	icClient := NewClient(
		WithClientEndpoint(srv.URL, "/v1/admin/rpc"),
		WithClientInterceptor(HeaderInterceptor(map[string]string{"X-Test": "1"})),
	)
	gotQI, err := echo.Call(icClient.WithContext(context.Background()), "ic")
	if err != nil || gotQI != "q:ic" {
		t.Fatalf("echo.Call with interceptor got (%q, %v), want (%q, nil)", gotQI, err, "q:ic")
	}

	gotA, err := save.Call(ctx, "item")
	if err != nil || gotA != "a:item" {
		t.Fatalf("save.Call got (%q, %v), want (%q, nil)", gotA, err, "a:item")
	}

	gotU, err := up.Send(ctx, MultipartFile{
		Filename: "note.txt",
		Body:     strings.NewReader("payload"),
	})
	if err != nil || gotU != "u:note.txt:payload" {
		t.Fatalf("up.Send got (%q, %v), want (%q, nil)", gotU, err, "u:note.txt:payload")
	}

	// Stream over custom prefix.
	msgCh := make(chan string, 1)
	errCh := make(chan error, 1)
	cancel := events.Subscribe(ctx, "tick",
		func(m string) { msgCh <- m },
		func(e error) { errCh <- e },
	)
	defer cancel()
	select {
	case m := <-msgCh:
		if m != "s:tick" {
			t.Errorf("stream msg got %q, want %q", m, "s:tick")
		}
	case e := <-errCh:
		t.Fatalf("stream error: %v", e)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stream message")
	}

	// Batch over custom prefix.
	batchClient := NewClient(
		WithClientEndpoint(srv.URL, prefix),
		WithBatching(BatchClientOptions{Endpoint: "/v1/admin/batch", Window: 10 * time.Millisecond}),
	)
	gotB, err := echo.Call(batchClient.WithContext(context.Background()), "batched")
	if err != nil || gotB != "q:batched" {
		t.Fatalf("batched echo.Call got (%q, %v), want (%q, nil)", gotB, err, "q:batched")
	}

	// Per-call WithEndpoint overrides client default.
	otherReg := NewRegistry()
	otherEcho := Query[string, string](otherReg, "admin.echo", AllowGET())
	Handle(otherReg, otherEcho, func(_ context.Context, s string) (string, error) { return "other:" + s, nil })
	otherSrv := httptest.NewServer(otherReg.HTTPHandler(WithPathPrefix("/v2/rpc/")))
	defer otherSrv.Close()

	overrideCtx := WithEndpoint(ctx, otherSrv.URL, "/v2/rpc")
	gotO, err := echo.Call(overrideCtx, "ok")
	if err != nil || gotO != "other:ok" {
		t.Fatalf("override Call got (%q, %v), want (%q, nil)", gotO, err, "other:ok")
	}

	// Per-call WithBaseURL overrides only baseURL, preserving client prefix.
	altSrv := httptest.NewServer(hnd)
	defer altSrv.Close()
	gotAlt, err := echo.Call(WithBaseURL(ctx, altSrv.URL), "alt")
	if err != nil || gotAlt != "q:alt" {
		t.Fatalf("WithBaseURL override got (%q, %v), want (%q, nil)", gotAlt, err, "q:alt")
	}
}

func TestIssue261TrustedOriginsCORS(t *testing.T) {
	t.Run("exported header lists match values and return copies", func(t *testing.T) {
		allowed := AllowedCORSHeaders()
		exposed := ExposedCORSHeaders()
		if got := strings.Join(allowed, ", "); got != allowedCORSHeadersValue {
			t.Errorf("allowedCORSHeadersValue got %q, want %q", allowedCORSHeadersValue, got)
		}
		if got := strings.Join(exposed, ", "); got != exposedCORSHeadersValue {
			t.Errorf("exposedCORSHeadersValue got %q, want %q", exposedCORSHeadersValue, got)
		}
		if !slices.Contains(allowed, "Authorization") || !slices.Contains(allowed, HeaderFWBuild) || !slices.Contains(allowed, HeaderFWCorrelationID) {
			t.Errorf("AllowedCORSHeaders missing expected headers: %v", allowed)
		}
		if !slices.Contains(exposed, HeaderFWBuild) || !slices.Contains(exposed, "Retry-After") || !slices.Contains(exposed, HeaderRevalidateTags) {
			t.Errorf("ExposedCORSHeaders missing expected headers: %v", exposed)
		}
		allowed[0] = "MUTATED"
		exposed[0] = "MUTATED"
		if AllowedCORSHeaders()[0] == "MUTATED" || ExposedCORSHeaders()[0] == "MUTATED" {
			t.Errorf("CORS header helpers did not return defensive copies")
		}
	})

	const trusted = "https://app.example"
	const untrusted = "https://evil.example"

	reg := NewRegistry()
	ping := Action[string, string](reg, "sync.ping")
	Handle(reg, ping, func(_ context.Context, s string) (string, error) { return "pong:" + s, nil })

	hnd := reg.HTTPHandler(WithTrustedOrigins(trusted), WithBuildID("b123"))
	batch := BatchHandler(reg, BatchOptions{HandlerOptions: []HTTPHandlerOption{WithTrustedOrigins(trusted)}})

	t.Run("HTTPHandler preflight trusted", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/_fw/rpc/sync.ping", nil)
		req.Header.Set("Origin", trusted)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type,authorization,x-fw-build")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("preflight status got %d, want %d", rec.Code, http.StatusNoContent)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != trusted {
			t.Errorf("Allow-Origin got %q, want %q", got, trusted)
		}
		if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
			t.Errorf("Allow-Credentials got %q, want %q", got, "true")
		}
		if got := rec.Header().Get("Access-Control-Allow-Headers"); got != allowedCORSHeadersValue {
			t.Errorf("Allow-Headers got %q, want %q", got, allowedCORSHeadersValue)
		}
		if got := rec.Header().Get("Access-Control-Expose-Headers"); got != exposedCORSHeadersValue {
			t.Errorf("Expose-Headers got %q, want %q", got, exposedCORSHeadersValue)
		}
		if vary := rec.Header().Get("Vary"); !strings.Contains(vary, "Origin") {
			t.Errorf("Vary got %q, want Origin", vary)
		}
	})

	t.Run("HTTPHandler preflight untrusted and missing origin", func(t *testing.T) {
		for _, origin := range []string{untrusted, ""} {
			req := httptest.NewRequest(http.MethodOptions, "/_fw/rpc/sync.ping", nil)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("origin=%q status got %d, want %d", origin, rec.Code, http.StatusMethodNotAllowed)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("origin=%q Allow-Origin got %q, want empty", origin, got)
			}
		}
	})

	t.Run("HTTPHandler POST trusted vs untrusted", func(t *testing.T) {
		okReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/sync.ping", strings.NewReader(`"hi"`))
		okReq.Header.Set("Content-Type", "application/json")
		okReq.Header.Set("Origin", trusted)
		okRec := httptest.NewRecorder()
		hnd.ServeHTTP(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("trusted POST status got %d, want 200 (body=%s)", okRec.Code, okRec.Body.String())
		}
		if got := okRec.Header().Get("Access-Control-Allow-Origin"); got != trusted {
			t.Errorf("Allow-Origin got %q, want %q", got, trusted)
		}
		if got := okRec.Header().Get("Access-Control-Expose-Headers"); got != exposedCORSHeadersValue {
			t.Errorf("Expose-Headers got %q, want %q", got, exposedCORSHeadersValue)
		}

		badReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/sync.ping", strings.NewReader(`"hi"`))
		badReq.Header.Set("Content-Type", "application/json")
		badReq.Header.Set("Origin", untrusted)
		badRec := httptest.NewRecorder()
		hnd.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusForbidden {
			t.Fatalf("untrusted POST status got %d, want 403", badRec.Code)
		}
		if got := badRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("untrusted POST Allow-Origin got %q, want empty", got)
		}
		if vary := strings.Join(badRec.Header().Values("Vary"), ", "); !strings.Contains(vary, "Origin") {
			t.Errorf("untrusted POST Vary got %q, want Origin", vary)
		}
	})

	t.Run("HTTPHandler no Origin still emits Vary Origin when trusted origins configured", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/sync.ping", strings.NewReader(`"hi"`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status got %d, want 200", rec.Code)
		}
		if vary := strings.Join(rec.Header().Values("Vary"), ", "); !strings.Contains(vary, "Origin") {
			t.Errorf("Vary got %q, want Origin", vary)
		}
	})

	t.Run("BatchHandler preflight and POST", func(t *testing.T) {
		opt := httptest.NewRequest(http.MethodOptions, "/_rpc/batch", nil)
		opt.Header.Set("Origin", trusted)
		optRec := httptest.NewRecorder()
		batch.ServeHTTP(optRec, opt)
		if optRec.Code != http.StatusNoContent || optRec.Header().Get("Access-Control-Allow-Origin") != trusted {
			t.Fatalf("batch preflight got status=%d acao=%q, want 204/%q", optRec.Code, optRec.Header().Get("Access-Control-Allow-Origin"), trusted)
		}
		post := httptest.NewRequest(http.MethodPost, "/_rpc/batch", strings.NewReader(`[{"id":"1","procedure":"sync.ping","input":"b"}]`))
		post.Header.Set("Content-Type", "application/json")
		post.Header.Set("Origin", trusted)
		postRec := httptest.NewRecorder()
		batch.ServeHTTP(postRec, post)
		if postRec.Code != http.StatusOK || postRec.Header().Get("Access-Control-Allow-Origin") != trusted {
			t.Fatalf("batch POST got status=%d acao=%q, want 200/%q", postRec.Code, postRec.Header().Get("Access-Control-Allow-Origin"), trusted)
		}
	})
}

func TestIssue262UploadRunsClientInterceptors(t *testing.T) {
	reg := NewRegistry()
	up := UploadProc[string](reg, "files.secret")
	HandleUpload(reg, up, func(_ context.Context, f UploadedFile) (string, error) {
		b, err := io.ReadAll(f.Body)
		if err != nil {
			return "", err
		}
		return f.Filename + ":" + string(b), nil
	})

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "unauthorized")
			return
		}
		if r.Header.Get("X-Extra") != "yes" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reg.HTTPHandler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	// Without interceptor: 401 FW-RPC-UNAUTHORIZED.
	_, err := up.Send(WithBaseURL(context.Background(), srv.URL), MultipartFile{
		Filename: "a.bin",
		Body:     strings.NewReader("data"),
	})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized || se.Code != string(errcode.RPCUnauthorized) {
		t.Fatalf("unauthenticated upload got %v, want 401 %s", err, errcode.RPCUnauthorized)
	}

	// With AuthHeaderInterceptor + custom interceptor inspecting Kind and retrying once.
	var sawKind, sawProc string
	var attempts int
	retryIC := func(ctx context.Context, req *ClientRequest, next ClientInvoker) (*ClientResponse, error) {
		sawKind = req.Kind
		sawProc = req.Procedure
		attempts++
		resp, err := next(ctx, req)
		if attempts == 1 {
			return next(ctx, req)
		}
		return resp, err
	}

	client := NewClient(WithClientInterceptor(
		AuthHeaderInterceptor(func(context.Context) string { return "tok-123" }),
		HeaderInterceptor(map[string]string{"X-Extra": "yes"}),
		retryIC,
	))
	ctx := client.WithContext(WithBaseURL(context.Background(), srv.URL))

	var progCalls int
	got, err := up.Call(ctx, MultipartFile{
		Filename: "a.bin",
		Body:     strings.NewReader("hello-world"),
	}, map[string]string{"note": "hi"}, func(_, _ int64) { progCalls++ })
	if err != nil {
		t.Fatalf("authenticated upload failed: %v", err)
	}
	if got != "a.bin:hello-world" {
		t.Errorf("upload result got %q, want %q", got, "a.bin:hello-world")
	}
	if sawKind != "upload" || sawProc != "files.secret" {
		t.Errorf("interceptor saw (kind=%q, proc=%q), want (\"upload\", \"files.secret\")", sawKind, sawProc)
	}
	if progCalls < 2 {
		t.Errorf("onProgress called %d times, want >= 2", progCalls)
	}

	// Short-circuit interceptor returns response without hitting the server.
	callsBefore := calls.Load()
	shortClient := NewClient(WithClientInterceptor(func(_ context.Context, _ *ClientRequest, _ ClientInvoker) (*ClientResponse, error) {
		return &ClientResponse{StatusCode: http.StatusOK, Body: []byte(`"short"`)}, nil
	}))
	gotShort, err := up.Send(shortClient.WithContext(WithBaseURL(context.Background(), srv.URL)), MultipartFile{
		Filename: "b.bin",
		Body:     strings.NewReader("x"),
	})
	if err != nil || gotShort != "short" {
		t.Fatalf("short-circuit upload got (%q, %v), want (\"short\", nil)", gotShort, err)
	}
	if calls.Load() != callsBefore {
		t.Errorf("short-circuit upload unexpectedly hit server")
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestIssue263ReadBodyWithHint(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 2<<20) // 2 MiB

	t.Run("exact Content-Length", func(t *testing.T) {
		got, err := readBodyWithHint(bytes.NewReader(payload), int64(len(payload)), 4<<20)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("got len=%d err=%v, want len=%d err=nil", len(got), err, len(payload))
		}
	})

	t.Run("single buffer allocation for known Content-Length", func(t *testing.T) {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		got, err := readBodyWithHint(bytes.NewReader(payload), int64(len(payload)), 4<<20)
		runtime.ReadMemStats(&after)
		if err != nil || len(got) != len(payload) {
			t.Fatalf("got len=%d err=%v", len(got), err)
		}
		allocated := after.TotalAlloc - before.TotalAlloc
		maxWant := uint64(len(payload)) + 64<<10
		if allocated > maxWant {
			t.Errorf("TotalAlloc got %d bytes, want <= %d bytes (should be single buffer)", allocated, maxWant)
		}
	})

	t.Run("empty Content-Length", func(t *testing.T) {
		got, err := readBodyWithHint(bytes.NewReader(nil), 0, 1024)
		if err != nil || len(got) != 0 {
			t.Fatalf("got (%v, %v), want (empty, nil)", got, err)
		}
	})

	t.Run("zero Content-Length with actual body", func(t *testing.T) {
		got, err := readBodyWithHint(strings.NewReader("abc"), 0, 1024)
		if err != nil || string(got) != "abc" {
			t.Fatalf("got (%q, %v), want (\"abc\", nil)", got, err)
		}
	})

	t.Run("shorter than declared Content-Length", func(t *testing.T) {
		got, err := readBodyWithHint(strings.NewReader("hi"), 100, 1024)
		if err != nil || string(got) != "hi" {
			t.Fatalf("got (%q, %v), want (\"hi\", nil)", got, err)
		}
	})

	t.Run("underreported Content-Length still reads all and triggers MaxBytesError", func(t *testing.T) {
		got, err := readBodyWithHint(strings.NewReader("abcdef"), 3, 1024)
		if err != nil || string(got) != "abcdef" {
			t.Fatalf("got (%q, %v), want (\"abcdef\", nil)", got, err)
		}

		rec := httptest.NewRecorder()
		limited := http.MaxBytesReader(rec, io.NopCloser(strings.NewReader("0123456789")), 5)
		_, err = readBodyWithHint(limited, 3, 5)
		var maxErr *http.MaxBytesError
		if !errors.As(err, &maxErr) {
			t.Fatalf("got err=%v, want *http.MaxBytesError", err)
		}
	})

	t.Run("unknown Content-Length falls back cleanly", func(t *testing.T) {
		got, err := readBodyWithHint(strings.NewReader("chunked"), -1, 1024)
		if err != nil || string(got) != "chunked" {
			t.Fatalf("got (%q, %v), want (\"chunked\", nil)", got, err)
		}
	})

	t.Run("oversized Content-Length does not preallocate", func(t *testing.T) {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := readBodyWithHint(failingReader{err: io.ErrUnexpectedEOF}, 1<<30, 1024)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("got err=%v, want ErrUnexpectedEOF", err)
		}
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
			t.Errorf("oversized Content-Length preallocated %d bytes", allocated)
		}
	})
}
