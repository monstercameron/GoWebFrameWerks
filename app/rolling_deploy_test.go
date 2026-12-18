//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestRollingDeployPreviousAssetsFallback(t *testing.T) {
	replicaBManifest := `{
		"schemaVersion": 1,
		"buildHash": "buildB",
		"assets": {"wasm": "app.buildB.wasm", "wasmExec": "wasm_exec.buildB.js", "loader": "loader.buildB.js"}
	}`
	currentFS := fstest.MapFS{
		"dist/fw-manifest.json":   {Data: []byte(replicaBManifest)},
		"dist/app.buildB.wasm":    {Data: []byte("wasm-build-B")},
		"dist/app.buildB.wasm.br": {Data: []byte("wasm-br-B")},
		"dist/loader.buildB.js":   {Data: []byte("loader-B")},
		"dist/shared.css":         {Data: []byte("body{color:black}")},
	}
	prevFS := fstest.MapFS{
		"dist/fw-manifest.json":   {Data: []byte(`{"buildHash":"buildA"}`)},
		"dist/app.buildA.wasm":    {Data: []byte("wasm-build-A")},
		"dist/app.buildA.wasm.br": {Data: []byte("wasm-br-A")},
		"dist/app.buildA.wasm.gz": {Data: []byte("wasm-gz-A")},
		"dist/loader.buildA.js":   {Data: []byte("loader-A")},
		"dist/theme.buildA.css":   {Data: []byte("body{color:navy}")},
		"dist/shared.css":         {Data: []byte("body{color:stale}")},
		"dist/secret.txt":         {Data: []byte("should-not-fallback")},
	}

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("replica-b") })
	a := New(mux)

	hnd := a.Handler(
		WithAssets(currentFS),
		WithPreviousAssets(prevFS),
		WithBuildVersion("buildB"),
		WithToleratedBuildVersions("buildA"),
	)

	// Replica B serves Replica A's hashed .wasm from WithPreviousAssets (identity).
	recWasm := httptest.NewRecorder()
	hnd.ServeHTTP(recWasm, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.buildA.wasm", nil))
	if recWasm.Code != http.StatusOK {
		t.Fatalf("replica A wasm status = %d, want 200", recWasm.Code)
	}
	if recWasm.Body.String() != "wasm-build-A" {
		t.Fatalf("replica A wasm body = %q, want wasm-build-A", recWasm.Body.String())
	}
	if got := recWasm.Header().Get("Content-Type"); got != "application/wasm" {
		t.Fatalf("Content-Type = %q, want application/wasm", got)
	}
	if got := recWasm.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", got)
	}

	// Replica B serves Replica A's precompressed .wasm.br via Accept-Encoding negotiation.
	reqBr := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.buildA.wasm", nil)
	reqBr.Header.Set("Accept-Encoding", "br, gzip")
	recBr := httptest.NewRecorder()
	hnd.ServeHTTP(recBr, reqBr)
	if recBr.Code != http.StatusOK || recBr.Header().Get("Content-Encoding") != "br" || recBr.Body.String() != "wasm-br-A" {
		t.Fatalf("replica A wasm.br unexpected: code=%d enc=%q body=%q", recBr.Code, recBr.Header().Get("Content-Encoding"), recBr.Body.String())
	}

	// Direct .br/.gz/.js/.css fallbacks work; currentFS wins on shared paths; non-static files stay 404.
	for _, tc := range []struct {
		path       string
		wantStatus int
		wantBody   string
	}{
		{"/_fw/assets/app.buildA.wasm.br", http.StatusOK, "wasm-br-A"},
		{"/_fw/assets/loader.buildA.js", http.StatusOK, "loader-A"},
		{"/_fw/assets/theme.buildA.css", http.StatusOK, "body{color:navy}"},
		{"/_fw/assets/shared.css", http.StatusOK, "body{color:black}"},
		{"/_fw/assets/secret.txt", http.StatusNotFound, ""},
		{"/_fw/assets/../secret.txt", http.StatusNotFound, ""},
	} {
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d", tc.path, rec.Code, tc.wantStatus)
		}
		if tc.wantStatus == http.StatusOK && rec.Body.String() != tc.wantBody {
			t.Errorf("%s: body = %q, want %q", tc.path, rec.Body.String(), tc.wantBody)
		}
	}
}

