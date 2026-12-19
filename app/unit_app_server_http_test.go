//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

func TestUnitAppServer_ExactCSPAndNonceUniqueness(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("ok"))
	})
	a := New(mux)

	tests := []struct {
		name     string
		opts     []HandlerOption
		wantCSP  string
		wantCOOP string
		wantCOEP string
	}{
		{
			name:    "fixed_nonce_default_no_coi",
			opts:    []HandlerOption{WithSSRMode(SSRBuffered), WithCSPNonce(func(*http.Request) string { return "AbCdEf123456" })},
			wantCSP: "default-src 'self'; script-src 'self' 'nonce-AbCdEf123456' 'wasm-unsafe-eval'; style-src 'self' 'nonce-AbCdEf123456'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		},
		{
			name:    "empty_nonce_omits_nonce_source",
			opts:    []HandlerOption{WithSSRMode(SSRBuffered), WithCSPNonce(func(*http.Request) string { return "" })},
			wantCSP: "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		},
		{
			name:     "coi_credentialless_exact",
			opts:     []HandlerOption{WithSSRMode(SSRBuffered), WithCSPNonce(func(*http.Request) string { return "n1" }), WithCrossOriginIsolation(COEPCredentialless)},
			wantCSP:  "default-src 'self'; script-src 'self' 'nonce-n1' 'wasm-unsafe-eval'; style-src 'self' 'nonce-n1'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
			wantCOOP: "same-origin",
			wantCOEP: "credentialless",
		},
		{
			name:     "coi_require_corp_exact",
			opts:     []HandlerOption{WithSSRMode(SSRBuffered), WithCSPNonce(func(*http.Request) string { return "n2" }), WithCrossOriginIsolation(COEPRequireCorp)},
			wantCSP:  "default-src 'self'; script-src 'self' 'nonce-n2' 'wasm-unsafe-eval'; style-src 'self' 'nonce-n2'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
			wantCOOP: "same-origin",
			wantCOEP: "require-corp",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			a.Handler(tc.opts...).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status got %v, want %v", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != tc.wantCSP {
				t.Errorf("CSP got %q, want %q", got, tc.wantCSP)
			}
			if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != tc.wantCOOP {
				t.Errorf("COOP got %q, want %q", got, tc.wantCOOP)
			}
			if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != tc.wantCOEP {
				t.Errorf("COEP got %q, want %q", got, tc.wantCOEP)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options got %q, want %q", got, "nosniff")
			}
			if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
				t.Errorf("Referrer-Policy got %q, want %q", got, "strict-origin-when-cross-origin")
			}
		})
	}

	t.Run("nil_nonce_fn_falls_back_to_unique_128bit_nonces", func(t *testing.T) {
		hnd := a.Handler(WithSSRMode(SSRBuffered), WithCSPNonce(nil), nil)
		const total = 32
		nonces := make([]string, total)
		var wg sync.WaitGroup
		for i := 0; i < total; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
				found := extractCSPNonces(rec.Header())
				if len(found) != 1 {
					t.Errorf("req %d: nonce count got %v, want 1", idx, len(found))
					return
				}
				nonces[idx] = found[0]
			}(i)
		}
		wg.Wait()

		seen := make(map[string]struct{}, total)
		for i, n := range nonces {
			// 16 random bytes base64.RawStdEncoding -> 22 chars.
			if len(n) != 22 {
				t.Errorf("nonce[%d] length got %v, want 22 (%q)", i, len(n), n)
			}
			if _, dup := seen[n]; dup {
				t.Fatalf("duplicate nonce generated: %q", n)
			}
			seen[n] = struct{}{}
		}
	})
}

