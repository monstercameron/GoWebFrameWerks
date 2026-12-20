//go:build !js || !wasm

package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestWithPublicFilesServesAppAssets(t *testing.T) {
	public := fstest.MapFS{
		"base.css":          {Data: []byte("@font-face{src:url(fonts/inter.woff2)}")},
		"fonts/inter.woff2": {Data: []byte("wOF2-bytes")},
		"logo.svg":          {Data: []byte("<svg></svg>")},
		"unknown.bin":       {Data: []byte("\x00\x01\x02\x03")},
		".env":              {Data: []byte("SECRET=1")},
		"app.js.map":        {Data: []byte("MAPDATA")},
		"index.html":        {Data: []byte("PUBLIC-INDEX")},
	}
	assets := fstest.MapFS{"loader.abc.js": {Data: []byte("loader")}}

	tests := []struct {
		name       string
		method     string
		path       string
		wantCode   int
		wantBody   string
		wantCT     string
		wantCache  string
		notContent string
	}{
		{name: "stylesheet", method: http.MethodGet, path: "/base.css", wantCode: 200, wantBody: "@font-face{src:url(fonts/inter.woff2)}", wantCT: "text/css; charset=utf-8", wantCache: "public, max-age=0, must-revalidate"},
		{name: "nested font", method: http.MethodGet, path: "/fonts/inter.woff2", wantCode: 200, wantBody: "wOF2-bytes", wantCT: "font/woff2", wantCache: "public, max-age=0, must-revalidate"},
		{name: "head has no body", method: http.MethodHead, path: "/logo.svg", wantCode: 200, wantBody: "", wantCT: "image/svg+xml"},
		{name: "sniffed type", method: http.MethodGet, path: "/unknown.bin", wantCode: 200, wantBody: "\x00\x01\x02\x03", wantCT: "application/octet-stream"},
		{name: "hidden file not public", method: http.MethodGet, path: "/.env", wantCode: 404, notContent: "SECRET"},
		{name: "source map not public", method: http.MethodGet, path: "/app.js.map", wantCode: 404, notContent: "MAPDATA"},
		{name: "root index not public", method: http.MethodGet, path: "/index.html", wantCode: 404, notContent: "PUBLIC-INDEX"},
		{name: "traversal not public", method: http.MethodGet, path: "/../base.css", wantCode: 404, notContent: "@font-face"},
		{name: "post not public", method: http.MethodPost, path: "/base.css", wantCode: 404, notContent: "@font-face"},
		{name: "framework assets still resolve", method: http.MethodGet, path: "/_fw/assets/loader.abc.js", wantCode: 200, wantBody: "loader"},
		{name: "reserved namespace not public", method: http.MethodGet, path: "/_fw/base.css", wantCode: 404, notContent: "@font-face"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hd := New(router.New()).Handler(WithAssets(assets), WithPublicFiles(public))
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			hd.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status got %d, want %d", rec.Code, tc.wantCode)
			}
			body, _ := io.ReadAll(rec.Body)
			if tc.wantBody != "" && string(body) != tc.wantBody {
				t.Errorf("body got %q, want %q", body, tc.wantBody)
			}
			if tc.notContent != "" && strings.Contains(string(body), tc.notContent) {
				t.Errorf("body leaked %q", tc.notContent)
			}
			if tc.wantCT != "" && rec.Header().Get("Content-Type") != tc.wantCT {
				t.Errorf("Content-Type got %q, want %q", rec.Header().Get("Content-Type"), tc.wantCT)
			}
			if tc.wantCache != "" && rec.Header().Get("Cache-Control") != tc.wantCache {
				t.Errorf("Cache-Control got %q, want %q", rec.Header().Get("Cache-Control"), tc.wantCache)
			}
		})
	}
}

func TestWithPublicFilesAbsentLeavesHandlerUnchanged(t *testing.T) {
	hd := New(router.New()).Handler(WithAssets(fstest.MapFS{}))
	rec := httptest.NewRecorder()
	hd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/base.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status got %d, want 404", rec.Code)
	}
}
