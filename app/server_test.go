//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

type testObserver struct {
	started bool
	ended   bool
	status  int
}

func (o *testObserver) OnRenderStart(ctx context.Context, _ string, _ bool) context.Context {
	o.started = true
	return ctx
}

func (o *testObserver) OnRenderEnd(_ context.Context, status int, _ time.Duration, _ error) {
	o.ended = true
	o.status = status
}

func TestHandlerSecurityHeadersAndCOI(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.H1(h.T("Home"))
	})
	a := New(mux)

	obs := &testObserver{}
	hnd := a.Handler(
		WithCSPNonce(func(*http.Request) string { return "fixednonce" }),
		WithCrossOriginIsolation(),
		WithObserver(obs),
	)

	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", rec.Code)
	}
	if !obs.started || !obs.ended || obs.status != http.StatusOK {
		t.Fatalf("observer not invoked properly: %+v", obs)
	}

	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'self'",
		"'nonce-fixednonce'",
		"'wasm-unsafe-eval'",
		"object-src 'none'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q: %s", want, csp)
		}
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("Referrer-Policy = %q", got)
	}
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("COOP = %q, want same-origin", got)
	}
	if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != "credentialless" {
		t.Errorf("COEP = %q, want credentialless", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}

	// COEPRequireCorp mode
	hndCorp := a.Handler(WithCrossOriginIsolation(COEPRequireCorp))
	recCorp := httptest.NewRecorder()
	hndCorp.ServeHTTP(recCorp, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := recCorp.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("COEP = %q, want require-corp", got)
	}
}

func TestHandlerAssetsAndAcceptEncoding(t *testing.T) {
	manifest := `{
		"schemaVersion": 1,
		"buildHash": "abc123",
		"features": {"ssrMode": "buffered", "preWasmStreamSwap": false},
		"assets": {"wasm": "app.abc123.wasm", "wasmExec": "wasm_exec.abc123.js", "loader": "loader.abc123.js"},
		"sri": {"app.abc123.wasm": "sha384-wasm", "loader.abc123.js": "sha384-ldr"}
	}`
	fsys := fstest.MapFS{
		"dist/fw-manifest.json":    {Data: []byte(manifest)},
		"dist/app.abc123.wasm":     {Data: []byte("raw-wasm-bytes")},
		"dist/app.abc123.wasm.br":  {Data: []byte("br-wasm-bytes")},
		"dist/app.abc123.wasm.gz":  {Data: []byte("gz-wasm-bytes")},
		"dist/app.abc123.wasm.zst": {Data: []byte("zst-wasm-bytes")},
		"dist/wasm_exec.abc123.js": {Data: []byte("console.log(1)")},
		"dist/loader.abc123.js":    {Data: []byte("console.log(2)")},
		"dist/app.css":             {Data: []byte("body{margin:0}")},
		"dist/icon.svg":            {Data: []byte("<svg></svg>")},
	}

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
	a := New(mux)
	hnd := a.Handler(WithAssets(fsys))

	// Check HTML includes preload + manifest build hash + SRI loader script.
	recHTML := httptest.NewRecorder()
	hnd.ServeHTTP(recHTML, httptest.NewRequest(http.MethodGet, "/", nil))
	htmlBody := recHTML.Body.String()
	if !strings.Contains(htmlBody, `/_fw/assets/app.abc123.wasm`) || !strings.Contains(htmlBody, `integrity="sha384-ldr"`) {
		t.Errorf("expected manifest preload & SRI loader in HTML: %s", htmlBody)
	}

	cases := []struct {
		name       string
		acceptEnc  string
		wantEnc    string
		wantBody   string
		wantStatus int
	}{
		{"zstd_preferred", "zstd, br, gzip", "zstd", "zst-wasm-bytes", http.StatusOK},
		{"br_preferred", "br, gzip", "br", "br-wasm-bytes", http.StatusOK},
		{"br_q0_falls_back_to_gzip", "br;q=0, gzip;q=0.8", "gzip", "gz-wasm-bytes", http.StatusOK},
		{"identity_only", "", "", "raw-wasm-bytes", http.StatusOK},
		{"wildcard_q0_rejects_identity", "*;q=0", "", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.abc123.wasm", nil)
			if tc.acceptEnc != "" {
				req.Header.Set("Accept-Encoding", tc.acceptEnc)
			}
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			if got := rec.Header().Get("Content-Encoding"); got != tc.wantEnc {
				t.Errorf("Content-Encoding = %q, want %q", got, tc.wantEnc)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/wasm" {
				t.Errorf("Content-Type = %q, want application/wasm", got)
			}
			if got := rec.Header().Get("Vary"); got != "Accept-Encoding" {
				t.Errorf("Vary = %q, want Accept-Encoding", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
				t.Errorf("Cache-Control = %q", got)
			}
			if rec.Body.String() != tc.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.wantBody)
			}
			etag := rec.Header().Get("ETag")
			if tc.wantEnc != "" && !strings.HasSuffix(etag, `"-`+tc.wantEnc+`"`) && !strings.Contains(etag, "-"+tc.wantEnc+`"`) {
				t.Errorf("expected representation-scoped ETag with -%s, got %s", tc.wantEnc, etag)
			}

			// If-None-Match -> 304
			req304 := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.abc123.wasm", nil)
			if tc.acceptEnc != "" {
				req304.Header.Set("Accept-Encoding", tc.acceptEnc)
			}
			req304.Header.Set("If-None-Match", etag)
			rec304 := httptest.NewRecorder()
			hnd.ServeHTTP(rec304, req304)
			if rec304.Code != http.StatusNotModified {
				t.Errorf("If-None-Match status = %d, want 304", rec304.Code)
			}
		})
	}

	// Path traversal blocked
	recTrav := httptest.NewRecorder()
	hnd.ServeHTTP(recTrav, httptest.NewRequest(http.MethodGet, "/_fw/assets/../fw-manifest.json", nil))
	if recTrav.Code != http.StatusNotFound {
		t.Errorf("path traversal status = %d, want 404", recTrav.Code)
	}

	// Content-Type checks for .js, .css, .svg, .json
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/_fw/assets/loader.abc123.js", "application/javascript; charset=utf-8"},
		{"/_fw/assets/app.css", "text/css; charset=utf-8"},
		{"/_fw/assets/icon.svg", "image/svg+xml"},
		{"/_fw/assets/fw-manifest.json", "application/json; charset=utf-8"},
	} {
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != tc.want {
			t.Errorf("%s: code=%d ct=%q, want 200 %q", tc.path, rec.Code, rec.Header().Get("Content-Type"), tc.want)
		}
	}
}

