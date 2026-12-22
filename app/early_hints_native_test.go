//go:build !js || !wasm

package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

const earlyHintManifest = `{"buildHash":"abc123def456","assets":{"wasm":"app.abc123def456.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"},"sri":{"app.abc123def456.wasm":"sha384-AAAA"}}`

// earlyHintFS is the asset tree the hint tests serve: a manifest and the three
// bundle files it names.
func earlyHintFS() fstest.MapFS {
	return fstest.MapFS{
		"fw-manifest.json":      {Data: []byte(earlyHintManifest)},
		"app.abc123def456.wasm": {Data: []byte("\x00asm")},
		"wasm_exec.js":          {Data: []byte("")},
		"loader.js":             {Data: []byte("")},
	}
}

// informed is one 1xx response the client saw, with its Link values.
type informed struct {
	code int
	link []string
}

// earlyHintServer serves a probe app over HTTP/1.1 (tls false) or HTTP/2 (tls
// true). mw, when set, wraps the handler the way a compression middleware does.
func earlyHintServer(t *testing.T, tls bool, opts []Option, mw func(http.Handler) http.Handler, hints ...PreloadHint) *httptest.Server {
	t.Helper()
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	a := New(mux, opts...)
	var hnd http.Handler = a.Handler(WithAssets(earlyHintFS()), WithEarlyHints(hints...))
	if mw != nil {
		hnd = mw(hnd)
	}
	srv := httptest.NewUnstartedServer(hnd)
	if tls {
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv
}

// earlyHintGet sends one request over a real connection and records every 1xx
// response the client receives, in order.
func earlyHintGet(t *testing.T, srv *httptest.Server, method, path string, headers map[string]string) ([]informed, *http.Response, string) {
	t.Helper()
	client := srv.Client()
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.ForceAttemptHTTP2 = true
	}
	var got []informed
	trace := &httptrace.ClientTrace{
		Got1xxResponse: func(code int, hdr textproto.MIMEHeader) error {
			got = append(got, informed{code: code, link: hdr.Values("Link")})
			return nil
		},
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), method, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return got, resp, string(body)
}

