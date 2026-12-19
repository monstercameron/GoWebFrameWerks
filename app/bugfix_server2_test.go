//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func TestBugfixServer2AssetIsolationHeaders(t *testing.T) {
	assets := fstest.MapFS{
		"loader.abc.js":   {Data: []byte("loader")},
		"worker.abc.js":   {Data: []byte("worker")},
		"app.abc.wasm":    {Data: []byte("\x00asm\x01\x00\x00\x00")},
		"app.abc.wasm.br": {Data: []byte("br")},
		"app.abc.wasm.gz": {Data: []byte("gz")},
		"style.abc.css":   {Data: []byte("a{}")},
	}
	tests := []struct {
		name     string
		opts     []HandlerOption
		wantCOEP string
		wantCORP string
	}{
		{"off", nil, "", ""},
		{"credentialless", []HandlerOption{WithCrossOriginIsolation(COEPCredentialless)}, "credentialless", "same-origin"},
		{"default mode", []HandlerOption{WithCrossOriginIsolation()}, "credentialless", "same-origin"},
		{"require-corp", []HandlerOption{WithCrossOriginIsolation(COEPRequireCorp)}, "require-corp", "same-origin"},
	}
	files := []struct{ path, accept string }{
		{"loader.abc.js", ""},
		{"worker.abc.js", ""},
		{"app.abc.wasm", ""},
		{"app.abc.wasm", "br"},
		{"app.abc.wasm", "gzip"},
		{"style.abc.css", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := New(router.New())
			hd := a.Handler(append([]HandlerOption{WithAssets(assets)}, tc.opts...)...)
			for _, f := range files {
				req := httptest.NewRequest(http.MethodGet, "/_fw/assets/"+f.path, nil)
				if f.accept != "" {
					req.Header.Set("Accept-Encoding", f.accept)
				}
				rec := httptest.NewRecorder()
				hd.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("%s (%s): status got %d, want 200", f.path, f.accept, rec.Code)
				}
				if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != tc.wantCOEP {
					t.Errorf("%s (%s): COEP got %q, want %q", f.path, f.accept, got, tc.wantCOEP)
				}
				if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != tc.wantCORP {
					t.Errorf("%s (%s): CORP got %q, want %q", f.path, f.accept, got, tc.wantCORP)
				}
			}
		})
	}
}

func TestBugfixServer2MergeCacheControl(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want string
	}{
		{"no-cache plus private no-store", []string{"no-cache", "private, no-store"}, "no-cache, private, no-store"},
		{"public dropped", []string{"public, max-age=60", "private"}, "max-age=60, private"},
		{"no-store drops max-age", []string{"max-age=60", "no-store"}, "no-store"},
		{"dedupe", []string{"no-cache", "No-Cache"}, "no-cache"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeCacheControl(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBugfixServer2CacheControlWriterSingleHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &cacheControlWriter{ResponseWriter: rec}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Add("Cache-Control", "private, no-store")
	_, _ = w.Write([]byte("x"))
	vals := rec.Header().Values("Cache-Control")
	if len(vals) != 1 {
		t.Fatalf("got %d Cache-Control headers %v, want 1", len(vals), vals)
	}
	if !strings.Contains(vals[0], "private") || !strings.Contains(vals[0], "no-store") {
		t.Errorf("got %q, want private and no-store", vals[0])
	}
}

func TestBugfixServer2StreamErrorReturns500(t *testing.T) {
	mux := router.New(router.WithHashMode())
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("x") })
	rec := httptest.NewRecorder()
	New(mux).Handler(WithSSRMode(SSRStream)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status got %d, want 500", rec.Code)
	}
	if rec.Body.Len() == 0 {
		t.Error("body is empty, want an error body")
	}
}

func TestBugfixServer2CSRShellBindsFlagsAndBundle(t *testing.T) {
	bundle := i18n.NewBundle("en")
	bundle.AddMessages("en", map[string]string{"shell.title": "EN_SHELL_TITLE"})
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("x") })
	a := New(mux,
		WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en"}, Bundle: bundle}),
		WithFlags(flags.NewStatic(map[string]bool{"bugfix-flag": true}, nil)),
		WithDocument(func(ctx context.Context, s DocumentSlots) h.Node {
			return h.Html(h.Head(h.Title(h.T(i18n.T(ctx, "shell.title")))), h.Body(s.Body, s.BootScripts))
		}),
	)
	rec := httptest.NewRecorder()
	a.Handler(WithSSRMode(SSRCSR)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "EN_SHELL_TITLE") {
		t.Errorf("body lacks localized title: %s", body)
	}
	if !strings.Contains(body, "bugfix-flag") {
		t.Errorf("boot JSON lacks flags: %s", body)
	}
}

func TestBugfixServer2SSRCacheControlMostRestrictive(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		_ = rpc.ResponseHeader(ctx, "Cache-Control", "private, no-store")
		return h.T("x")
	})
	for _, mode := range []SSRMode{SSRBuffered, SSRStream} {
		rec := httptest.NewRecorder()
		New(mux).Handler(WithSSRMode(mode)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		vals := rec.Header().Values("Cache-Control")
		if len(vals) != 1 {
			t.Fatalf("mode %v: got %v, want exactly one Cache-Control", mode, vals)
		}
		if !strings.Contains(vals[0], "private") || !strings.Contains(vals[0], "no-store") {
			t.Errorf("mode %v: got %q, want private and no-store", mode, vals[0])
		}
	}
}