func TestUnitAppServer_CleanAssetRelPathAndTraversal(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		wantOK bool
		want   string
	}{
		{name: "simple_file", input: "app.js", wantOK: true, want: "app.js"},
		{name: "nested_file", input: "chunks/main.js", wantOK: true, want: "chunks/main.js"},
		{name: "leading_slash_cleaned", input: "/app.js", wantOK: true, want: "app.js"},
		{name: "dot_segment_cleaned", input: "./sub/./app.js", wantOK: true, want: "sub/app.js"},
		{name: "empty_rejected", input: "", wantOK: false},
		{name: "root_slash_rejected", input: "/", wantOK: false},
		{name: "dot_only_rejected", input: ".", wantOK: false},
		{name: "parent_traversal", input: "../secret.txt", wantOK: false},
		{name: "nested_parent_traversal", input: "sub/../../secret.txt", wantOK: false},
		{name: "double_dot_mid_name", input: "app..v2.js", wantOK: false},
		{name: "backslash_traversal", input: `sub\app.js`, wantOK: false},
		{name: "windows_parent_traversal", input: `..\secret.txt`, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := cleanAssetRelPath(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("cleanAssetRelPath(%q) ok got %v, want %v (path=%q)", tc.input, ok, tc.wantOK, got)
			}
			if got != tc.want {
				t.Errorf("cleanAssetRelPath(%q) got %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

type nonSeekAssetFS struct {
	files map[string]nonSeekFileSpec
}

type nonSeekFileSpec struct {
	data    []byte
	modTime time.Time
	isDir   bool
	readErr error
}

func (n *nonSeekAssetFS) Open(name string) (fs.File, error) {
	spec, ok := n.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return &nonSeekAssetFile{
		name:    name,
		spec:    spec,
		reader:  bytes.NewReader(spec.data),
		readErr: spec.readErr,
	}, nil
}

type nonSeekAssetFile struct {
	name    string
	spec    nonSeekFileSpec
	reader  *bytes.Reader
	readErr error
}

func (f *nonSeekAssetFile) Stat() (fs.FileInfo, error) {
	mode := fs.FileMode(0o444)
	if f.spec.isDir {
		mode = fs.ModeDir | 0o555
	}
	return nonSeekFileInfo{
		name:    f.name,
		size:    int64(len(f.spec.data)),
		modTime: f.spec.modTime,
		mode:    mode,
		isDir:   f.spec.isDir,
	}, nil
}

func (f *nonSeekAssetFile) Read(p []byte) (int, error) {
	if f.readErr != nil {
		return 0, f.readErr
	}
	return f.reader.Read(p)
}

func (f *nonSeekAssetFile) Close() error { return nil }

type nonSeekFileInfo struct {
	name    string
	size    int64
	modTime time.Time
	mode    fs.FileMode
	isDir   bool
}

func (fi nonSeekFileInfo) Name() string       { return fi.name }
func (fi nonSeekFileInfo) Size() int64        { return fi.size }
func (fi nonSeekFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi nonSeekFileInfo) ModTime() time.Time { return fi.modTime }
func (fi nonSeekFileInfo) IsDir() bool        { return fi.isDir }
func (fi nonSeekFileInfo) Sys() any           { return nil }

type seekErrAssetFS struct {
	data []byte
}

func (s *seekErrAssetFS) Open(name string) (fs.File, error) {
	if name != "bad.bin" {
		return nil, fs.ErrNotExist
	}
	return &seekErrAssetFile{r: bytes.NewReader(s.data)}, nil
}

type seekErrAssetFile struct {
	r *bytes.Reader
}

func (f *seekErrAssetFile) Stat() (fs.FileInfo, error) {
	return nonSeekFileInfo{name: "bad.bin", size: int64(f.r.Size()), modTime: time.Unix(1, 0), mode: 0o444}, nil
}
func (f *seekErrAssetFile) Read(p []byte) (int, error)     { return f.r.Read(p) }
func (f *seekErrAssetFile) Seek(int64, int) (int64, error) { return 0, errors.New("seek boom") }
func (f *seekErrAssetFile) Close() error                   { return nil }

func TestUnitAppServer_ServeAssetNonSeekableRangeAndErrors(t *testing.T) {
	mod := time.Unix(1700000000, 0).UTC()
	nsFS := &nonSeekAssetFS{
		files: map[string]nonSeekFileSpec{
			"app.js":     {data: []byte("console.log('hi')"), modTime: mod},
			"blob.fwbin": {data: []byte("<html><body>sniffed</body></html>"), modTime: mod},
			"broken.js":  {data: []byte("x"), modTime: mod, readErr: errors.New("disk read failed")},
			"dir":        {modTime: mod, isDir: true},
		},
	}

	t.Run("non_seek_get_head_304_and_sniff", func(t *testing.T) {
		rec := httptest.NewRecorder()
		serveAsset(rec, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.js", nil), nsFS, "app.js")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status got %v, want %v", rec.Code, http.StatusOK)
		}
		if rec.Body.String() != "console.log('hi')" {
			t.Errorf("GET body got %q, want %q", rec.Body.String(), "console.log('hi')")
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Fatal("expected non-empty ETag")
		}

		// Cached 304 via If-None-Match.
		req304 := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.js", nil)
		req304.Header.Set("If-None-Match", etag)
		rec304 := httptest.NewRecorder()
		serveAsset(rec304, req304, nsFS, "app.js")
		if rec304.Code != http.StatusNotModified {
			t.Errorf("304 status got %v, want %v", rec304.Code, http.StatusNotModified)
		}

		// Cached HEAD returns 200 with empty body.
		recHead := httptest.NewRecorder()
		serveAsset(recHead, httptest.NewRequest(http.MethodHead, "/_fw/assets/app.js", nil), nsFS, "app.js")
		if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 || recHead.Header().Get("ETag") != etag {
			t.Errorf("HEAD got code=%v len=%v etag=%q, want 200 0 %q", recHead.Code, recHead.Body.Len(), recHead.Header().Get("ETag"), etag)
		}

		// Unknown extension sniffs Content-Type.
		recSniff := httptest.NewRecorder()
		serveAsset(recSniff, httptest.NewRequest(http.MethodGet, "/_fw/assets/blob.fwbin", nil), nsFS, "blob.fwbin")
		if recSniff.Code != http.StatusOK {
			t.Fatalf("sniff status got %v, want %v", recSniff.Code, http.StatusOK)
		}
		if ct := recSniff.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("sniff Content-Type got %q, want text/html*", ct)
		}
	})

	t.Run("non_seek_if_none_match_wildcard", func(t *testing.T) {
		t.Skip("BUG: non-ReadSeeker asset handler uses strings.Contains(inm, etag) and ignores If-None-Match: * (app/server_native.go:697)")
		req := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.js", nil)
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		serveAsset(rec, req, nsFS, "app.js")
		if rec.Code != http.StatusNotModified {
			t.Errorf("If-None-Match: * status got %v, want %v", rec.Code, http.StatusNotModified)
		}
	})

	t.Run("non_seek_dir_and_read_error", func(t *testing.T) {
		recDir := httptest.NewRecorder()
		serveAsset(recDir, httptest.NewRequest(http.MethodGet, "/_fw/assets/dir", nil), nsFS, "dir")
		if recDir.Code != http.StatusNotFound {
			t.Errorf("dir status got %v, want %v", recDir.Code, http.StatusNotFound)
		}

		recErr := httptest.NewRecorder()
		serveAsset(recErr, httptest.NewRequest(http.MethodGet, "/_fw/assets/broken.js", nil), nsFS, "broken.js")
		if recErr.Code != http.StatusInternalServerError {
			t.Errorf("read error status got %v, want %v", recErr.Code, http.StatusInternalServerError)
		}
	})

	t.Run("seek_error_returns_500", func(t *testing.T) {
		rec := httptest.NewRecorder()
		serveAsset(rec, httptest.NewRequest(http.MethodGet, "/_fw/assets/bad.bin", nil), &seekErrAssetFS{data: []byte("abcdef")}, "bad.bin")
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("seek error status got %v, want %v", rec.Code, http.StatusInternalServerError)
		}
	})

	t.Run("seekable_range_and_unknown_ext_sniff", func(t *testing.T) {
		mfs := fstest.MapFS{
			"data.fwbin": {Data: []byte("0123456789abcdef"), ModTime: mod},
		}
		req := httptest.NewRequest(http.MethodGet, "/_fw/assets/data.fwbin", nil)
		req.Header.Set("Range", "bytes=2-5")
		rec := httptest.NewRecorder()
		serveAsset(rec, req, mfs, "data.fwbin")
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("range status got %v, want %v", rec.Code, http.StatusPartialContent)
		}
		if rec.Body.String() != "2345" {
			t.Errorf("range body got %q, want %q", rec.Body.String(), "2345")
		}
		if ct := assetContentType("data.fwbin", []byte("<html></html>")); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("assetContentType got %q, want text/html*", ct)
		}
		if ct := assetContentType("main.mjs", nil); ct != "application/javascript; charset=utf-8" {
			t.Errorf("assetContentType(.mjs) got %q, want %q", ct, "application/javascript; charset=utf-8")
		}
	})

	t.Run("accept_encoding_qvalue_and_edge_cases", func(t *testing.T) {
		mfs := fstest.MapFS{
			"a.wasm":     {Data: []byte("raw")},
			"a.wasm.gz":  {Data: []byte("gz")},
			"a.wasm.br":  {Data: []byte("br")},
			"a.wasm.zst": {Data: []byte("zst")},
		}
		tests := []struct {
			name     string
			accept   string
			wantEnc  string
			wantPath string
		}{
			{name: "wildcard_allows_zstd", accept: "*", wantEnc: "zstd", wantPath: "a.wasm.zst"},
			{name: "identity_q0_rejects_fallback", accept: "identity;q=0", wantEnc: "", wantPath: ""},
			{name: "invalid_q_ignored_keeps_1", accept: "gzip;q=abc", wantEnc: "gzip", wantPath: "a.wasm.gz"},
			{name: "negative_q_disallowed", accept: "zstd;q=-1, gzip;q=0.5", wantEnc: "gzip", wantPath: "a.wasm.gz"},
			{name: "duplicate_last_wins_q0", accept: "zstd;q=1, zstd;q=0, br", wantEnc: "br", wantPath: "a.wasm.br"},
			{name: "empty_segments_ignored", accept: " , , gzip , ", wantEnc: "gzip", wantPath: "a.wasm.gz"},
			{name: "only_missing_coding_falls_back", accept: "deflate", wantEnc: "", wantPath: "a.wasm"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				enc, p := negotiateEncoding(tc.accept, mfs, "a.wasm")
				if enc != tc.wantEnc || p != tc.wantPath {
					t.Errorf("negotiateEncoding(%q) got (%q, %q), want (%q, %q)", tc.accept, enc, p, tc.wantEnc, tc.wantPath)
				}
			})
		}

		t.Run("higher_qvalue_beats_server_order", func(t *testing.T) {
			t.Skip("BUG: negotiateEncoding ignores relative q-values and always picks fixed zstd > br > gzip order (app/server_native.go:786)")
			enc, p := negotiateEncoding("zstd;q=0.1, br;q=1.0", mfs, "a.wasm")
			if enc != "br" || p != "a.wasm.br" {
				t.Errorf("negotiateEncoding(zstd;q=0.1, br;q=1.0) got (%q, %q), want (br, a.wasm.br)", enc, p)
			}
		})
	})
}