func TestHandlerPWAHealthCSRAndRPC(t *testing.T) {
	reg := rpc.NewRegistry()
	pingQ := rpc.Query[string, string](reg, "ping")
	rpc.Handle(reg, pingQ, func(_ context.Context, s string) (string, error) {
		return "pong:" + s, nil
	})

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.H1(h.T("SSR Body")) })
	a := New(mux, WithRPC(reg), WithBuildHash("v1"))

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hnd := a.Handler(
		WithPWA(pwa.ServerConfig{Name: "MyApp", StartURL: "/"}),
		WithHealthChecks("/livez", "/readyz"),
		WithTrustedOrigins("https://trusted.example"),
		WithLogger(logger),
		WithStreamTimeout(5*time.Second),
		WithPreWasmStreamSwap(),
	)

	// Health checks
	for _, path := range []string{"/livez", "/readyz"} {
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", path, rec.Code)
		}
	}

	// PWA endpoints
	recMan := httptest.NewRecorder()
	hnd.ServeHTTP(recMan, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	if recMan.Code != http.StatusOK || recMan.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(recMan.Body.String(), "MyApp") {
		t.Errorf("unexpected manifest response: code=%d cc=%s body=%s", recMan.Code, recMan.Header().Get("Cache-Control"), recMan.Body.String())
	}

	recSW := httptest.NewRecorder()
	hnd.ServeHTTP(recSW, httptest.NewRequest(http.MethodGet, "/sw.js", nil))
	if recSW.Code != http.StatusOK || recSW.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(recSW.Body.String(), "FW_SW_CONFIG") {
		t.Errorf("unexpected sw.js response: code=%d", recSW.Code)
	}

	// RPC endpoint with CORP header
	reqRPC := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ping", bytes.NewBufferString(`"hi"`))
	reqRPC.Header.Set("Content-Type", "application/json")
	recRPC := httptest.NewRecorder()
	hnd.ServeHTTP(recRPC, reqRPC)
	if recRPC.Code != http.StatusOK || recRPC.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Errorf("unexpected RPC response: code=%d corp=%s body=%s", recRPC.Code, recRPC.Header().Get("Cross-Origin-Resource-Policy"), recRPC.Body.String())
	}

	// CSR mode does not render route component body
	hndCSR := a.Handler(WithSSRMode(SSRCSR))
	recCSR := httptest.NewRecorder()
	hndCSR.ServeHTTP(recCSR, httptest.NewRequest(http.MethodGet, "/", nil))
	if recCSR.Code != http.StatusOK || strings.Contains(recCSR.Body.String(), "SSR Body") {
		t.Errorf("CSR mode should not execute route component: %s", recCSR.Body.String())
	}

	// Buffered mode redirect
	muxRedir := router.New()
	muxRedir.Handle("/go", func(context.Context, *router.Context) h.Node { return h.T("no") },
		router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
			return router.ExternalRedirect("https://example.org", http.StatusFound)
		}))
	hndBuf := New(muxRedir).Handler(WithSSRMode(SSRBuffered))
	recBuf := httptest.NewRecorder()
	hndBuf.ServeHTTP(recBuf, httptest.NewRequest(http.MethodGet, "/go", nil))
	if recBuf.Code != http.StatusFound || recBuf.Header().Get("Location") != "https://example.org" {
		t.Errorf("buffered redirect: code=%d loc=%q", recBuf.Code, recBuf.Header().Get("Location"))
	}

	// Stream mode redirect + unregistered RPC 404
	hndStream := New(muxRedir).Handler(WithSSRMode(SSRStream))
	recStreamRedir := httptest.NewRecorder()
	hndStream.ServeHTTP(recStreamRedir, httptest.NewRequest(http.MethodGet, "/go", nil))
	if recStreamRedir.Code != http.StatusFound || recStreamRedir.Header().Get("Location") != "https://example.org" {
		t.Errorf("stream redirect: code=%d loc=%q", recStreamRedir.Code, recStreamRedir.Header().Get("Location"))
	}
	recNoRPC := httptest.NewRecorder()
	hndStream.ServeHTTP(recNoRPC, httptest.NewRequest(http.MethodPost, "/_fw/rpc/missing", nil))
	if recNoRPC.Code != http.StatusNotFound {
		t.Errorf("unregistered rpc: code=%d, want 404", recNoRPC.Code)
	}
}