// hasLink reports whether one of the values names the href with the given rel
// parameters, such as `as=font`.
func hasLink(values []string, href string, params ...string) bool {
	for _, v := range values {
		if !strings.HasPrefix(v, "<"+href+">") {
			continue
		}
		ok := true
		for _, p := range params {
			if !strings.Contains(v, p) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

var earlyFontHint = PreloadHint{Href: "/fonts/x.woff2", As: "font", CrossOrigin: true}

func TestEarlyHintsHTTP2SendsOne103WithLinks(t *testing.T) {
	srv := earlyHintServer(t, true, nil, nil, earlyFontHint)
	got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", nil)
	if resp.ProtoMajor != 2 {
		t.Fatalf("protocol = HTTP/%d, want HTTP/2", resp.ProtoMajor)
	}
	if len(got) != 1 || got[0].code != http.StatusEarlyHints {
		t.Fatalf("1xx responses = %+v, want one 103", got)
	}
	for _, want := range []struct {
		href   string
		params []string
	}{
		{"/_fw/assets/loader.js", []string{"as=script"}},
		{"/_fw/assets/wasm_exec.js", []string{"as=script"}},
		{"/_fw/assets/app.abc123def456.wasm", []string{"as=fetch", `crossorigin="anonymous"`, "fetchpriority=low"}},
		{"/fonts/x.woff2", []string{"as=font", `crossorigin="anonymous"`}},
	} {
		if !hasLink(got[0].link, want.href, want.params...) {
			t.Errorf("103 Link lacks %s with %v: %v", want.href, want.params, got[0].link)
		}
		if !hasLink(resp.Header.Values("Link"), want.href, want.params...) {
			t.Errorf("final Link lacks %s with %v: %v", want.href, want.params, resp.Header.Values("Link"))
		}
	}
}

func TestEarlyHintsHTTP1LinkOnlyNo1xx(t *testing.T) {
	srv := earlyHintServer(t, false, nil, nil, earlyFontHint)
	got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", nil)
	if resp.ProtoMajor != 1 {
		t.Fatalf("protocol = HTTP/%d, want HTTP/1.x", resp.ProtoMajor)
	}
	if len(got) != 0 {
		t.Errorf("HTTP/1.1 got 1xx responses %+v, want none", got)
	}
	if !hasLink(resp.Header.Values("Link"), "/fonts/x.woff2", "as=font") {
		t.Errorf("HTTP/1.1 final response lacks the font Link: %v", resp.Header.Values("Link"))
	}
	if !hasLink(resp.Header.Values("Link"), "/_fw/assets/loader.js", "as=script") {
		t.Errorf("HTTP/1.1 final response lacks the loader Link: %v", resp.Header.Values("Link"))
	}
}

// TestEarlyHintsDeferredModeOmitsWasm checks the agreement with the load mode:
// a deferred WithClientLoad preloads no module, so no hint names it either.
func TestEarlyHintsDeferredModeOmitsWasm(t *testing.T) {
	for _, mode := range []ClientLoad{LoadAfterPaint, LoadIdle} {
		t.Run(mode.String(), func(t *testing.T) {
			srv := earlyHintServer(t, true, []Option{WithClientLoad(mode)}, nil)
			got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", nil)
			if len(got) != 1 {
				t.Fatalf("1xx responses = %+v, want one 103 with the bundle scripts", got)
			}
			for _, v := range append(got[0].link, resp.Header.Values("Link")...) {
				if strings.Contains(v, "app.abc123def456.wasm") {
					t.Errorf("deferred mode hints the Wasm module: %s", v)
				}
			}
			if !hasLink(got[0].link, "/_fw/assets/loader.js", "as=script") {
				t.Errorf("103 lacks the loader Link: %v", got[0].link)
			}
		})
	}
}

// TestEarlyHintsNotOnErrorOrNonDocument checks that only a GET document with
// a 200 status gets hints: a 404, a HEAD request and a static asset get none.
func TestEarlyHintsNotOnErrorOrNonDocument(t *testing.T) {
	srv := earlyHintServer(t, true, nil, nil, earlyFontHint)
	for _, tc := range []struct {
		name, method, path string
		status             int
	}{
		{"not found", http.MethodGet, "/missing", http.StatusNotFound},
		{"head request", http.MethodHead, "/", http.StatusOK},
		{"static asset", http.MethodGet, "/_fw/assets/loader.js", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, resp, _ := earlyHintGet(t, srv, tc.method, tc.path, nil)
			if len(got) != 0 {
				t.Errorf("1xx responses = %+v, want none", got)
			}
			if resp.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if v := resp.Header.Values("Link"); len(v) != 0 {
				t.Errorf("Link on %s: %v", tc.name, v)
			}
		})
	}
}

// TestEarlyHintWriterStatusGate checks the rule the wrapper applies, with no
// network in the way: only a 200 gets the Link headers and the 103.
func TestEarlyHintWriterStatusGate(t *testing.T) {
	links := []string{"</x.js>; rel=preload; as=script"}
	for _, tc := range []struct {
		name    string
		code    int
		want103 bool
	}{
		{"ok sends 103", http.StatusOK, true},
		{"redirect sends none", http.StatusFound, false},
		{"server error sends none", http.StatusInternalServerError, false},
		{"not found sends none", http.StatusNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &statusTrace{header: http.Header{}}
			w := &earlyHintWriter{ResponseWriter: rec, links: links, hint103: true}
			w.WriteHeader(tc.code)
			if got := rec.codes; len(got) == 0 || got[len(got)-1] != tc.code {
				t.Fatalf("codes = %v, want the final %d", got, tc.code)
			}
			has103 := len(rec.codes) == 2 && rec.codes[0] == http.StatusEarlyHints
			if has103 != tc.want103 {
				t.Errorf("103 sent = %v, want %v (codes %v)", has103, tc.want103, rec.codes)
			}
			linked := len(rec.header.Values("Link")) > 0
			if linked != tc.want103 {
				t.Errorf("Link on the final response = %v, want %v", linked, tc.want103)
			}
		})
	}
}

// TestEarlyHintWriterImplicitOKAndHTTP1 checks that a body write with no
// WriteHeader still commits the hints, and that HTTP/1.x never gets a 103.
func TestEarlyHintWriterImplicitOKAndHTTP1(t *testing.T) {
	links := []string{"</x.js>; rel=preload; as=script"}
	rec := &statusTrace{header: http.Header{}}
	w := &earlyHintWriter{ResponseWriter: rec, links: links, hint103: true}
	if _, err := w.Write([]byte("body")); err != nil {
		t.Fatal(err)
	}
	if len(rec.codes) != 2 || rec.codes[0] != http.StatusEarlyHints || rec.codes[1] != http.StatusOK {
		t.Errorf("codes = %v, want [103 200]", rec.codes)
	}
	rec1 := &statusTrace{header: http.Header{}}
	w1 := &earlyHintWriter{ResponseWriter: rec1, links: links, hint103: false}
	w1.WriteHeader(http.StatusOK)
	if len(rec1.codes) != 1 || rec1.codes[0] != http.StatusOK {
		t.Errorf("HTTP/1.x codes = %v, want [200]", rec1.codes)
	}
	if len(rec1.header.Values("Link")) != 1 {
		t.Errorf("HTTP/1.x Link = %v, want one value", rec1.header.Values("Link"))
	}
}

// statusTrace records the status codes a writer is given, in order.
type statusTrace struct {
	header http.Header
	codes  []int
}

func (s *statusTrace) Header() http.Header { return s.header }
func (s *statusTrace) Write(p []byte) (int, error) {
	return len(p), nil
}
func (s *statusTrace) WriteHeader(code int) { s.codes = append(s.codes, code) }

// TestEarlyHintsRejectHeaderInjection checks that a hint carrying a line break
// or a quote never reaches a header, and that a valid hint beside it still does.
func TestEarlyHintsRejectHeaderInjection(t *testing.T) {
	bad := []PreloadHint{
		{Href: "/a\r\nSet-Cookie: pwned=1", As: "script"},
		{Href: "/a\"; rel=stylesheet", As: "script"},
		{Href: "/a b", As: "script"},
		{Href: "//evil.example/x.js", As: "script"},
		{Href: "https://evil.example/x.js", As: "script"},
		{Href: "/x.js", As: "script\r\nX: y"},
		{Href: "/x.js", As: "unknown"},
	}
	srv := earlyHintServer(t, true, nil, nil, append(bad, PreloadHint{Href: "/ok.css", As: "style"})...)
	got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", nil)
	for _, v := range append(resp.Header.Values("Link"), got[0].link...) {
		if strings.Contains(v, "evil") || strings.Contains(v, "pwned") || strings.Contains(v, "X: y") || strings.Contains(v, "b\"") {
			t.Errorf("injected Link value %q", v)
		}
	}
	if resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("Set-Cookie injected: %q", resp.Header.Get("Set-Cookie"))
	}
	if !hasLink(resp.Header.Values("Link"), "/ok.css", "as=style") {
		t.Errorf("the valid hint is missing: %v", resp.Header.Values("Link"))
	}
}

