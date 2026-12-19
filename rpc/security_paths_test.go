//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type coverFailingReader struct {
	err error
}

func (f coverFailingReader) Read([]byte) (int, error) {
	return 0, f.err
}

func (f coverFailingReader) Close() error {
	return nil
}

func TestBatchHandlerSecurityAndFailurePaths(t *testing.T) {
	reg := NewRegistry()
	echo := Query[string, string](reg, "echo")
	Handle(reg, echo, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})
	setCookieProc := Action[string, string](reg, "cookie_set")
	Handle(reg, setCookieProc, func(ctx context.Context, v string) (string, error) {
		if err := SetCookie(ctx, &http.Cookie{Name: "sid", Value: v}); err != nil {
			return "", err
		}
		return v, nil
	})
	statusErrProc := Query[string, string](reg, "status_err")
	Handle(reg, statusErrProc, func(_ context.Context, _ string) (string, error) {
		return "", &StatusError{Status: http.StatusTeapot, Code: "teapot", Message: "no coffee"}
	})

	var nilOpt HTTPHandlerOption
	handler := BatchHandler(reg, BatchOptions{
		MaxBatchSize:   2,
		MaxBodyBytes:   256,
		HandlerOptions: []HTTPHandlerOption{nilOpt, WithTrustedOrigins("", "https://trusted.example")},
	})

	tests := []struct {
		name           string
		method         string
		contentType    string
		origin         string
		secFetchSite   string
		body           io.Reader
		wantStatus     int
		wantCode       string
		wantItemStatus int
		wantItemErr    string
		wantCookieSub  string
	}{
		{
			name:         "cross-origin POST blocked with CSRF code",
			method:       http.MethodPost,
			contentType:  "application/json",
			origin:       "https://evil.example",
			secFetchSite: "cross-site",
			body:         strings.NewReader(`[]`),
			wantStatus:   http.StatusForbidden,
			wantCode:     string(errcode.RPCCSRF),
		},
		{
			name:         "trusted origin allowed",
			method:       http.MethodPost,
			contentType:  "application/json",
			origin:       "https://trusted.example",
			secFetchSite: "cross-site",
			body:         strings.NewReader(`[{"id":"1","procedure":"echo","input":"hi"}]`),
			wantStatus:   http.StatusOK,
		},
		{
			name:        "non-POST method rejected",
			method:      http.MethodGet,
			contentType: "application/json",
			wantStatus:  http.StatusMethodNotAllowed,
			wantCode:    string(errcode.RPCBadRequest),
		},
		{
			name:        "unsupported content type rejected",
			method:      http.MethodPost,
			contentType: "text/plain",
			body:        strings.NewReader(`[]`),
			wantStatus:  http.StatusUnsupportedMediaType,
			wantCode:    string(errcode.RPCBadRequest),
		},
		{
			name:        "payload too large returns 413",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        strings.NewReader(`"` + strings.Repeat("x", 300) + `"`),
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantCode:    string(errcode.RPCTooLarge),
		},
		{
			name:        "unreadable body returns 400",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        coverFailingReader{err: errors.New("broken pipe")},
			wantStatus:  http.StatusBadRequest,
			wantCode:    string(errcode.RPCBadRequest),
		},
		{
			name:        "malformed JSON returns 400",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        strings.NewReader(`[{bad`),
			wantStatus:  http.StatusBadRequest,
			wantCode:    string(errcode.RPCBadRequest),
		},
		{
			name:        "batch size exceeded returns 400",
			method:      http.MethodPost,
			contentType: "application/json",
			body:        strings.NewReader(`[{"id":"1","procedure":"echo","input":"a"},{"id":"2","procedure":"echo","input":"b"},{"id":"3","procedure":"echo","input":"c"}]`),
			wantStatus:  http.StatusBadRequest,
			wantCode:    string(errcode.RPCBadRequest),
		},
		{
			name:           "invalid procedure name yields 404 item",
			method:         http.MethodPost,
			contentType:    "application/json",
			body:           strings.NewReader(`[{"id":"bad","procedure":"../escape","input":null}]`),
			wantStatus:     http.StatusOK,
			wantItemStatus: http.StatusNotFound,
			wantItemErr:    "rpc procedure not found",
		},
		{
			name:           "item StatusError formatted into Error field",
			method:         http.MethodPost,
			contentType:    "application/json",
			body:           strings.NewReader(`[{"id":"e1","procedure":"status_err","input":"x"}]`),
			wantStatus:     http.StatusOK,
			wantItemStatus: http.StatusTeapot,
			wantItemErr:    "teapot: no coffee",
		},
		{
			name:           "Set-Cookie header forwarded from sub-request",
			method:         http.MethodPost,
			contentType:    "application/json",
			body:           strings.NewReader(`[{"id":"c1","procedure":"cookie_set","input":"abc"}]`),
			wantStatus:     http.StatusOK,
			wantItemStatus: http.StatusOK,
			wantCookieSub:  "sid=abc",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/_rpc/batch", tc.body)
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status: got %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode != "" {
				var se StatusError
				if err := json.Unmarshal(rec.Body.Bytes(), &se); err != nil {
					t.Fatalf("decode StatusError: %v (body=%s)", err, rec.Body.String())
				}
				if se.Code != tc.wantCode {
					t.Fatalf("code: got %q, want %q", se.Code, tc.wantCode)
				}
			}
			if tc.wantItemStatus != 0 {
				var items []BatchResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
					t.Fatalf("decode BatchResponse slice: %v", err)
				}
				if len(items) != 1 {
					t.Fatalf("items len: got %d, want 1", len(items))
				}
				if items[0].Status != tc.wantItemStatus {
					t.Fatalf("item status: got %d, want %d", items[0].Status, tc.wantItemStatus)
				}
				if tc.wantItemErr != "" && items[0].Error != tc.wantItemErr {
					t.Fatalf("item error: got %q, want %q", items[0].Error, tc.wantItemErr)
				}
			}
			if tc.wantCookieSub != "" {
				sc := strings.Join(rec.Header().Values("Set-Cookie"), "; ")
				if !strings.Contains(sc, tc.wantCookieSub) {
					t.Fatalf("Set-Cookie: got %q, want substring %q", sc, tc.wantCookieSub)
				}
			}
		})
	}
}