func TestNewServerDefaultsAndLifecycle(t *testing.T) {
	srv := NewServer("127.0.0.1:0", http.NewServeMux(), WithShutdownTimeout(2*time.Second))
	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want 5s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 15*time.Second {
		t.Errorf("ReadTimeout = %v, want 15s", srv.ReadTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Errorf("IdleTimeout = %v, want 60s", srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want 0", srv.WriteTimeout)
	}
	if srv.MaxHeaderBytes != 64<<10 {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 64<<10)
	}

	// ListenAndServeContext reports no bound address, so reserve two free ports
	// first and wait until both accept connections before shutting down.
	addr, debugAddr := freeLocalAddr(t), freeLocalAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errCh := make(chan error, 1)
	go func() {
		errCh <- ListenAndServeContext(ctx, addr, http.NewServeMux(), WithDebugAddr(debugAddr), WithShutdownTimeout(time.Second))
	}()
	waitDial(t, addr)
	waitDial(t, debugAddr)
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("ListenAndServeContext returned error on graceful shutdown: %v", err)
	}
}

// freeLocalAddr returns a loopback address that was free a moment ago.
func freeLocalAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("release loopback port: %v", err)
	}
	return addr
}

// waitDial polls addr until a TCP connection succeeds or a deadline passes. It
// waits on a real listening socket, so synctest cannot model it.
func waitDial(t *testing.T, addr string) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		if conn, err := net.Dial("tcp", addr); err == nil {
			_ = conn.Close()
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("nothing listening on %s after 5s", addr)
		case <-tick.C:
		}
	}
}

