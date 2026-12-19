package devserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bugfixDevFallbackCSPNonce extracts the style-src nonce from a CSP header, failing the test if it has none.
func bugfixDevFallbackCSPNonce(t *testing.T, csp string) string {
	t.Helper()
	for _, d := range strings.Split(csp, ";") {
		d = strings.TrimSpace(d)
		if !strings.HasPrefix(d, "style-src ") {
			continue
		}
		const marker = "'nonce-"
		i := strings.Index(d, marker)
		if i < 0 {
			t.Fatalf("style-src %q has no nonce", d)
		}
		rest := d[i+len(marker):]
		j := strings.Index(rest, "'")
		if j < 0 {
			t.Fatalf("unterminated nonce in %q", d)
		}
		return rest[:j]
	}
	t.Fatalf("CSP %q has no style-src", csp)
	return ""
}

// bugfixDevFallbackCSPCheck asserts a fallback HTML response: the CSP nonce appears in the
// style-src, the body has an empty data-fw-css style with that nonce inside <head>, and no unsafe-inline.
func bugfixDevFallbackCSPCheck(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	nonce := bugfixDevFallbackCSPNonce(t, csp)
	if len(nonce) < 22 {
		t.Errorf("nonce %q is shorter than 128 bits of base64", nonce)
	}
	if strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP %q must not contain unsafe-inline", csp)
	}
	body := rec.Body.String()
	style := `<style data-fw-css nonce="` + nonce + `"></style>`
	idx := strings.Index(body, style)
	if idx < 0 {
		t.Fatalf("body has no %s element", style)
	}
	if headEnd := strings.Index(body, "</head>"); headEnd < 0 || idx > headEnd {
		t.Errorf("nonce style element is not inside <head>")
	}
	return nonce
}

// TestBugfixDevFallbackCSPShell covers the built-in shell: its style-src allows a nonce
// that the body's data-fw-css style carries, and every response gets a fresh nonce.
func TestBugfixDevFallbackCSPShell(t *testing.T) {
	projectDir := t.TempDir()
	serve := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		serveLocalDevFallback(rec, req, projectDir, "", "dist", "tok", "localhost", true, false, "")
		return rec
	}
	first := bugfixDevFallbackCSPCheck(t, serve())
	second := bugfixDevFallbackCSPCheck(t, serve())
	if first == second {
		t.Fatalf("two responses share nonce %q, want a fresh nonce per response", first)
	}
}

// TestBugfixDevFallbackCSPDistHTML covers an HTML file served from dist by the fallback.
func TestBugfixDevFallbackCSPDistHTML(t *testing.T) {
	projectDir := t.TempDir()
	distDir := filepath.Join(projectDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	page := []byte("<!doctype html><html><head><title>x</title></head><body>hi</body></html>")
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), page, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	serveLocalDevFallback(rec, req, projectDir, "", "dist", "tok", "localhost", true, false, "")
	bugfixDevFallbackCSPCheck(t, rec)
	if !strings.Contains(rec.Body.String(), "<title>x</title>") {
		t.Errorf("dist page body was not preserved")
	}
}

// TestBugfixDevFallbackCSPProxiedUpstreamUnchanged covers responses proxied from the app server:
// their policy changes only as applyDevCSPHeaders already did (connect-src), with no style nonce added.
func TestBugfixDevFallbackCSPProxiedUpstreamUnchanged(t *testing.T) {
	const upstreamCSP = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'self'"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", upstreamCSP)
		_, _ = w.Write([]byte("<!doctype html><html><head></head><body>app</body></html>"))
	}))
	t.Cleanup(upstream.Close)

	front := httptest.NewServer(newAppProxyHandler(func() string { return upstream.URL }, nil, "", "", "", "tok", "localhost", true, false, ""))
	t.Cleanup(front.Close)

	resp, err := http.Get(front.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	got := resp.Header.Get("Content-Security-Policy")

	want := http.Header{}
	want.Set("Content-Security-Policy", upstreamCSP)
	applyDevCSPHeaders(want, "localhost", true)
	if got != want.Get("Content-Security-Policy") {
		t.Fatalf("proxied CSP = %q, want %q", got, want.Get("Content-Security-Policy"))
	}
	if strings.Contains(got, "nonce-") {
		t.Errorf("proxied CSP %q gained a nonce", got)
	}
}
