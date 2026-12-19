//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestFormServerSecurityFailureAndRedirectPaths(t *testing.T) {
	t.Run("HandleForm panics on invalid args and invalid name", func(t *testing.T) {
		reg := NewRegistry()
		fp := DefineForm[string, string]("valid_form")
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleForm[string, string](nil, fp, func(map[string][]string) (string, error) { return "", nil }, func(context.Context, string) (string, error) { return "", nil })
		})
		assertPanicCode(t, errcode.RPCInvalidName, func() {
			HandleForm[string, string](reg, FormProc[string, string]{Name: "../bad"}, func(map[string][]string) (string, error) { return "", nil }, func(context.Context, string) (string, error) { return "", nil })
		})
	})

	t.Run("sanitizeRedirectPath and sameOriginRefererPath", func(t *testing.T) {
		redirTests := []struct {
			name   string
			target string
			want   string
			ok     bool
		}{
			{"empty", "", "", false},
			{"relative without slash", "dashboard", "", false},
			{"protocol relative double slash", "//evil.example/x", "", false},
			{"backslash after slash", `/\evil.example`, "", false},
			{"control char rejected", "/ok\r\nHeader: x", "", false},
			{"backslash inside path", `/a\b`, "", false},
			{"absolute URL rejected", "https://evil.example/x", "", false},
			{"valid path with query", "/items?sort=asc", "/items?sort=asc", true},
		}
		for _, tc := range redirTests {
			t.Run("redirect/"+tc.name, func(t *testing.T) {
				got, ok := sanitizeRedirectPath(tc.target)
				if ok != tc.ok || got != tc.want {
					t.Fatalf("sanitizeRedirectPath(%q): got (%q, %v), want (%q, %v)", tc.target, got, ok, tc.want, tc.ok)
				}
			})
		}

		refTests := []struct {
			name    string
			referer string
			host    string
			want    string
			ok      bool
		}{
			{"empty referer", "", "example.com", "", false},
			{"empty host", "https://example.com/a", "", "", false},
			{"invalid url", "://bad", "example.com", "", false},
			{"ftp scheme rejected", "ftp://example.com/a", "example.com", "", false},
			{"cross origin rejected", "https://evil.example/a", "example.com", "", false},
			{"same origin case-insensitive host", "https://EXAMPLE.COM/settings?tab=1", "example.com", "/settings?tab=1", true},
		}
		for _, tc := range refTests {
			t.Run("referer/"+tc.name, func(t *testing.T) {
				got, ok := sameOriginRefererPath(tc.referer, tc.host)
				if ok != tc.ok || got != tc.want {
					t.Fatalf("sameOriginRefererPath(%q, %q): got (%q, %v), want (%q, %v)", tc.referer, tc.host, got, ok, tc.want, tc.ok)
				}
			})
		}
	})

	t.Run("copyFormValues, firstFormValue, and acceptsJSON helpers", func(t *testing.T) {
		if cp := copyFormValues(nil); len(cp) != 0 {
			t.Fatalf("copyFormValues(nil): got %v, want empty map", cp)
		}
		if v := firstFormValue(map[string][]string{"a": {}}, "a"); v != "" {
			t.Fatalf("firstFormValue empty slice: got %q, want empty", v)
		}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Accept", "invalid;;=, application/json; q=0.9")
		if !acceptsJSON(req) {
			t.Fatalf("expected acceptsJSON to skip malformed entry and match application/json")
		}
	})

	t.Run("HandleForm HTTP matrix", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		var loggedErrors int

		reg := NewRegistry()
		proc := DefineForm[string, any](
			"submit_item",
			WithFormEndpoint("/forms/submit"),
			WithFormRedirect("/done"),
			WithFormCodec(defaultCodec),
			WithFormTimeout(5*time.Second),
			WithFormMaxBodyBytes(256),
			WithFormMaxMemory(64),
		)
		handler := HandleForm(
			reg,
			proc,
			func(vals map[string][]string) (string, error) {
				v := firstFormValue(vals, "mode")
				if v == "decode_err" {
					return "", errors.New("bad field")
				}
				return v, nil
			},
			func(_ context.Context, mode string) (any, error) {
				switch mode {
				case "status_oob":
					return nil, &StatusError{Status: 999, Code: "oob", Message: "out of bounds"}
				case "timeout":
					return nil, context.DeadlineExceeded
				case "boom":
					return nil, errors.New("db down")
				case "bad_encode":
					return make(chan int), nil
				default:
					return map[string]string{"mode": mode}, nil
				}
			},
			nil,
			WithFormTrustedOrigins("", "https://trusted.example"),
			WithFormRedirectURL("/configured"),
			WithFormErrorLogger(func(string, error) { loggedErrors++ }),
			WithFormLogger(logger),
		)

		makeFormMultipart := func(kv map[string]string) (*bytes.Buffer, string) {
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			for k, v := range kv {
				_ = mw.WriteField(k, v)
			}
			_ = mw.Close()
			return &b, mw.FormDataContentType()
		}

		mpTooLargeBuf, mpTooLargeCT := makeFormMultipart(map[string]string{"mode": strings.Repeat("x", 256)})
		mpOKBuf, mpOKCT := makeFormMultipart(map[string]string{"mode": "mp"})

		tests := []struct {
			name         string
			method       string
			contentType  string
			accept       string
			origin       string
			secFetchSite string
			referer      string
			body         string
			wantStatus   int
			wantCode     string
			wantLoc      string
		}{
			{
				name:         "CSRF rejected with JSON Accept",
				method:       http.MethodPost,
				contentType:  "application/x-www-form-urlencoded",
				accept:       "application/json",
				origin:       "https://evil.example",
				secFetchSite: "cross-site",
				body:         "mode=ok",
				wantStatus:   http.StatusForbidden,
				wantCode:     string(errcode.RPCCSRF),
			},
			{
				name:         "CSRF rejected with plain text",
				method:       http.MethodPost,
				contentType:  "application/x-www-form-urlencoded",
				origin:       "https://evil.example",
				secFetchSite: "cross-site",
				body:         "mode=ok",
				wantStatus:   http.StatusForbidden,
			},
			{
				name:         "trusted cross-origin allowed",
				method:       http.MethodPost,
				contentType:  "application/x-www-form-urlencoded",
				accept:       "application/json",
				origin:       "https://trusted.example",
				secFetchSite: "cross-site",
				body:         "mode=ok",
				wantStatus:   http.StatusOK,
			},
			{
				name:        "GET rejected with 405",
				method:      http.MethodGet,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				wantStatus:  http.StatusMethodNotAllowed,
				wantCode:    string(errcode.RPCBadRequest),
			},
			{
				name:        "malformed Content-Type rejected with 415",
				method:      http.MethodPost,
				contentType: "bad;;content-type",
				accept:      "application/json",
				wantStatus:  http.StatusUnsupportedMediaType,
				wantCode:    string(errcode.RPCBadRequest),
			},
			{
				name:        "unsupported Content-Type rejected with 415",
				method:      http.MethodPost,
				contentType: "application/json",
				body:        `{}`,
				wantStatus:  http.StatusUnsupportedMediaType,
			},
			{
				name:        "urlencoded body too large returns 413",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=" + strings.Repeat("a", 300),
				wantStatus:  http.StatusRequestEntityTooLarge,
				wantCode:    string(errcode.RPCTooLarge),
			},
			{
				name:        "malformed urlencoded body returns 400",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=%ZZ",
				wantStatus:  http.StatusBadRequest,
				wantCode:    string(errcode.RPCBadRequest),
			},
			{
				name:        "multipart body too large returns 413",
				method:      http.MethodPost,
				contentType: mpTooLargeCT,
				accept:      "application/json",
				body:        mpTooLargeBuf.String(),
				wantStatus:  http.StatusRequestEntityTooLarge,
				wantCode:    string(errcode.RPCTooLarge),
			},
			{
				name:        "malformed multipart body returns 400",
				method:      http.MethodPost,
				contentType: "multipart/form-data; boundary=xyz",
				accept:      "application/json",
				body:        "not-multipart",
				wantStatus:  http.StatusBadRequest,
				wantCode:    string(errcode.RPCBadRequest),
			},
			{
				name:        "multipart form succeeds with configured redirect",
				method:      http.MethodPost,
				contentType: mpOKCT,
				body:        mpOKBuf.String(),
				wantStatus:  http.StatusSeeOther,
				wantLoc:     "/configured",
			},
			{
				name:        "decode error returns 400",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=decode_err",
				wantStatus:  http.StatusBadRequest,
				wantCode:    string(errcode.RPCBadRequest),
			},
			{
				name:        "out-of-range StatusError normalized to 400",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=status_oob",
				wantStatus:  http.StatusBadRequest,
				wantCode:    "oob",
			},
			{
				name:        "DeadlineExceeded returns 504 JSON",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=timeout",
				wantStatus:  http.StatusGatewayTimeout,
				wantCode:    string(errcode.RPCTimeout),
			},
			{
				name:        "DeadlineExceeded returns 504 plain",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				body:        "mode=timeout",
				wantStatus:  http.StatusGatewayTimeout,
			},
			{
				name:        "internal error returns 500 JSON",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=boom",
				wantStatus:  http.StatusInternalServerError,
				wantCode:    "internal_error",
			},
			{
				name:        "internal error returns 500 plain",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				body:        "mode=boom",
				wantStatus:  http.StatusInternalServerError,
			},
			{
				name:        "JSON encode error returns 500",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				accept:      "application/json",
				body:        "mode=bad_encode",
				wantStatus:  http.StatusInternalServerError,
				wantCode:    "internal_error",
			},
			{
				name:        "unsafe _redirect neutralized to root",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				body:        url.Values{"mode": {"ok"}, "_redirect": {"https://evil.example"}}.Encode(),
				wantStatus:  http.StatusSeeOther,
				wantLoc:     "/",
			},
			{
				name:        "empty _redirect uses configured redirect",
				method:      http.MethodPost,
				contentType: "application/x-www-form-urlencoded",
				body:        url.Values{"mode": {"ok"}}.Encode(),
				wantStatus:  http.StatusSeeOther,
				wantLoc:     "/configured",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, "/forms/submit", strings.NewReader(tc.body))
				req.Host = "app.example"
				if tc.contentType != "" {
					req.Header.Set("Content-Type", tc.contentType)
				}
				if tc.accept != "" {
					req.Header.Set("Accept", tc.accept)
				}
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.secFetchSite != "" {
					req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
				}
				if tc.referer != "" {
					req.Header.Set("Referer", tc.referer)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status: got %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if tc.wantCode != "" {
					var body map[string]any
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatalf("decode JSON: %v (body=%s)", err, rec.Body.String())
					}
					if got, _ := body["code"].(string); got != tc.wantCode {
						t.Fatalf("code: got %q, want %q", got, tc.wantCode)
					}
				}
				if tc.wantLoc != "" {
					if got := rec.Header().Get("Location"); got != tc.wantLoc {
						t.Fatalf("Location: got %q, want %q", got, tc.wantLoc)
					}
				}
			})
		}

		if loggedErrors != 3 {
			t.Fatalf("errorLogger calls: got %d, want 3", loggedErrors)
		}
		if !strings.Contains(logBuf.String(), "csrf_rejected") {
			t.Fatalf("expected csrf_rejected log, got %s", logBuf.String())
		}
	})

	t.Run("same-origin referer fallback when no redirect configured", func(t *testing.T) {
		reg := NewRegistry()
		proc := DefineForm[string, string]("no_redir")
		handler := HandleForm(
			reg,
			proc,
			func(map[string][]string) (string, error) { return "ok", nil },
			func(_ context.Context, v string) (string, error) { return v, nil },
		)
		req := httptest.NewRequest(http.MethodPost, proc.Endpoint, strings.NewReader("a=1"))
		req.Host = "app.example"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Referer", "https://app.example/previous?page=2")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/previous?page=2" {
			t.Fatalf("got (%d, %q), want (303, /previous?page=2)", rec.Code, rec.Header().Get("Location"))
		}
	})
}

