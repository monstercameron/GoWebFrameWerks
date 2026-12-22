package devserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// newPreviewTestServer builds a dev server whose project has a dist/ build
// with one page and one asset, and returns it with its preview handler.
func newPreviewTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	return newPreviewTestServerWithUpstream(t, "")
}

// newPreviewTestServerWithUpstream is newPreviewTestServer with the application
// server at upstreamURL ("" for none).
func newPreviewTestServerWithUpstream(t *testing.T, upstreamURL string) (*Server, http.Handler) {
	t.Helper()
	projectDir := t.TempDir()
	// The dev build lives in .fw/dev, apart from the release dist (#174).
	distDir := filepath.Join(projectDir, ".fw", "dev")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	page := "<!doctype html><html><head><title>App</title></head><body>hello preview</body></html>"
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(page), 0o600); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.js"), []byte("console.log(1)"), 0o600); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: projectDir, Config: cfg, PreviewAddr: "0.0.0.0:0", UpstreamAddr: upstreamURL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv, srv.previewHandler(srv.opts.PreviewAddr)
}

// TestBugfixIssue60PreviewBlocksDevEndpoints covers #60: the preview listener
// must not expose MCP, session-bearing dev events, the agent socket, or the
// dev client scripts, whatever the Host header.
func TestBugfixIssue60PreviewBlocksDevEndpoints(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		_, _ = io.WriteString(w, "upstream")
	}))
	defer upstream.Close()
	_, h := newPreviewTestServerWithUpstream(t, upstream.URL)

	cases := []struct {
		name string
		path string
	}{
		{name: "mcp endpoint", path: "/_fw/mcp"},
		{name: "mcp trailing slash", path: "/_fw/mcp/"},
		{name: "dev events", path: "/_fw/dev/events"},
		{name: "dev events trailing slash", path: "/_fw/dev/events/"},
		{name: "dev client", path: "/_fw/dev/client.js"},
		{name: "dev overlay", path: "/_fw/dev/overlay.css"},
		{name: "dev root", path: "/_fw/dev"},
		{name: "dev unknown route", path: "/_fw/dev/anything"},
		{name: "agent websocket", path: "/_fw/agent-ws"},
		{name: "agent websocket trailing slash", path: "/_fw/agent-ws/"},
		{name: "percent-encoded underscore", path: "/%5ffw/dev/events"},
		{name: "percent-encoded dev segment", path: "/_fw/%64ev/events"},
		{name: "doubled slash", path: "/_fw//dev/events"},
		{name: "dot segment", path: "/_fw/rpc/../dev/events"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := upstreamHits.Load()
			req := httptest.NewRequest(http.MethodGet, "http://192.168.1.20:3001"+tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s status = %d, want %d", tc.path, rec.Code, http.StatusNotFound)
			}
			if got := upstreamHits.Load() - before; got != 0 {
				t.Fatalf("GET %s reached the application server %d time(s), want 0", tc.path, got)
			}
		})
	}
}

// TestBugfixIssue60PreviewForwardsAppRoutes covers #60: application routes
// under /_fw/ (here the RPC prefix /_fw/rpc/) are served by the application
// server through the preview listener, not refused.
func TestBugfixIssue60PreviewForwardsAppRoutes(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "rpc get", method: http.MethodGet, path: "/_fw/rpc/greet"},
		{name: "rpc post", method: http.MethodPost, path: "/_fw/rpc/greet"},
		{name: "auto endpoint", method: http.MethodPost, path: "/_fw/auto"},
		{name: "metrics", method: http.MethodGet, path: "/_fw/metrics"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotMethod string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotMethod = r.URL.Path, r.Method
				_, _ = io.WriteString(w, "app-ok")
			}))
			defer upstream.Close()
			_, h := newPreviewTestServerWithUpstream(t, upstream.URL)

			req := httptest.NewRequest(tc.method, "http://192.168.1.20:3001"+tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s status = %d, want %d", tc.method, tc.path, rec.Code, http.StatusOK)
			}
			if rec.Body.String() != "app-ok" {
				t.Fatalf("%s %s body = %q, want the application response", tc.method, tc.path, rec.Body.String())
			}
			if gotPath != tc.path || gotMethod != tc.method {
				t.Fatalf("application saw %s %s, want %s %s", gotMethod, gotPath, tc.method, tc.path)
			}
		})
	}
}

// TestBugfixIssue60PreviewPageHasNoDevMarkers covers #60: a page served on the
// preview listener carries no dev session token, dev flag or state snapshot flag.
func TestBugfixIssue60PreviewPageHasNoDevMarkers(t *testing.T) {
	srv, h := newPreviewTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.20:3001/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "hello preview") {
		t.Fatalf("GET / body = %q, want the app page", body)
	}
	for _, marker := range []string{"fw-dev", "fw-dev-session", "fw-dev-state-snapshot", srv.BrowserSessionToken(), srv.MCPToken()} {
		if strings.Contains(body, marker) {
			t.Fatalf("preview page contains %q; body = %q", marker, body)
		}
	}
}

// TestBugfixIssue60PreviewServesAssets covers #60: built assets load from the
// preview listener so a phone can run the app.
func TestBugfixIssue60PreviewServesAssets(t *testing.T) {
	_, h := newPreviewTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.20:3001/_fw/assets/app.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET asset status = %d, want %d", rec.Code, http.StatusOK)
	}
	body, _ := io.ReadAll(rec.Body)
	if string(body) != "console.log(1)" {
		t.Fatalf("GET asset body = %q, want the built file", body)
	}
}

// TestBugfixIssue60DefaultListenerStaysLoopback covers #60: the default
// handler keeps the loopback Host policy even when a preview address is set.
func TestBugfixIssue60DefaultListenerStaysLoopback(t *testing.T) {
	srv, _ := newPreviewTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.20:3001/", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("default listener with LAN Host status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// TestBugfixIssue60InjectDevMetaWithoutSession covers #60: with no browser
// session token the HTML is returned unchanged, with no dev markers.
func TestBugfixIssue60InjectDevMetaWithoutSession(t *testing.T) {
	cases := []struct {
		name     string
		token    string
		snapshot bool
		want     string
	}{
		{name: "no session", token: "", snapshot: true, want: "<html><head></head></html>"},
		{name: "session", token: "tok", snapshot: false, want: `<html><head><meta name="fw-dev" content="1"><meta name="fw-dev-session" content="tok"><meta name="fw-dev-state-snapshot" content="0"></head></html>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(injectDevMeta([]byte("<html><head></head></html>"), tc.token, tc.snapshot))
			if got != tc.want {
				t.Fatalf("injectDevMeta() = %q, want %q", got, tc.want)
			}
		})
	}
}
