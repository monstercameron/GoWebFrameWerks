package devserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDevServesPublicAssets covers issue #58 in dev: app.publicDir files are
// served at their relative URL paths with no app server running, and hidden,
// debug and reserved paths are not.
func TestDevServesPublicAssets(t *testing.T) {
	project := t.TempDir()
	writeDevFile(t, filepath.Join(project, "public", "base.css"), "@font-face{src:url(fonts/inter.woff2)}")
	writeDevFile(t, filepath.Join(project, "public", "fonts", "inter.woff2"), "wOF2-bytes")
	writeDevFile(t, filepath.Join(project, "public", ".env"), "SECRET=1")
	writeDevFile(t, filepath.Join(project, "public", "app.js.map"), "MAPDATA")
	writeDevFile(t, filepath.Join(project, "public", "_fw", "x.css"), "RESERVED")

	hd := newAppProxyHandler(nil, nil, project, "public", "dist", "tok", "127.0.0.1:3000", false, false, "")

	tests := []struct {
		name       string
		method     string
		path       string
		wantCode   int // 0 when the fallback dev shell answers instead
		wantBody   string
		wantCT     string
		notContent string
	}{
		{name: "stylesheet", method: http.MethodGet, path: "/base.css", wantCode: 200, wantBody: "@font-face{src:url(fonts/inter.woff2)}", wantCT: "text/css; charset=utf-8"},
		{name: "nested font", method: http.MethodGet, path: "/fonts/inter.woff2", wantCode: 200, wantBody: "wOF2-bytes"},
		{name: "head", method: http.MethodHead, path: "/base.css", wantCode: 200, wantBody: ""},
		{name: "hidden file", method: http.MethodGet, path: "/.env", notContent: "SECRET"},
		{name: "source map", method: http.MethodGet, path: "/app.js.map", notContent: "MAPDATA"},
		{name: "reserved framework path", method: http.MethodGet, path: "/_fw/x.css", notContent: "RESERVED"},
		{name: "traversal", method: http.MethodGet, path: "/../base.css", wantCode: 200, wantBody: "@font-face{src:url(fonts/inter.woff2)}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			hd.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if tc.wantCode != 0 && rec.Code != tc.wantCode {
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
		})
	}
}

func writeDevFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