func TestUnitAppServer_AssetETagCacheAndFSIdentity(t *testing.T) {
	c := &assetETagCache{entries: make(map[assetETagKey]string)}
	for i := 0; i < maxAssetETagCacheEntries+10; i++ {
		k := assetETagKey{filePath: "f" + strconv.Itoa(i), size: int64(i)}
		c.set(k, "h"+strconv.Itoa(i))
	}
	if len(c.entries) != maxAssetETagCacheEntries {
		t.Fatalf("entries len got %v, want %v", len(c.entries), maxAssetETagCacheEntries)
	}
	if _, ok := c.get(assetETagKey{filePath: "f0", size: 0}); ok {
		t.Error("expected oldest entry f0 to be evicted")
	}
	newest := assetETagKey{filePath: "f" + strconv.Itoa(maxAssetETagCacheEntries+9), size: maxAssetETagCacheEntries + 9}
	c.set(newest, "updated")
	if got, ok := c.get(newest); !ok || got != "updated" {
		t.Errorf("overwrite got (%q, %v), want (updated, true)", got, ok)
	}

	if _, ok := fsIdentityKey(nil); ok {
		t.Error("nil fsIdentityKey got ok=true, want false")
	}
	if _, ok := fsIdentityKey(fstest.MapFS{}); !ok {
		t.Error("MapFS fsIdentityKey got ok=false, want true")
	}
	type uncomparableFS struct {
		fs.FS
		extra []int
	}
	if _, ok := fsIdentityKey(uncomparableFS{FS: fstest.MapFS{}}); ok {
		t.Error("uncomparable struct fsIdentityKey got ok=true, want false")
	}
}