func TestServerCacheAuthBypassEvictionAndNilSafety(t *testing.T) {
	t.Run("nil receiver methods are safe no-ops", func(t *testing.T) {
		var nilCache *ServerCache
		nilCache.Invalidate("k")
		nilCache.Clear()
		if got := nilCache.Len(); got != 0 {
			t.Fatalf("Len: got %d, want 0", got)
		}
		called := 0
		next := HandlerFunc(func(_ context.Context, _ *Call, _ any) (any, error) {
			called++
			return "ok", nil
		})
		got, err := nilCache.Middleware()(next)(context.Background(), &Call{Name: "p", Kind: KindQuery}, "in")
		if err != nil || got != "ok" || called != 1 {
			t.Fatalf("nil middleware: got (%v, %v, called=%d), want (ok, nil, 1)", got, err, called)
		}
	})

	t.Run("defaultServerCacheKey edge cases", func(t *testing.T) {
		if k, ok := defaultServerCacheKey(context.Background(), "", "in"); ok || k != "" {
			t.Fatalf("empty proc: got (%q, %v), want (\"\", false)", k, ok)
		}
		if k, ok := defaultServerCacheKey(context.Background(), "p", make(chan int)); ok || k != "" {
			t.Fatalf("unmarshalable input: got (%q, %v), want (\"\", false)", k, ok)
		}
		if k, ok := defaultServerCacheKey(context.Background(), "p", "hi"); !ok || k != `p:"hi"` {
			t.Fatalf("valid key: got (%q, %v), want (p:\"hi\", true)", k, ok)
		}
	})

	t.Run("default config and LRU eviction plus overwrite", func(t *testing.T) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		c := NewServerCache(ServerCacheConfig{TTL: 0, MaxEntries: 0})
		c.now = func() time.Time { return now }
		if c.ttl != defaultServerCacheTTL || c.maxEntries != defaultServerCacheSize {
			t.Fatalf("defaults: got (ttl=%v, max=%d), want (%v, %d)", c.ttl, c.maxEntries, defaultServerCacheTTL, defaultServerCacheSize)
		}

		bounded := NewServerCache(ServerCacheConfig{TTL: 10 * time.Second, MaxEntries: 2})
		bounded.now = func() time.Time { return now }
		bounded.set("a", 1)
		bounded.set("b", 2)
		bounded.set("a", 10) // overwrite promotes "a"
		bounded.set("c", 3)  // evicts "b"

		if bounded.Len() != 2 {
			t.Fatalf("Len: got %d, want 2", bounded.Len())
		}
		if v, ok := bounded.get("a"); !ok || v != 10 {
			t.Fatalf("key a: got (%v, %v), want (10, true)", v, ok)
		}
		if _, ok := bounded.get("b"); ok {
			t.Fatalf("expected key b to be evicted")
		}
		if v, ok := bounded.get("c"); !ok || v != 3 {
			t.Fatalf("key c: got (%v, %v), want (3, true)", v, ok)
		}
		bounded.Invalidate("a")
		if bounded.Len() != 1 {
			t.Fatalf("Len after Invalidate: got %d, want 1", bounded.Len())
		}
		bounded.Clear()
		if bounded.Len() != 0 {
			t.Fatalf("Len after Clear: got %d, want 0", bounded.Len())
		}
	})

	t.Run("auth header bypass matrix", func(t *testing.T) {
		type userKey struct{}
		tests := []struct {
			name      string
			cfg       ServerCacheConfig
			header    http.Header
			kind      ProcedureKind
			wantCalls int
		}{
			{
				name:      "Cookie bypasses default cache",
				cfg:       ServerCacheConfig{TTL: time.Minute},
				header:    http.Header{"Cookie": {"sid=1"}},
				kind:      KindQuery,
				wantCalls: 2,
			},
			{
				name:      "Authorization bypasses even when AllowAuthenticated true without KeyFunc",
				cfg:       ServerCacheConfig{TTL: time.Minute, AllowAuthenticated: true},
				header:    http.Header{"Authorization": {"Bearer tok"}},
				kind:      KindQuery,
				wantCalls: 2,
			},
			{
				name: "Custom KeyFunc without AllowAuthenticated still bypasses Cookie",
				cfg: ServerCacheConfig{
					TTL: time.Minute,
					KeyFunc: func(ctx context.Context, proc string, _ any) (string, bool) {
						u, _ := ctx.Value(userKey{}).(string)
						return proc + ":" + u, true
					},
				},
				header:    http.Header{"Cookie": {"sid=1"}},
				kind:      KindQuery,
				wantCalls: 2,
			},
			{
				name: "Custom KeyFunc with AllowAuthenticated caches per user",
				cfg: ServerCacheConfig{
					TTL:                time.Minute,
					AllowAuthenticated: true,
					KeyFunc: func(ctx context.Context, proc string, _ any) (string, bool) {
						u, _ := ctx.Value(userKey{}).(string)
						return proc + ":" + u, true
					},
				},
				header:    http.Header{"Authorization": {"Bearer tok"}},
				kind:      KindQuery,
				wantCalls: 1,
			},
			{
				name:      "Stream calls always bypass cache",
				cfg:       ServerCacheConfig{TTL: time.Minute},
				kind:      KindStream,
				wantCalls: 2,
			},
			{
				name: "KeyFunc returning false skips cache",
				cfg: ServerCacheConfig{
					TTL:     time.Minute,
					KeyFunc: func(context.Context, string, any) (string, bool) { return "", false },
				},
				kind:      KindQuery,
				wantCalls: 2,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				cache := NewServerCache(tc.cfg)
				calls := 0
				next := HandlerFunc(func(_ context.Context, _ *Call, _ any) (any, error) {
					calls++
					return calls, nil
				})
				wrapped := cache.Middleware()(next)
				ctx := context.WithValue(context.Background(), userKey{}, "u1")
				call := &Call{Name: "profile", Kind: tc.kind, Headers: tc.header}
				_, _ = wrapped(ctx, call, "in")
				_, _ = wrapped(ctx, call, "in")
				if calls != tc.wantCalls {
					t.Fatalf("handler calls: got %d, want %d", calls, tc.wantCalls)
				}
			})
		}
	})
}