func TestRollingDeployBuildVersionToleranceAnd426(t *testing.T) {
	reg := rpc.NewRegistry()
	echo := rpc.Query[string, string](reg, "echo")
	rpc.Handle(reg, echo, func(_ context.Context, s string) (string, error) {
		return "ok:" + s, nil
	})

	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("home") })
	mux.Handle("/api/status", func(context.Context, *router.Context) h.Node { return h.T("api-ok") })
	a := New(mux, WithRPC(reg))

	hnd := a.Handler(
		WithBuildVersion("v2"),
		WithToleratedBuildVersions("v1", "v1-hotfix"),
	)

	sendRPC := func(clientBuild string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/echo", bytes.NewBufferString(`"hi"`))
		req.Header.Set("Content-Type", "application/json")
		if clientBuild != "" {
			req.Header.Set("X-FW-Build", clientBuild)
		}
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		return rec
	}

	// Current build, tolerated build, and missing header all succeed with X-FW-Build: v2.
	for _, clientBuild := range []string{"v2", "v1", "v1-hotfix", ""} {
		rec := sendRPC(clientBuild)
		if rec.Code != http.StatusOK {
			t.Fatalf("clientBuild=%q: status = %d, want 200 (body=%s)", clientBuild, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-FW-Build"); got != "v2" {
			t.Fatalf("clientBuild=%q: X-FW-Build = %q, want v2", clientBuild, got)
		}
	}

	// Unknown stale build returns 426 Upgrade Required with loop-breaker headers.
	recStale := sendRPC("v0-ancient")
	if recStale.Code != http.StatusUpgradeRequired {
		t.Fatalf("stale build status = %d, want 426", recStale.Code)
	}
	if got := recStale.Header().Get("X-FW-Build"); got != "v2" {
		t.Errorf("426 X-FW-Build = %q, want v2", got)
	}
	if got := recStale.Header().Get("X-FW-Reload-Max"); got != "1" {
		t.Errorf("426 X-FW-Reload-Max = %q, want 1", got)
	}
	if got := recStale.Header().Get("Retry-After"); got == "" {
		t.Errorf("426 Retry-After header must be non-empty")
	}
	if !strings.Contains(recStale.Body.String(), "FW-HYDRATE-VERSION-SKEW") {
		t.Errorf("426 body missing version skew code: %s", recStale.Body.String())
	}

	// /api/* routes also enforce build-version tolerance.
	reqAPI := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	reqAPI.Header.Set("X-FW-Build", "v0-ancient")
	recAPI := httptest.NewRecorder()
	hnd.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusUpgradeRequired || recAPI.Header().Get("X-FW-Reload-Max") != "1" {
		t.Fatalf("/api/status stale build: code=%d reload-max=%q", recAPI.Code, recAPI.Header().Get("X-FW-Reload-Max"))
	}

	// HTML page navigation never 426s even with a stale header, allowing client reload recovery.
	reqNav := httptest.NewRequest(http.MethodGet, "/", nil)
	reqNav.Header.Set("X-FW-Build", "v0-ancient")
	recNav := httptest.NewRecorder()
	hnd.ServeHTTP(recNav, reqNav)
	if recNav.Code != http.StatusOK || recNav.Header().Get("X-FW-Build") != "v2" {
		t.Fatalf("HTML nav unexpected: code=%d build=%q", recNav.Code, recNav.Header().Get("X-FW-Build"))
	}
}

func TestRollingDeployServerOptionsViaNewServer(t *testing.T) {
	prevFS := fstest.MapFS{
		"dist/app.prev.wasm":    {Data: []byte("prev-wasm")},
		"dist/app.prev.wasm.br": {Data: []byte("prev-wasm-br")},
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_fw/assets/") {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	srv := NewServer(
		"127.0.0.1:0",
		inner,
		WithPreviousAssets(prevFS),
		WithBuildVersion("v5"),
		WithToleratedBuildVersions("v4"),
	)

	// Fallback serves previous .wasm.br via NewServer wrapper.
	reqBr := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.prev.wasm", nil)
	reqBr.Header.Set("Accept-Encoding", "br")
	recBr := httptest.NewRecorder()
	srv.Handler.ServeHTTP(recBr, reqBr)
	if recBr.Code != http.StatusOK || recBr.Header().Get("Content-Encoding") != "br" || recBr.Body.String() != "prev-wasm-br" {
		t.Fatalf("NewServer previous asset fallback failed: code=%d enc=%q body=%q", recBr.Code, recBr.Header().Get("Content-Encoding"), recBr.Body.String())
	}

	// Tolerated build passes on /_fw/rpc/call.
	reqOK := httptest.NewRequest(http.MethodPost, "/_fw/rpc/call", nil)
	reqOK.Header.Set("X-FW-Build", "v4")
	recOK := httptest.NewRecorder()
	srv.Handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK || recOK.Header().Get("X-FW-Build") != "v5" {
		t.Fatalf("tolerated build via NewServer: code=%d build=%q", recOK.Code, recOK.Header().Get("X-FW-Build"))
	}

	// Unknown build gets 426 with X-FW-Build + X-FW-Reload-Max.
	req426 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/call", nil)
	req426.Header.Set("X-FW-Build", "v2")
	rec426 := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec426, req426)
	if rec426.Code != http.StatusUpgradeRequired ||
		rec426.Header().Get("X-FW-Build") != "v5" ||
		rec426.Header().Get("X-FW-Reload-Max") != "1" {
		t.Fatalf("stale build via NewServer: code=%d build=%q reload=%q", rec426.Code, rec426.Header().Get("X-FW-Build"), rec426.Header().Get("X-FW-Reload-Max"))
	}
}

func TestCopyHeadersDoesNotDuplicateXFWBuild(t *testing.T) {
	prevFS := fstest.MapFS{
		"app.old.wasm": &fstest.MapFile{Data: []byte("old-wasm")},
	}
	curFS := fstest.MapFS{
		"app.cur.wasm": &fstest.MapFile{Data: []byte("cur-wasm")},
	}
	a := New(router.New(), WithBuildHash("v5"))
	inner := a.Handler(WithAssets(curFS), WithBuildVersion("v5"))
	srv := NewServer(
		"127.0.0.1:0",
		inner,
		WithPreviousAssets(prevFS),
		WithBuildVersion("v5"),
	)

	// Hit on current asset (assetFallbackWriter copies headers on 200).
	recHit := httptest.NewRecorder()
	srv.Handler.ServeHTTP(recHit, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.cur.wasm", nil))
	if recHit.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recHit.Code)
	}
	if vals := recHit.Header().Values(headerFWBuild); len(vals) != 1 || vals[0] != "v5" {
		t.Fatalf("expected single X-FW-Build header on asset hit, got %v", vals)
	}

	// Miss on both current and previous assets (assetFallbackWriter copies headers on 404 flush).
	recMiss := httptest.NewRecorder()
	srv.Handler.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/_fw/assets/missing.wasm", nil))
	if recMiss.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", recMiss.Code)
	}
	if vals := recMiss.Header().Values(headerFWBuild); len(vals) != 1 || vals[0] != "v5" {
		t.Fatalf("expected single X-FW-Build header on asset 404, got %v", vals)
	}
}
