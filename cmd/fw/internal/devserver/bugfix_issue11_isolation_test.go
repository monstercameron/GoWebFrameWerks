package devserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// bugfixIssue11AssertIsolation checks the COOP/COEP/CORP triple. want is the
// COEP value; "" means no isolation headers may be present.
func bugfixIssue11AssertIsolation(t *testing.T, h http.Header, want string) {
	t.Helper()
	coep := h.Get("Cross-Origin-Embedder-Policy")
	if want == "" {
		if coep != "" || h.Get("Cross-Origin-Opener-Policy") != "" || h.Get("Cross-Origin-Resource-Policy") != "" {
			t.Fatalf("isolation off: got COEP=%q COOP=%q CORP=%q, want none",
				coep, h.Get("Cross-Origin-Opener-Policy"), h.Get("Cross-Origin-Resource-Policy"))
		}
		return
	}
	if coep != want {
		t.Fatalf("COEP = %q, want %q", coep, want)
	}
	if got := h.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Fatalf("COOP = %q, want same-origin", got)
	}
	if got := h.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Fatalf("CORP = %q, want same-origin", got)
	}
}

// TestBugfixIssue11IsolationHeaderModes covers #11 item 6: the shared helper
// sets the triple only for credentialless and require-corp.
func TestBugfixIssue11IsolationHeaderModes(t *testing.T) {
	cases := []struct {
		name string
		mode string
		want string
	}{
		{name: "off", mode: "off", want: ""},
		{name: "empty", mode: "", want: ""},
		{name: "unknown", mode: "bogus", want: ""},
		{name: "credentialless", mode: "credentialless", want: "credentialless"},
		{name: "require-corp", mode: "require-corp", want: "require-corp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			applyDevIsolationHeaders(h, tc.mode)
			bugfixIssue11AssertIsolation(t, h, tc.want)
		})
	}
}

// TestBugfixIssue11DistAssetIsolation covers #11 item 6 for serveDistAsset:
// the worker and loader assets under /_fw/assets/ must carry COEP themselves.
func TestBugfixIssue11DistAssetIsolation(t *testing.T) {
	cases := []struct {
		name string
		mode string
		want string
	}{
		{name: "require-corp", mode: "require-corp", want: "require-corp"},
		{name: "credentialless", mode: "credentialless", want: "credentialless"},
		{name: "off", mode: "off", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projectDir := t.TempDir()
			distDir := filepath.Join(projectDir, "dist")
			if err := os.MkdirAll(distDir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(distDir, "worker.js"), []byte("self.onmessage=()=>{}"), 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			req := httptest.NewRequest(http.MethodGet, "/_fw/assets/worker.js", nil)
			rec := httptest.NewRecorder()
			serveDistAsset(rec, req, projectDir, "dist", "worker.js", tc.mode)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			bugfixIssue11AssertIsolation(t, rec.Header(), tc.want)
		})
	}
}

// TestBugfixIssue11FallbackIsolation covers #11 item 6 for serveLocalDevFallback
// across its three response shapes: a static asset, an HTML file, and the
// generated dev shell served when no dist file matches.
func TestBugfixIssue11FallbackIsolation(t *testing.T) {
	projectDir := t.TempDir()
	distDir := filepath.Join(projectDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.js"), []byte("export {}"), 0o600); err != nil {
		t.Fatalf("write js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "page.html"), []byte("<!doctype html><html><head></head><body></body></html>"), 0o600); err != nil {
		t.Fatalf("write html: %v", err)
	}
	cases := []struct {
		name string
		path string
	}{
		{name: "static asset", path: "/app.js"},
		{name: "html file", path: "/page.html"},
		{name: "dev shell", path: "/no-such-route"},
	}
	for _, tc := range cases {
		for _, mode := range []struct{ name, value, want string }{
			{name: "require-corp", value: "require-corp", want: "require-corp"},
			{name: "off", value: "off", want: ""},
		} {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, tc.path, nil)
				rec := httptest.NewRecorder()
				serveLocalDevFallback(rec, req, projectDir, "", "dist", "tok", "localhost", false, false, mode.value)
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
				}
				bugfixIssue11AssertIsolation(t, rec.Header(), mode.want)
			})
		}
	}
}

// TestBugfixIssue11UpstreamIsolation covers #11 item 6 for the proxy path:
// every response from the upstream dev server, including a worker script,
// gets the isolation headers when the mode is on.
func TestBugfixIssue11UpstreamIsolation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/worker.js" {
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte("self.onmessage=()=>{}"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><head></head><body></body></html>"))
	}))
	t.Cleanup(upstream.Close)

	for _, path := range []string{"/worker.js", "/"} {
		t.Run(path, func(t *testing.T) {
			h := newAppProxyHandler(func() string { return upstream.URL }, nil, t.TempDir(), "", "dist", "tok", "localhost", false, false, "require-corp")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			bugfixIssue11AssertIsolation(t, rec.Header(), "require-corp")
		})
	}
}