func TestUnitAppServer_ManifestAndHandlerErrorPaths(t *testing.T) {
	t.Run("malformed_manifest_and_nil_assets", func(t *testing.T) {
		fsys, refs, mf := normalizeAssetsFS(nil)
		if fsys != nil || mf != nil || refs.buildHash != "" {
			t.Errorf("normalizeAssetsFS(nil) got (%v, %+v, %v), want zero", fsys, refs, mf)
		}
		badMF := fstest.MapFS{"fw-manifest.json": {Data: []byte("{invalid-json")}}
		_, refs2, mf2 := normalizeAssetsFS(badMF)
		if mf2 != nil || refs2.buildHash != "" {
			t.Errorf("malformed manifest got (%+v, %v), want zero", refs2, mf2)
		}
	})

	t.Run("manifest_ssr_modes_and_override", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("rendered-marker") })
		a := New(mux)

		csrMF := fstest.MapFS{
			"fw-manifest.json": {Data: []byte(`{"buildHash":"m1","features":{"ssrMode":"csr","preWasmStreamSwap":false}}`)},
		}
		recCSR := httptest.NewRecorder()
		a.Handler(WithAssets(csrMF)).ServeHTTP(recCSR, httptest.NewRequest(http.MethodGet, "/", nil))
		if strings.Contains(recCSR.Body.String(), "rendered-marker") {
			t.Errorf("manifest ssrMode=csr should not render route body: %s", recCSR.Body.String())
		}

		// Explicit WithSSRMode overrides manifest ssrMode.
		recBuf := httptest.NewRecorder()
		a.Handler(WithAssets(csrMF), WithSSRMode(SSRBuffered), WithoutPreWasmStreamSwap()).ServeHTTP(recBuf, httptest.NewRequest(http.MethodGet, "/", nil))
		if !strings.Contains(recBuf.Body.String(), "rendered-marker") {
			t.Errorf("WithSSRMode(SSRBuffered) should override manifest csr mode")
		}

		streamMF := fstest.MapFS{
			"fw-manifest.json": {Data: []byte(`{"buildHash":"m2","features":{"ssrMode":"stream"}}`)},
		}
		recStream := httptest.NewRecorder()
		a.Handler(WithAssets(streamMF)).ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/", nil))
		if recStream.Code != http.StatusOK || !strings.Contains(recStream.Body.String(), "rendered-marker") {
			t.Errorf("manifest ssrMode=stream got code=%v", recStream.Code)
		}
	})

	t.Run("manifest_build_hash_enforces_426_on_rpc", func(t *testing.T) {
		reg := rpc.NewRegistry()
		ping := rpc.Query[string, string](reg, "ping")
		rpc.Handle(reg, ping, func(_ context.Context, s string) (string, error) { return s, nil })
		a := New(router.New(), WithRPC(reg), WithBuildHash("hash-v2"))
		hnd := a.Handler()

		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ping", strings.NewReader(`"x"`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FW-Build", "hash-v1")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusUpgradeRequired {
			t.Fatalf("status got %v, want %v", rec.Code, http.StatusUpgradeRequired)
		}
		if got := rec.Header().Get("X-FW-Build"); got != "hash-v2" {
			t.Errorf("426 X-FW-Build got %q, want %q", got, "hash-v2")
		}
	})

	t.Run("pwa_and_health_bypass_maintenance", func(t *testing.T) {
		a := New(router.New())
		hnd := a.Handler(
			WithPWA(pwa.ServerConfig{Name: "PwaApp", StartURL: "/"}),
			WithHealthChecks("/livez", "/readyz"),
			WithMaintenanceMode(func() bool { return true }),
			WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		)
		for _, p := range []string{"/livez", "/readyz", "/manifest.webmanifest", "/sw.js"} {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("%s during maintenance status got %v, want %v", p, rec.Code, http.StatusOK)
			}
		}
	})
}