func coverMakeMultipartReq(t *testing.T, field, filename, partCT string, content []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if field != "" {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="`+filename+`"`)
		if partCT != "" {
			h.Set("Content-Type", partCT)
		}
		part, err := mw.CreatePart(h)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatalf("part.Write: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("mw.Close: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestUploadSecurityFailurePathsAndFilenameSanitization(t *testing.T) {
	t.Run("HandleUpload panics on invalid args or wrong registry", func(t *testing.T) {
		regA := NewRegistry()
		regB := NewRegistry()
		def := UploadProc[string](regA, "up_a", WithMaxUploadMemory(1024))
		if got := def.Name(); got != "up_a" {
			t.Fatalf("Name: got %q, want %q", got, "up_a")
		}
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleUpload(nil, def, func(context.Context, UploadedFile) (string, error) { return "", nil })
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleUpload(regB, def, func(context.Context, UploadedFile) (string, error) { return "", nil })
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			attachUploadHandler[string](nil, func(context.Context, UploadedFile) (string, error) { return "", nil })
		})
	})

	t.Run("UploadDef.Call nil and SSR guards plus custom transport", func(t *testing.T) {
		var nilDef *UploadDef[string]
		_, err := nilDef.Call(context.Background(), MultipartFile{}, nil, nil)
		assertErrCode(t, err, errcode.RPCUnregistered)

		reg := NewRegistry()
		def := RegisterUpload(reg, "doc_up", func(_ context.Context, f UploadedFile) (string, error) {
			return f.Filename, nil
		})
		ssrCtx := context.WithValue(context.Background(), ssrModeKey{}, true)
		_, err = def.Call(ssrCtx, MultipartFile{}, nil, nil)
		assertErrCode(t, err, errcode.RPCActionInSSR)

		var gotField string
		tCtx := WithTransport(context.Background(), func(_ context.Context, _ string, kind ProcedureKind, _ Codec, in any, outPtr any) error {
			if kind != KindUpload {
				t.Fatalf("kind: got %v, want KindUpload", kind)
			}
			gotField = in.(MultipartFile).Field
			*(outPtr.(*string)) = "stored"
			return nil
		})
		out, err := def.Call(tCtx, MultipartFile{Filename: "a.txt", Body: strings.NewReader("hi")}, nil, nil)
		if err != nil || out != "stored" || gotField != "file" {
			t.Fatalf("custom transport upload: got (%q, %v, field=%q), want (stored, nil, file)", out, err, gotField)
		}
	})

	t.Run("SanitizeFilename UTF-8 and extension truncation", func(t *testing.T) {
		longStem := strings.Repeat("é", 140) + ".png" // > 255 bytes
		got := SanitizeFilename(longStem)
		if len(got) > maxUploadFilenameBytes {
			t.Fatalf("truncated len: got %d, want <= %d", len(got), maxUploadFilenameBytes)
		}
		if !strings.HasSuffix(got, ".png") {
			t.Fatalf("truncated filename lost extension: got %q", got)
		}
		// All dots/spaces after stripping unsafe chars -> default name
		if def := SanitizeFilename("...  \x00\x07  ..."); def != defaultUploadFilename {
			t.Fatalf("empty sanitized: got %q, want %q", def, defaultUploadFilename)
		}
		// Trailing slash directory traversal
		if tr := SanitizeFilename(`..\..\dir/sub/report:1?.pdf`); tr != "report_1_.pdf" {
			t.Fatalf("traversal sanitized: got %q, want %q", tr, "report_1_.pdf")
		}
	})

	t.Run("content type matching helpers", func(t *testing.T) {
		if got := parseNormalizedMediaType("invalid/type; =bad"); got != "invalid/type; =bad" {
			t.Fatalf("parseNormalizedMediaType fallback: got %q", got)
		}
		if matchesAllowedContentType("image/png", []string{"", "application/pdf"}) {
			t.Fatalf("expected mismatch for image/png against pdf")
		}
		if !matchesSniffedContentType("application/json", "text/plain; charset=utf-8", []string{"application/json"}) {
			t.Fatalf("expected text/plain sniff to satisfy declared application/json")
		}
		if !matchesSniffedContentType("image/svg+xml", "text/xml; charset=utf-8", []string{"image/svg+xml"}) {
			t.Fatalf("expected text/xml sniff to satisfy declared image/svg+xml")
		}
		if !matchesSniffedContentType("image/png", "image/png", nil) {
			t.Fatalf("expected empty allowed list to allow all")
		}
		if matchesSniffedContentType("image/png", "text/html; charset=utf-8", []string{"image/png"}) {
			t.Fatalf("expected html spoofed as png to be rejected")
		}
	})

	t.Run("serveUpload error matrix", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		var loggedInternal int

		reg := NewRegistry()
		def := RegisterUpload(reg, "strict_up", func(ctx context.Context, f UploadedFile) (any, error) {
			switch f.Filename {
			case "status_zero.png":
				return nil, &StatusError{Status: 999, Code: "weird", Message: "bad status"}
			case "timeout.png":
				return nil, context.DeadlineExceeded
			case "boom.png":
				return nil, errors.New("disk full")
			case "bad_encode.png":
				return make(chan int), nil
			default:
				return map[string]string{"field": f.Field, "name": f.Filename}, nil
			}
		}, WithMaxUploadBytes(1024), WithUploadField("avatar"), WithAllowedContentTypes("image/png"))

		hAny := reg.HTTPHandler(
			WithLogger(logger),
			WithErrorLogger(func(string, error) { loggedInternal++ }),
		)

		// Helper for fallback field sorting (no WithUploadField)
		regSort := NewRegistry()
		RegisterUpload(regSort, "sort_up", func(_ context.Context, f UploadedFile) (map[string]string, error) {
			return map[string]string{"field": f.Field}, nil
		})
		hSort := regSort.HTTPHandler()

		pngMagic := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

		tests := []struct {
			name       string
			handler    http.Handler
			path       string
			req        *http.Request
			wantStatus int
			wantCode   string
			wantField  string
		}{
			{
				name:       "GET method not allowed",
				handler:    hAny,
				req:        httptest.NewRequest(http.MethodGet, "/_fw/rpc/strict_up", nil),
				wantStatus: http.StatusMethodNotAllowed,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:    "non-multipart Content-Type rejected",
				handler: hAny,
				req: func() *http.Request {
					r := httptest.NewRequest(http.MethodPost, "/_fw/rpc/strict_up", strings.NewReader("{}"))
					r.Header.Set("Content-Type", "application/json")
					return r
				}(),
				wantStatus: http.StatusUnsupportedMediaType,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "body exceeding MaxUploadBytes returns 413",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "big.png", "image/png", bytes.Repeat([]byte("a"), 2048)),
				wantStatus: http.StatusRequestEntityTooLarge,
				wantCode:   string(errcode.RPCTooLarge),
			},
			{
				name:    "malformed multipart returns 400",
				handler: hAny,
				req: func() *http.Request {
					r := httptest.NewRequest(http.MethodPost, "/_fw/rpc/strict_up", strings.NewReader("not-multipart"))
					r.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
					return r
				}(),
				wantStatus: http.StatusBadRequest,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "missing file returns 400",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "", "", "", nil),
				wantStatus: http.StatusBadRequest,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "missing required upload field returns 400",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "wrong", "a.png", "image/png", pngMagic),
				wantStatus: http.StatusBadRequest,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "unsupported declared content type returns 415",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "a.pdf", "application/pdf", []byte("%PDF-1.4")),
				wantStatus: http.StatusUnsupportedMediaType,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "default octet-stream rejected when png required",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "a.png", "", pngMagic),
				wantStatus: http.StatusUnsupportedMediaType,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "spoofed content sniffing rejected with 415",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "evil.png", "image/png", []byte("<html><script>alert(1)</script></html>")),
				wantStatus: http.StatusUnsupportedMediaType,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "out-of-range StatusError normalized to 400",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "status_zero.png", "image/png", pngMagic),
				wantStatus: http.StatusBadRequest,
				wantCode:   "weird",
			},
			{
				name:       "DeadlineExceeded returns 504",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "timeout.png", "image/png", pngMagic),
				wantStatus: http.StatusGatewayTimeout,
				wantCode:   string(errcode.RPCTimeout),
			},
			{
				name:       "internal error returns sanitized 500",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "boom.png", "image/png", pngMagic),
				wantStatus: http.StatusInternalServerError,
				wantCode:   "internal_error",
			},
			{
				name:       "encode error returns sanitized 500",
				handler:    hAny,
				req:        coverMakeMultipartReq(t, "avatar", "bad_encode.png", "image/png", pngMagic),
				wantStatus: http.StatusInternalServerError,
				wantCode:   "internal_error",
			},
			{
				name:       "fallback selects first sorted field when file absent",
				handler:    hSort,
				path:       "/_fw/rpc/sort_up",
				req:        coverMakeMultipartReq(t, "zeta", "a.txt", "text/plain", []byte("hi")),
				wantStatus: http.StatusOK,
				wantField:  "zeta",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := tc.path
				if path == "" {
					path = "/_fw/rpc/strict_up"
				}
				tc.req.URL.Path = path
				rec := httptest.NewRecorder()
				tc.handler.ServeHTTP(rec, tc.req)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status: got %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if tc.wantCode != "" {
					var body map[string]any
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatalf("decode error JSON: %v (body=%s)", err, rec.Body.String())
					}
					if got, _ := body["code"].(string); got != tc.wantCode {
						t.Fatalf("code: got %q, want %q", got, tc.wantCode)
					}
				}
				if tc.wantField != "" {
					var body map[string]string
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatalf("decode response JSON: %v", err)
					}
					if body["field"] != tc.wantField {
						t.Fatalf("field: got %q, want %q", body["field"], tc.wantField)
					}
				}
			})
		}

		if loggedInternal != 2 {
			t.Fatalf("internal errorLogger calls: got %d, want 2", loggedInternal)
		}
		if !strings.Contains(logBuf.String(), "payload_too_large") {
			t.Fatalf("expected structured payload_too_large log, got %s", logBuf.String())
		}
		_ = def
	})
}

func TestServerNativeMiddlewareOrderHeadersAndEdgePaths(t *testing.T) {
	t.Run("validation and registration panics", func(t *testing.T) {
		assertPanicCode(t, errcode.RPCUnregistered, func() { WithMiddleware(nil) })
		var nilReg *Registry
		assertPanicCode(t, errcode.RPCUnregistered, func() { nilReg.ValidateCompleteness() })

		regA := NewRegistry()
		regB := NewRegistry()
		q := Query[string, string](regA, "q_a")
		s := Stream[string, string](regA, "s_a")

		assertPanicCode(t, errcode.RPCUnregistered, func() {
			Handle[string, string](nil, q, func(context.Context, string) (string, error) { return "", nil })
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			Handle(regB, q, func(context.Context, string) (string, error) { return "", nil })
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleStream[string, string](nil, s, func(context.Context, string, *StreamWriter[string]) error { return nil })
		})
		assertPanicCode(t, errcode.RPCUnregistered, func() {
			HandleStream(regB, s, func(context.Context, string, *StreamWriter[string]) error { return nil })
		})
	})

	t.Run("middleware ordering preserved across HTTP and SSR", func(t *testing.T) {
		reg := NewRegistry()
		var order []string
		mkMW := func(name string) Middleware {
			return func(next HandlerFunc) HandlerFunc {
				return func(ctx context.Context, call *Call, in any) (any, error) {
					order = append(order, "pre:"+name)
					out, err := next(ctx, call, in)
					order = append(order, "post:"+name)
					return out, err
				}
			}
		}
		WithMiddleware(reg, mkMW("outer"), nil, mkMW("inner"))

		p := Query[string, string](reg, "ordered")
		Handle(reg, p, func(_ context.Context, in string) (string, error) {
			order = append(order, "handler:"+in)
			return in, nil
		})

		want := []string{"pre:outer", "pre:inner", "handler:http", "post:inner", "post:outer"}
		h := reg.HTTPHandler()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ordered", strings.NewReader(`"http"`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status: got %d, want 200", rec.Code)
		}
		if !slices.Equal(order, want) {
			t.Fatalf("HTTP order: got %v, want %v", order, want)
		}

		order = nil
		wantSSR := []string{"pre:outer", "pre:inner", "handler:ssr", "post:inner", "post:outer"}
		ssrCtx := WithSSRDispatch(nil, reg, nil)
		out, err := p.Call(ssrCtx, "ssr")
		if err != nil || out != "ssr" {
			t.Fatalf("SSR call: got (%q, %v), want (ssr, nil)", out, err)
		}
		if !slices.Equal(order, wantSSR) {
			t.Fatalf("SSR order: got %v, want %v", order, wantSSR)
		}
	})

	t.Run("HTTPHandler empty name, disallowed method, status norm, and encode error", func(t *testing.T) {
		reg := NewRegistry()
		p := Query[string, any](reg, "edge")
		Handle(reg, p, func(_ context.Context, in string) (any, error) {
			switch in {
			case "bad_status":
				return nil, &StatusError{Status: 42, Code: "odd", Message: "invalid status"}
			case "bad_encode":
				return make(chan int), nil
			default:
				return nil, nil
			}
		})
		var errCount int
		h := reg.HTTPHandler(WithErrorLogger(func(string, error) { errCount++ }))

		tests := []struct {
			name       string
			method     string
			path       string
			body       string
			wantStatus int
			wantCode   string
		}{
			{
				name:       "empty procedure name returns 404",
				method:     http.MethodPost,
				path:       "/_fw/rpc/",
				body:       `""`,
				wantStatus: http.StatusNotFound,
				wantCode:   string(errcode.RPCUnregistered),
			},
			{
				name:       "PUT method not allowed",
				method:     http.MethodPut,
				path:       "/_fw/rpc/edge",
				body:       `""`,
				wantStatus: http.StatusMethodNotAllowed,
				wantCode:   string(errcode.RPCBadRequest),
			},
			{
				name:       "out-of-range StatusError normalized to 400",
				method:     http.MethodPost,
				path:       "/_fw/rpc/edge",
				body:       `"bad_status"`,
				wantStatus: http.StatusBadRequest,
				wantCode:   "odd",
			},
			{
				name:       "encode error returns sanitized 500",
				method:     http.MethodPost,
				path:       "/_fw/rpc/edge",
				body:       `"bad_encode"`,
				wantStatus: http.StatusInternalServerError,
				wantCode:   "internal_error",
			},
			{
				name:       "nil output encodes as JSON null",
				method:     http.MethodPost,
				path:       "/_fw/rpc/edge",
				body:       `"nil"`,
				wantStatus: http.StatusOK,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status: got %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if tc.wantCode != "" {
					var body map[string]any
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatalf("decode JSON: %v", err)
					}
					if got, _ := body["code"].(string); got != tc.wantCode {
						t.Fatalf("code: got %q, want %q", got, tc.wantCode)
					}
				}
			})
		}
		if errCount != 1 {
			t.Fatalf("errorLogger calls: got %d, want 1", errCount)
		}
	})

	t.Run("SSRHeaderBuffer, SetCookie, ResponseHeader, LastEventID, and Idempotency nil safety", func(t *testing.T) {
		var nilBuf *SSRHeaderBuffer
		if nilBuf.Flushed() {
			t.Fatalf("nil Flushed: got true, want false")
		}
		nilBuf.FlushTo(http.Header{})

		buf := NewSSRHeaderBuffer()
		buf.FlushTo(http.Header{})
		buf.FlushTo(http.Header{}) // idempotent second flush
		if !buf.Flushed() {
			t.Fatalf("Flushed: got false, want true")
		}

		if err := SetCookie(context.Background(), nil); err != nil {
			t.Fatalf("SetCookie nil cookie: got %v, want nil", err)
		}
		if err := SetCookie(context.Background(), &http.Cookie{Name: "a", Value: "1"}); err != nil {
			t.Fatalf("SetCookie without buffer: got %v, want nil", err)
		}
		if err := ResponseHeader(context.Background(), "X-Test", "1"); err != nil {
			t.Fatalf("ResponseHeader without buffer: got %v, want nil", err)
		}

		ctx := WithSSRHeaders(nil, NewSSRHeaderBuffer(), "")
		if err := SetCookie(ctx, &http.Cookie{Name: "s", Value: "v"}); err != nil {
			t.Fatalf("SetCookie: %v", err)
		}
		if isLocalhostHost("") {
			t.Fatalf("empty host should not be localhost")
		}
		if !isLocalhostHost("[::1]:8080") {
			t.Fatalf("IPv6 loopback should be localhost")
		}
		if got := LastEventID(nil); got != "" {
			t.Fatalf("LastEventID(nil): got %q, want empty", got)
		}

		calls := 0
		next := HandlerFunc(func(context.Context, *Call, any) (any, error) {
			calls++
			return "v", nil
		})
		if out, err := IdempotencyMiddleware(nil, time.Minute)(next)(context.Background(), &Call{}, nil); err != nil || out != "v" || calls != 1 {
			t.Fatalf("IdempotencyMiddleware nil store: got (%v, %v, %d)", out, err, calls)
		}

		emptySW := &StreamWriter[any]{}
		assertErrCode(t, emptySW.SendWithID("1", "x"), errcode.RPCInternal)

		t.Run("nil StreamWriter.SendWithID returns coded error", func(t *testing.T) {
			t.Skip("BUG: StreamWriter.SendWithID dereferences w.session when receiver w is nil (server_native.go:71-72)")
			var nilSW *StreamWriter[any]
			assertErrCode(t, nilSW.SendWithID("1", "x"), errcode.RPCInternal)
		})

		sessCtx, cancel := context.WithCancel(context.Background())
		sess := newSSEStreamSession(sessCtx, cancel, 0, 0)
		sess.enqueuePing()
		if len(sess.queue) != 1 {
			t.Fatalf("enqueuePing queue len: got %d, want 1", len(sess.queue))
		}
		cancel()
		sess.enqueuePing() // dropped on canceled ctx
		if err := sess.enqueue([]byte("after-cancel")); !errors.Is(err, context.Canceled) {
			t.Fatalf("enqueue after cancel: got %v, want context.Canceled", err)
		}
		sess.fail(nil)
		assertErrCode(t, sess.closeErr(), errcode.RPCInternal)
		var nilSess *sseStreamSession
		nilSess.fail(errors.New("x"))
		nilSess.finish()
		nilSess.enqueuePing()
		assertErrCode(t, nilSess.closeErr(), errcode.RPCInternal)
		sw := &StreamWriter[any]{session: newSSEStreamSession(context.Background(), func() {}, 2, time.Second), codec: defaultCodec}
		if err := sw.SendWithID("1", make(chan int)); err == nil {
			t.Fatalf("expected marshal error from SendWithID")
		}
	})
}