// TestEarlyHintsThroughCompression checks that a gzip middleware in front of
// the handler passes the 103 through, and that the final response is still
// compressed and carries the Link headers.
func TestEarlyHintsThroughCompression(t *testing.T) {
	srv := earlyHintServer(t, true, nil, NewGzipMiddleware(0), earlyFontHint)
	got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", map[string]string{"Accept-Encoding": "gzip"})
	if len(got) != 1 || got[0].code != http.StatusEarlyHints {
		t.Fatalf("1xx responses through gzip = %+v, want one 103", got)
	}
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Errorf("Content-Encoding = %q, want gzip", resp.Header.Get("Content-Encoding"))
	}
	if !hasLink(resp.Header.Values("Link"), "/fonts/x.woff2", "as=font") {
		t.Errorf("final Link through gzip lacks the font hint: %v", resp.Header.Values("Link"))
	}
}

// TestEarlyHintsOffByDefault checks that no Link or 103 is sent without the option.
func TestEarlyHintsOffByDefault(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	srv := httptest.NewUnstartedServer(New(mux).Handler(WithAssets(earlyHintFS())))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	got, resp, _ := earlyHintGet(t, srv, http.MethodGet, "/", nil)
	if len(got) != 0 || len(resp.Header.Values("Link")) != 0 {
		t.Errorf("without WithEarlyHints: 1xx %+v, Link %v", got, resp.Header.Values("Link"))
	}
}

// TestInformationalPassesThroughWrappers checks that each response wrapper on
// the document path forwards a 1xx without taking it as the final status, so the
// 200 that follows is still the status the client sees and the wrapper records.
func TestInformationalPassesThroughWrappers(t *testing.T) {
	wrappers := map[string]func(w http.ResponseWriter) http.ResponseWriter{
		"status recorder": func(w http.ResponseWriter) http.ResponseWriter {
			return &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		},
		"micro cache capture": func(w http.ResponseWriter) http.ResponseWriter {
			return &microCacheCaptureWriter{w: w, maxBodyBytes: 1 << 20}
		},
		"route cache capture": func(w http.ResponseWriter) http.ResponseWriter {
			return &routeCacheCaptureWriter{w: w, maxBodyBytes: 1 << 20}
		},
		"cache control": func(w http.ResponseWriter) http.ResponseWriter {
			return &cacheControlWriter{ResponseWriter: w}
		},
		"trusted types": func(w http.ResponseWriter) http.ResponseWriter {
			return &trustedTypesResponseWriter{ResponseWriter: w}
		},
		"rolling deploy fallback": func(w http.ResponseWriter) http.ResponseWriter {
			return &assetFallbackWriter{ResponseWriter: w, header: http.Header{}}
		},
	}
	for name, wrap := range wrappers {
		t.Run(name, func(t *testing.T) {
			rec := &statusTrace{header: http.Header{}}
			w := wrap(rec)
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusOK)
			if len(rec.codes) != 2 || rec.codes[0] != http.StatusEarlyHints || rec.codes[1] != http.StatusOK {
				t.Errorf("codes reaching the client = %v, want [103 200]", rec.codes)
			}
		})
	}
}