func TestFormProcAndUseFormEdgePaths(t *testing.T) {
	t.Run("DefineForm invalid name panics", func(t *testing.T) {
		assertPanicCode(t, errcode.RPCInvalidName, func() {
			DefineForm[string, string]("bad name!")
		})
	})

	t.Run("FormProc.Call invalid name, SSR guard, transport, SSR dispatch, marshal error", func(t *testing.T) {
		var bad FormProc[string, string]
		_, err := bad.Call(context.Background(), "x")
		assertErrCode(t, err, errcode.RPCInvalidName)

		proc := DefineForm[any, string]("save_note")
		ssrCtx := context.WithValue(context.Background(), ssrModeKey{}, true)
		_, err = proc.Call(ssrCtx, "hi")
		assertErrCode(t, err, errcode.RPCActionInSSR)

		// Custom transport success & error
		tErr := errors.New("net fail")
		tCtx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			if in == "fail" {
				return tErr
			}
			*(outPtr.(*string)) = "saved"
			return nil
		})
		if out, err := proc.Call(tCtx, "ok"); err != nil || out != "saved" {
			t.Fatalf("transport ok: got (%q, %v), want (saved, nil)", out, err)
		}
		if _, err := proc.Call(tCtx, "fail"); !errors.Is(err, tErr) {
			t.Fatalf("transport fail: got %v, want %v", err, tErr)
		}

		// SSR dispatch nil, ok, and error
		dCtx := context.WithValue(context.Background(), ssrDispatchKey{}, ssrDispatchFunc(func(_ context.Context, _ *procMeta, in any) (any, error) {
			switch in {
			case "nil":
				return nil, nil
			case "err":
				return nil, tErr
			default:
				return "dispatched", nil
			}
		}))
		if out, err := proc.Call(dCtx, "ok"); err != nil || out != "dispatched" {
			t.Fatalf("dispatch ok: got (%q, %v), want (dispatched, nil)", out, err)
		}
		if out, err := proc.Call(dCtx, "nil"); err != nil || out != "" {
			t.Fatalf("dispatch nil: got (%q, %v), want (\"\", nil)", out, err)
		}
		if _, err := proc.Call(dCtx, "err"); !errors.Is(err, tErr) {
			t.Fatalf("dispatch err: got %v, want %v", err, tErr)
		}

		// Marshal failure without transport or dispatcher
		_, err = proc.Call(nil, make(chan int))
		assertErrCode(t, err, errcode.RPCBadRequest)
	})

	t.Run("FormHandle nil receivers and options lifecycle", func(t *testing.T) {
		var nilFH *FormHandle[string, string]
		if nilFH.Attrs() != nil || nilFH.FormActionPath() != "" || nilFH.Pending(nil) || nilFH.Err(nil) != nil || nilFH.Submitted(nil) {
			t.Fatalf("expected nil FormHandle accessors to return zero values")
		}
		if _, ok := nilFH.Data(nil); ok {
			t.Fatalf("expected nil FormHandle.Data ok=false")
		}
		if res := nilFH.Result(nil); res.Submitted || res.HasData || res.Pending || res.Err != nil {
			t.Fatalf("unexpected nil FormHandle.Result: %+v", res)
		}
		_, err := nilFH.SubmitSync(context.Background())
		assertErrCode(t, err, errcode.RPCUnregistered)
		nilFH.Reset()
		nilFH.Submit()

		proc := DefineForm[string, string]("profile_save")
		cache := NewQueryCache()
		qMeta := &procMeta{name: "users", staleTime: time.Minute, cacheTTL: time.Minute}
		cache.RegisterTags("users", "users")
		now := time.Now()
		cache.store(qMeta, "1", "old", now, cache.generation)

		var gotErr error
		var gotOK string
		var buildErr, valErr error
		transportErr := errors.New("rpc down")

		rootCtx, owner := rx.NewRootContext(context.Background())
		tCtx := WithTransport(rootCtx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			if in == "rpc_fail" {
				return transportErr
			}
			*(outPtr.(*string)) = "ok:" + in.(string)
			return nil
		})

		curIn := "alice"
		fh := UseForm(
			tCtx,
			proc,
			func() (string, error) { return curIn, buildErr },
			nil,
			WithFormClient(NewClient()),
			WithFormCache(cache),
			WithFormInvalidates("users"),
			WithFormOnError(func(err error) { gotErr = err }),
			WithFormValidate[string, string](func(string) error { return valErr }),
			WithFormOnSuccess[string, string](func(out string) { gotOK = out }),
		)

		if fh.FormMethod() != "post" || fh.FormActionPath() != proc.Endpoint {
			t.Fatalf("form attrs: got (%q, %q), want (post, %q)", fh.FormMethod(), fh.FormActionPath(), proc.Endpoint)
		}

		// buildInput error
		buildErr = errors.New("build fail")
		if _, err := fh.SubmitSync(nil); !errors.Is(err, buildErr) || !errors.Is(gotErr, buildErr) {
			t.Fatalf("buildErr: got (%v, cb=%v), want %v", err, gotErr, buildErr)
		}
		buildErr = nil

		// validate error
		valErr = errors.New("invalid input")
		if _, err := fh.SubmitSync(nil); !errors.Is(err, valErr) || !errors.Is(gotErr, valErr) {
			t.Fatalf("valErr: got (%v, cb=%v), want %v", err, gotErr, valErr)
		}
		valErr = nil

		// RPC transport error
		curIn = "rpc_fail"
		if _, err := fh.SubmitSync(nil); !errors.Is(err, transportErr) || !errors.Is(gotErr, transportErr) {
			t.Fatalf("transportErr: got (%v, cb=%v), want %v", err, gotErr, transportErr)
		}

		// Success updates state, invalidates tag, fires onSuccess
		curIn = "alice"
		out, err := fh.SubmitSync(nil)
		if err != nil || out != "ok:alice" || gotOK != "ok:alice" {
			t.Fatalf("submit ok: got (%q, %v, cb=%q)", out, err, gotOK)
		}
		if _, state := cache.peek("users", "1", now); state != cacheEntryMiss {
			t.Fatalf("expected users cache entry invalidated after SubmitSync, got state=%v", state)
		}
		res := fh.Result(rx.Untracked())
		if !res.Submitted || !res.HasData || res.Data != "ok:alice" || res.Err != nil || res.Pending {
			t.Fatalf("unexpected Result after submit: %+v", res)
		}

		// Reset clears state
		fh.Reset()
		res = fh.Result(rx.Untracked())
		if res.Submitted || res.HasData || res.Err != nil {
			t.Fatalf("unexpected Result after Reset: %+v", res)
		}

		// HandleSubmit triggers preventDefault and Submit
		prevented := make(chan struct{}, 1)
		fh.HandleSubmit(func() { prevented <- struct{}{} })
		select {
		case <-prevented:
		case <-time.After(time.Second):
			t.Fatalf("expected HandleSubmit to call preventDefault")
		}

		// Wait cleanly via owner disposal (no sleep)
		owner.Dispose()
		fh.Submit() // disposed owner is safe no-op
	})
}