func TestSSRTagAndAttrValidation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tree := h.Fragment(
		&view.ElementNode{Tag: "div onclick=alert(1)", Items: []view.Item{view.TextNode{Content: "bad1"}}},
		&view.ElementNode{Tag: "1bad", Items: []view.Item{view.TextNode{Content: "bad2"}}},
		&view.ElementNode{Tag: "div><script", Items: []view.Item{view.TextNode{Content: "bad3"}}},
		&view.ElementNode{
			Tag: "my-widget",
			Items: []view.Item{
				view.Attr{Name: "data-id", Value: "42", Set: true},
				view.Attr{Name: "xml:lang", Value: "en", Set: true},
				view.Attr{Name: "aria.label", Value: "ok", Set: true},
				view.Attr{Name: "bad attr", Value: "x", Set: true},
				view.Attr{Name: "1num", Value: "x", Set: true},
				view.Attr{Name: "x=y", Value: "x", Set: true},
				view.Attr{Name: "onclick", Value: "evil()", Set: true},
				view.DynamicAttr{Name: "bad>attr", Eval: func(view.TrackToken) string { return "x" }},
				view.DynamicAttr{Name: "data-dyn", Eval: func(view.TrackToken) string { return "yes" }},
				view.DynamicBoolAttr{Name: "onmouseover", Eval: func(view.TrackToken) bool { return true }},
				view.DynamicBoolAttr{Name: "bad bool", Eval: func(view.TrackToken) bool { return true }},
				view.DynamicBoolAttr{Name: "hidden", Eval: func(view.TrackToken) bool { return true }},
				view.TextNode{Content: "safe"},
			},
		},
	)

	got := RenderNodeSSR(ctx, tree, nil, nil, nil)
	for _, forbidden := range []string{"bad1", "bad2", "bad3", "onclick", "bad attr", "1num", "x=y", "bad>attr", "onmouseover", "bad bool"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("SSR output leaked invalid tag/attr %q: %s", forbidden, got)
		}
	}
	for _, want := range []string{`<my-widget`, `data-id="42"`, `xml:lang="en"`, `aria.label="ok"`, `data-dyn="yes"`, ` hidden`, `>safe</my-widget>`} {
		if !strings.Contains(got, want) {
			t.Errorf("SSR output missing valid content %q: %s", want, got)
		}
	}
}

type deadlineTrackingWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	flushes   int
	onFlush   func()
}

func (d *deadlineTrackingWriter) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func (d *deadlineTrackingWriter) Flush() {
	d.flushes++
	d.ResponseRecorder.Flush()
	if d.onFlush != nil {
		d.onFlush()
	}
}

func TestRenderToStreamSetsPerFlushWriteDeadline(t *testing.T) {
	gate := newFlushGate()
	mux := router.New()
	mux.Handle("/stream", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, gatedFetch(gate, "chunk-ok", nil))
		return h.Div(
			h.Suspense(h.Span(h.T("loading")), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Span(h.T(v.Peek()))
				})
			}),
		)
	})

	a := New(mux)
	dtw := &deadlineTrackingWriter{ResponseRecorder: httptest.NewRecorder(), onFlush: gate.release}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	if err := a.RenderToStream(context.Background(), dtw, req); err != nil {
		t.Fatalf("RenderToStream error: %v", err)
	}
	if !strings.Contains(dtw.Body.String(), "chunk-ok") {
		t.Fatalf("expected streamed chunk in body: %s", dtw.Body.String())
	}
	// Shell + at least 1 chunk + closing </body></html> suffix = >= 3 SetWriteDeadline calls.
	if len(dtw.deadlines) < 3 {
		t.Fatalf("expected >= 3 SetWriteDeadline calls (shell, chunk, suffix), got %d", len(dtw.deadlines))
	}
	for i, dl := range dtw.deadlines {
		if dl.Before(time.Now().Add(10 * time.Second)) {
			t.Errorf("deadline[%d] = %v unexpectedly short", i, dl)
		}
	}
}

type countingAssetFS struct {
	data    []byte
	modTime time.Time
	reads   atomic.Int64
	seeks   atomic.Int64
}

func (c *countingAssetFS) Open(name string) (fs.File, error) {
	if name != "app.wasm" {
		return nil, fs.ErrNotExist
	}
	return &countingAssetFile{fs: c, r: bytes.NewReader(c.data)}, nil
}

type countingAssetFile struct {
	fs *countingAssetFS
	r  *bytes.Reader
}

func (f *countingAssetFile) Stat() (fs.FileInfo, error) {
	return countingFileInfo{name: "app.wasm", size: int64(len(f.fs.data)), modTime: f.fs.modTime}, nil
}

func (f *countingAssetFile) Read(p []byte) (int, error) {
	f.fs.reads.Add(1)
	return f.r.Read(p)
}

func (f *countingAssetFile) Seek(offset int64, whence int) (int64, error) {
	f.fs.seeks.Add(1)
	return f.r.Seek(offset, whence)
}

func (f *countingAssetFile) Close() error { return nil }

type countingFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (fi countingFileInfo) Name() string       { return fi.name }
func (fi countingFileInfo) Size() int64        { return fi.size }
func (fi countingFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi countingFileInfo) ModTime() time.Time { return fi.modTime }
func (fi countingFileInfo) IsDir() bool        { return false }
func (fi countingFileInfo) Sys() any           { return nil }

func TestServeAssetETagCachingAndServeContent(t *testing.T) {
	fsys := &countingAssetFS{
		data:    bytes.Repeat([]byte("wasm-binary-chunk-"), 256),
		modTime: time.Unix(1700000000, 0).UTC(),
	}

	// 1. Initial GET computes ETag and serves via http.ServeContent.
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.wasm", nil)
	if !serveAssetFromFS(rec1, req1, fsys, "app.wasm") {
		t.Fatal("expected serveAssetFromFS to handle app.wasm")
	}
	if rec1.Code != http.StatusOK || !bytes.Equal(rec1.Body.Bytes(), fsys.data) {
		t.Fatalf("first GET failed: status=%d len=%d", rec1.Code, rec1.Body.Len())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag")
	}
	if fsys.seeks.Load() == 0 {
		t.Error("expected Seek calls via io.ReadSeeker + http.ServeContent")
	}
	readsOnMiss := fsys.reads.Load()
	if readsOnMiss == 0 {
		t.Fatal("expected Read calls on cache miss")
	}

	// 2. Repeated 304 If-None-Match hits cache with ZERO Read() calls.
	fsys.reads.Store(0)
	rec304 := httptest.NewRecorder()
	req304 := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.wasm", nil)
	req304.Header.Set("If-None-Match", etag)
	if !serveAssetFromFS(rec304, req304, fsys, "app.wasm") {
		t.Fatal("expected serveAssetFromFS to handle 304")
	}
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", rec304.Code)
	}
	if got := fsys.reads.Load(); got != 0 {
		t.Errorf("expected 0 Read() calls on cached 304, got %d", got)
	}

	// 3. Repeated HEAD hits cache with ZERO Read() calls.
	fsys.reads.Store(0)
	recHead := httptest.NewRecorder()
	reqHead := httptest.NewRequest(http.MethodHead, "/_fw/assets/app.wasm", nil)
	if !serveAssetFromFS(recHead, reqHead, fsys, "app.wasm") {
		t.Fatal("expected serveAssetFromFS to handle HEAD")
	}
	if recHead.Code != http.StatusOK || recHead.Header().Get("ETag") != etag {
		t.Fatalf("HEAD failed: status=%d etag=%q", recHead.Code, recHead.Header().Get("ETag"))
	}
	if got := fsys.reads.Load(); got != 0 {
		t.Errorf("expected 0 Read() calls on cached HEAD, got %d", got)
	}

	// 4. Subsequent GET only reads once (for ServeContent streaming), fewer reads than cache miss!
	fsys.reads.Store(0)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.wasm", nil)
	if !serveAssetFromFS(rec2, req2, fsys, "app.wasm") {
		t.Fatal("expected serveAssetFromFS to handle cached GET")
	}
	if rec2.Code != http.StatusOK || !bytes.Equal(rec2.Body.Bytes(), fsys.data) {
		t.Fatalf("cached GET failed: status=%d", rec2.Code)
	}
	if got := fsys.reads.Load(); got >= readsOnMiss {
		t.Errorf("expected cached GET reads (%d) < miss reads (%d)", got, readsOnMiss)
	}
}

func TestHandlerClearsWriteDeadlineOnReturn(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("hello"))
	})
	a := New(mux)

	for _, tc := range []struct {
		name string
		mode SSRMode
	}{
		{name: "SSRCSR", mode: SSRCSR},
		{name: "SSRBuffered", mode: SSRBuffered},
		{name: "SSRStream", mode: SSRStream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := a.Handler(WithSSRMode(tc.mode))
			dtw := &deadlineTrackingWriter{ResponseRecorder: httptest.NewRecorder()}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			handler.ServeHTTP(dtw, req)
			if dtw.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", dtw.Code)
			}
			if len(dtw.deadlines) < 2 {
				t.Fatalf("expected at least 2 SetWriteDeadline calls (set + clear), got %d", len(dtw.deadlines))
			}
			if dtw.deadlines[0].IsZero() {
				t.Errorf("expected first deadline to be non-zero")
			}
			last := dtw.deadlines[len(dtw.deadlines)-1]
			if !last.IsZero() {
				t.Errorf("expected final SetWriteDeadline to clear deadline to zero time, got %v", last)
			}
		})
	}
}