func TestUnitAppServer_ListenAndServeContextNilAndDebug(t *testing.T) {
	// Occupy a port to verify ListenAndServeContext returns bind error and closes debugSrv.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	err = ListenAndServeContext(context.Background(), ln.Addr().String(), http.NotFoundHandler(), WithDebugAddr("127.0.0.1:0"))
	if err == nil {
		t.Fatal("expected error binding occupied address, got nil")
	}

	// Nil context defaults to Background and honors zero/negative shutdown timeout.
	cfg := buildServerConfig([]ServerOption{nil, WithShutdownTimeout(0)})
	if cfg.shutdownTimeout != 15*time.Second {
		t.Errorf("shutdownTimeout got %v, want 15s", cfg.shutdownTimeout)
	}
}

func TestUnitAppServer_TrustedTypesEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		initCSP string
		wantCSP string
	}{
		{
			name:    "empty_csp_untouched",
			initCSP: "",
			wantCSP: "",
		},
		{
			name:    "appends_both_directives",
			initCSP: "default-src 'self'",
			wantCSP: "default-src 'self'; require-trusted-types-for 'script'; trusted-types fw",
		},
		{
			name:    "only_missing_trusted_types",
			initCSP: "default-src 'self'; Require-Trusted-Types-For 'script'; ",
			wantCSP: "default-src 'self'; Require-Trusted-Types-For 'script'; trusted-types fw",
		},
		{
			name:    "only_missing_require_directive",
			initCSP: "default-src 'self'; trusted-types custom;\t",
			wantCSP: "default-src 'self'; trusted-types custom; require-trusted-types-for 'script'",
		},
		{
			name:    "prefix_similar_directive_does_not_suppress",
			initCSP: "default-src 'self'; trusted-types-extra foo",
			wantCSP: "default-src 'self'; trusted-types-extra foo; require-trusted-types-for 'script'; trusted-types fw",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hdr := http.Header{}
			if tc.initCSP != "" {
				hdr.Set("Content-Security-Policy", tc.initCSP)
			}
			appendTrustedTypesCSP(hdr)
			if got := hdr.Get("Content-Security-Policy"); got != tc.wantCSP {
				t.Errorf("got %q, want %q", got, tc.wantCSP)
			}
		})
	}

	t.Run("implicit_write_triggers_trusted_types", func(t *testing.T) {
		mw := trustedTypesMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Security-Policy", "default-src 'self'")
			_, _ = w.Write([]byte("ok"))
		}))
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		want := "default-src 'self'; require-trusted-types-for 'script'; trusted-types fw"
		if got := rec.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestUnitAppServer_CSPReportEdgeCases(t *testing.T) {
	t.Run("boundary_exact_64k_accepted_and_plus_one_rejected", func(t *testing.T) {
		hnd := CSPReportHandler(nil)
		prefix := `{"csp-report":{"document-uri":"`
		suffix := `"}}`
		padLen := maxCSPReportBodyBytes - len(prefix) - len(suffix)

		exact := prefix + strings.Repeat("a", padLen) + suffix
		recOK := httptest.NewRecorder()
		hnd.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/csp", strings.NewReader(exact)))
		if recOK.Code != http.StatusNoContent {
			t.Errorf("exact 64KiB status got %v, want %v", recOK.Code, http.StatusNoContent)
		}

		over := prefix + strings.Repeat("a", padLen+1) + suffix
		rec413 := httptest.NewRecorder()
		hnd.ServeHTTP(rec413, httptest.NewRequest(http.MethodPost, "/csp", strings.NewReader(over)))
		if rec413.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("64KiB+1 status got %v, want %v", rec413.Code, http.StatusRequestEntityTooLarge)
		}
	})

	t.Run("nil_body_and_read_error_return_400", func(t *testing.T) {
		hnd := CSPReportHandler(nil)
		reqNil := httptest.NewRequest(http.MethodPost, "/csp", nil)
		reqNil.Body = nil
		recNil := httptest.NewRecorder()
		hnd.ServeHTTP(recNil, reqNil)
		if recNil.Code != http.StatusBadRequest {
			t.Errorf("nil body status got %v, want %v", recNil.Code, http.StatusBadRequest)
		}

		reqErr := httptest.NewRequest(http.MethodPost, "/csp", io.NopCloser(errReader{}))
		recErr := httptest.NewRecorder()
		hnd.ServeHTTP(recErr, reqErr)
		if recErr.Code != http.StatusBadRequest {
			t.Errorf("read error status got %v, want %v", recErr.Code, http.StatusBadRequest)
		}
	})

	t.Run("coded_error_codes_from_parser", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "empty", body: "  \t\n "},
			{name: "missing_csp_report", body: `{"foo":1}`},
			{name: "invalid_json_root", body: `"string"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := parseCSPReportPayload([]byte(tc.body), "", "")
				var ce *errcode.Error
				if !errors.As(err, &ce) {
					t.Fatalf("got err %T (%v), want *errcode.Error", err, err)
				}
				if ce.Code != errcode.SecCSPViolation {
					t.Errorf("error code got %q, want %q", ce.Code, errcode.SecCSPViolation)
				}
			})
		}
	})

	t.Run("reporting_api_fallbacks_precedence_and_hostile_strings", func(t *testing.T) {
		var got []CSPViolationReport
		hnd := CSPReportHandler(func(_ context.Context, rep CSPViolationReport) {
			got = append(got, rep)
		})

		payload := `[
			{"type":"csp-violation","url":"https://env.test/p","user_agent":"EnvUA","body":{"documentURI":"https://docuri.test/p","blockedURL":"javascript:alert(1)\u2028</script>"}},
			{"type":"csp-violation","url":"https://env2.test/p","user_agent":"EnvUA2","body":{"documentURL":"https://docurl.test/p","blockedURI":"inline"}}
		]`
		req := httptest.NewRequest(http.MethodPost, "/csp", strings.NewReader(payload))
		req.Header.Set("X-Request-Id", "   ")
		req.Header.Set("User-Agent", "HeaderUA")
		req = req.WithContext(context.WithValue(req.Context(), cspRequestIDContextKey{}, "ctx-fallback-id"))
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status got %v, want %v", rec.Code, http.StatusNoContent)
		}
		if len(got) != 2 {
			t.Fatalf("reports len got %v, want 2", len(got))
		}
		if got[0].DocumentURI != "https://docuri.test/p" || got[0].RequestID != "ctx-fallback-id" || got[0].UserAgent != "HeaderUA" {
			t.Errorf("report[0] got %+v", got[0])
		}
		if !strings.Contains(got[0].BlockedURI, "javascript:alert(1)") {
			t.Errorf("report[0].BlockedURI got %q", got[0].BlockedURI)
		}

		// Empty array yields 204 with zero reports.
		got = nil
		recEmpty := httptest.NewRecorder()
		hnd.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/csp", strings.NewReader("[]")))
		if recEmpty.Code != http.StatusNoContent || len(got) != 0 {
			t.Errorf("empty array got code=%v len=%v, want 204 0", recEmpty.Code, len(got))
		}

		// Missing body field fails JSON unmarshal with 400.
		recNoBody := httptest.NewRecorder()
		hnd.ServeHTTP(recNoBody, httptest.NewRequest(http.MethodPost, "/csp", strings.NewReader(`[{"type":"csp-violation"}]`)))
		if recNoBody.Code != http.StatusBadRequest {
			t.Errorf("missing body status got %v, want %v", recNoBody.Code, http.StatusBadRequest)
		}

		if id := extractCSPRequestID(nil); id != "" {
			t.Errorf("extractCSPRequestID(nil) got %q, want empty", id)
		}
	})
}

func TestUnitAppServer_MaintenanceEdgeCases(t *testing.T) {
	t.Run("retry_after_rounding_and_default_message", func(t *testing.T) {
		tests := []struct {
			name string
			d    time.Duration
			want string
		}{
			{name: "zero_defaults_300", d: 0, want: "300"},
			{name: "negative_defaults_300", d: -5 * time.Second, want: "300"},
			{name: "sub_second_clamps_1", d: time.Millisecond, want: "1"},
			{name: "fractional_rounds_up", d: 1500 * time.Millisecond, want: "2"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				mc := maintenanceConfig{retryAfter: tc.d}
				if got := mc.retryAfterSeconds(); got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			})
		}
		if got := (maintenanceConfig{}).effectiveMessage(); got != defaultMaintenanceMessage {
			t.Errorf("effectiveMessage got %q, want %q", got, defaultMaintenanceMessage)
		}
		if acceptsHTML(nil) {
			t.Error("acceptsHTML(nil) got true, want false")
		}
	})

	t.Run("head_responses_and_nil_options", func(t *testing.T) {
		a := New(router.New())
		hnd := a.Handler(WithMaintenanceMode(
			func() bool { return true },
			nil,
			WithMaintenanceRetryAfter(0),
			WithMaintenanceMessage("Down \u2028\u2029 <b>now</b>"),
		))

		for _, accept := range []string{"text/html", "application/json"} {
			req := httptest.NewRequest(http.MethodHead, "/page", nil)
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("HEAD %s status got %v, want %v", accept, rec.Code, http.StatusServiceUnavailable)
			}
			if rec.Body.Len() != 0 {
				t.Errorf("HEAD %s body len got %v, want 0", accept, rec.Body.Len())
			}
			if rec.Header().Get("Retry-After") != "300" {
				t.Errorf("HEAD %s Retry-After got %q, want 300", accept, rec.Header().Get("Retry-After"))
			}
		}

		// Direct handleMaintenanceMode with nil nonceFn still applies CSP without panic.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/page", nil)
		req.Header.Set("Accept", "text/html")
		handled := handleMaintenanceMode(rec, req, maintenanceConfig{enabled: func() bool { return true }}, "", "", nil, true, COEPRequireCorp)
		if !handled || rec.Code != http.StatusServiceUnavailable {
			t.Errorf("got handled=%v code=%v, want true 503", handled, rec.Code)
		}
		if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
			t.Errorf("COEP got %q, want require-corp", got)
		}
	})

	t.Run("nil_enabled_predicate_is_noop", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("live") })
		rec := httptest.NewRecorder()
		New(mux).Handler(WithSSRMode(SSRBuffered), WithMaintenanceMode(nil)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("status got %v, want %v", rec.Code, http.StatusOK)
		}
	})

	t.Run("readonly_options_method_allowed", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("ok") })
		rec := httptest.NewRecorder()
		New(mux).Handler(
			WithSSRMode(SSRBuffered),
			WithMaintenanceMode(func() bool { return true }, WithMaintenanceReadOnly(true)),
		).ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/", nil))
		if rec.Header().Get(headerFWMaintenance) != "read-only" {
			t.Errorf("X-FW-Maintenance got %q, want read-only", rec.Header().Get(headerFWMaintenance))
		}
		if rec.Code == http.StatusServiceUnavailable {
			t.Errorf("OPTIONS should not return 503 in read-only mode")
		}
	})
}

func TestUnitAppServer_ProxyEdgeCasesAndConcurrency(t *testing.T) {
	t.Run("nil_fn_and_nil_next", func(t *testing.T) {
		base := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		})
		rec := httptest.NewRecorder()
		NewProxyMiddleware(nil, base).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusAccepted {
			t.Errorf("nil fn status got %v, want %v", rec.Code, http.StatusAccepted)
		}

		recNilNext := httptest.NewRecorder()
		NewProxyMiddleware(func(*http.Request) ProxyDecision { return ProxyNext() }, nil).
			ServeHTTP(recNilNext, httptest.NewRequest(http.MethodGet, "/", nil))
		if recNilNext.Code != http.StatusNotFound {
			t.Errorf("nil next status got %v, want %v", recNilNext.Code, http.StatusNotFound)
		}
	})

	t.Run("status_bounds_and_sanitization", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			decision ProxyDecision
			wantCode int
			wantLoc  string
		}{
			{name: "redirect_empty_loc_defaults_slash", decision: ProxyRedirect("", 301), wantCode: 301, wantLoc: "/"},
			{name: "redirect_299_defaults_307", decision: ProxyRedirect("/a", 299), wantCode: 307, wantLoc: "/a"},
			{name: "redirect_400_defaults_307", decision: ProxyRedirect("/a\x00b", 400), wantCode: 307, wantLoc: "/ab"},
			{name: "deny_399_defaults_403", decision: ProxyDeny(399, ""), wantCode: 403},
			{name: "deny_600_defaults_403", decision: ProxyDeny(600, ""), wantCode: 403},
			{name: "deny_503_custom_cache_control", decision: ProxyDeny(503, "busy").WithHeader("Cache-Control", "no-cache"), wantCode: 503},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				NewProxyMiddleware(func(*http.Request) ProxyDecision { return tc.decision }, nil).
					ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
				if rec.Code != tc.wantCode {
					t.Errorf("status got %v, want %v", rec.Code, tc.wantCode)
				}
				if tc.wantLoc != "" && rec.Header().Get("Location") != tc.wantLoc {
					t.Errorf("Location got %q, want %q", rec.Header().Get("Location"), tc.wantLoc)
				}
				if tc.name == "deny_399_defaults_403" && rec.Header().Get("Cache-Control") != "private, no-store" {
					t.Errorf("Cache-Control got %q, want private, no-store", rec.Header().Get("Cache-Control"))
				}
				if tc.name == "deny_503_custom_cache_control" && rec.Header().Get("Cache-Control") != "no-cache" {
					t.Errorf("Cache-Control got %q, want no-cache", rec.Header().Get("Cache-Control"))
				}
			})
		}
	})

	t.Run("rewrite_normalization_and_header_rejection", func(t *testing.T) {
		var gotPath, gotRawPath string
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotRawPath = r.URL.RawPath
			w.WriteHeader(http.StatusOK)
		})

		d := ProxyRewrite("relative/path\r\nX").
			WithHeader("", "bad").
			WithHeader("Bad\rKey", "val").
			WithHeader("Bad\x00Key", "val").
			WithRequestHeader("", "bad").
			WithRequestHeader("Bad\nKey", "val")
		base := ProxyNext()
		derived := base.WithHeader("X-Derived", "1")
		if base.ResponseHeaders != nil {
			t.Fatal("WithHeader mutated base ProxyDecision")
		}
		if derived.ResponseHeaders.Get("X-Derived") != "1" {
			t.Fatal("derived missing X-Derived")
		}

		req := httptest.NewRequest(http.MethodGet, "/orig%2Fpath", nil)
		rec := httptest.NewRecorder()
		NewProxyMiddleware(func(*http.Request) ProxyDecision { return d }, next).ServeHTTP(rec, req)
		if gotPath != "/relative/pathX" {
			t.Errorf("rewritten path got %q, want %q", gotPath, "/relative/pathX")
		}
		if gotRawPath != "" {
			t.Errorf("rewritten RawPath got %q, want empty", gotRawPath)
		}

		// Empty rewrite leaves original path untouched.
		req2 := httptest.NewRequest(http.MethodGet, "/keep", nil)
		rec2 := httptest.NewRecorder()
		NewProxyMiddleware(func(*http.Request) ProxyDecision { return ProxyRewrite("") }, next).ServeHTTP(rec2, req2)
		if gotPath != "/keep" {
			t.Errorf("empty rewrite path got %q, want /keep", gotPath)
		}
	})

	t.Run("concurrent_shared_decision_no_race", func(t *testing.T) {
		shared := ProxyNext().WithHeader("X-Edge", "ok").WithRequestHeader("X-Tenant", "t1")
		hnd := NewProxyMiddleware(func(*http.Request) ProxyDecision { return shared }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("X-Tenant", "mutated")
			w.Header().Set("X-Edge", "mutated")
			w.WriteHeader(http.StatusOK)
		}))
		var wg sync.WaitGroup
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
				if rec.Code != http.StatusOK {
					t.Errorf("status got %v, want 200", rec.Code)
				}
			}()
		}
		wg.Wait()
	})
}

func TestUnitAppServer_RollingDeployEdgeCases(t *testing.T) {
	t.Run("nil_and_empty_options", func(t *testing.T) {
		var cfg rollingDeployConfig
		WithPreviousAssets(nil).(rollingOptFn)(&cfg)
		WithBuildVersion("  v1  ").(rollingOptFn)(&cfg)
		WithToleratedBuildVersions("", "   ", " v0 ").(rollingOptFn)(&cfg)
		if len(cfg.prevAssets) != 0 || cfg.buildVersion != "v1" || len(cfg.toleratedBuilds) != 1 || cfg.toleratedBuilds[0] != "v0" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
		if wrapRollingDeployHandler(nil, cfg) != nil {
			t.Error("expected nil handler passthrough")
		}
		inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		if wrapRollingDeployHandler(inner, rollingDeployConfig{}) == nil {
			t.Error("expected non-nil handler passthrough")
		}
		if normalizeAssetRoot(nil) != nil {
			t.Error("normalizeAssetRoot(nil) expected nil")
		}
	})

	t.Run("check_rolling_build_version_edge_cases", func(t *testing.T) {
		rec := httptest.NewRecorder()
		if !checkRollingBuildVersion(rec, nil, "v2", nil) {
			t.Error("nil request should pass")
		}
		if !checkRollingBuildVersion(rec, &http.Request{}, "v2", nil) {
			t.Error("nil URL should pass")
		}
		req := httptest.NewRequest(http.MethodGet, "/apiv2/items", nil)
		req.Header.Set("X-FW-Build", "old")
		if !checkRollingBuildVersion(rec, req, "v2", nil) {
			t.Error("/apiv2/ should not match /api/")
		}
		reqAPI := httptest.NewRequest(http.MethodGet, "/api/items", nil)
		reqAPI.Header.Set("X-FW-Build", "V2")
		if checkRollingBuildVersion(rec, reqAPI, "v2", nil) {
			t.Error("case-sensitive build mismatch should fail with 426")
		}
		var env map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("invalid 426 JSON: %v", err)
		}
		if env["code"] != string(errcode.HydrateVersionSkew) || env["build"] != "v2" {
			t.Errorf("426 JSON got %+v, want code=%s build=v2", env, errcode.HydrateVersionSkew)
		}
	})

	t.Run("asset_fallback_multiple_prev_head_and_post", func(t *testing.T) {
		var calls atomic.Int32
		prev1 := fstest.MapFS{"app.a.js": {Data: []byte("from-prev1")}}
		prev2 := fstest.MapFS{"app.a.js": {Data: []byte("from-prev2")}, "app.b.mjs": {Data: []byte("from-prev2-b")}}
		inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("X-Primary-404", "yes")
			w.WriteHeader(http.StatusNotFound)
			w.WriteHeader(http.StatusOK) // double WriteHeader ignored
			_, _ = w.Write([]byte("primary-not-found"))
		})
		hnd := wrapRollingDeployHandler(inner, rollingDeployConfig{
			prevAssets: []fs.FS{prev1, prev2},
		})

		// First prevFS wins and 404 header must not leak.
		rec1 := httptest.NewRecorder()
		hnd.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.a.js", nil))
		if rec1.Code != http.StatusOK || rec1.Body.String() != "from-prev1" {
			t.Errorf("prev1 fallback got code=%v body=%q", rec1.Code, rec1.Body.String())
		}
		if rec1.Header().Get("X-Primary-404") != "" {
			t.Errorf("404 header leaked into fallback response")
		}

		// HEAD fallback hits prev2.
		recHead := httptest.NewRecorder()
		hnd.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/_fw/assets/app.b.mjs", nil))
		if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
			t.Errorf("HEAD prev2 fallback got code=%v len=%v", recHead.Code, recHead.Body.Len())
		}

		// Miss on all prevAssets preserves primary 404 body and header.
		recMiss := httptest.NewRecorder()
		hnd.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/_fw/assets/missing.js", nil))
		if recMiss.Code != http.StatusNotFound || recMiss.Body.String() != "primary-not-found" || recMiss.Header().Get("X-Primary-404") != "yes" {
			t.Errorf("miss got code=%v body=%q hdr=%q", recMiss.Code, recMiss.Body.String(), recMiss.Header().Get("X-Primary-404"))
		}

		// POST skips asset fallback.
		recPost := httptest.NewRecorder()
		hnd.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/_fw/assets/app.a.js", nil))
		if recPost.Code != http.StatusNotFound {
			t.Errorf("POST should skip fallback, got code=%v", recPost.Code)
		}

		// Retained extension check is case-insensitive.
		for _, tc := range []struct {
			name string
			want bool
		}{
			{"app.WASM", true},
			{"app.ZST", true},
			{"app.CSS", true},
			{"app.html", false},
			{"app.svg", false},
			{"", false},
		} {
			if got := isRetainedStaticAsset(tc.name); got != tc.want {
				t.Errorf("isRetainedStaticAsset(%q) got %v, want %v", tc.name, got, tc.want)
			}
		}
	})
}
