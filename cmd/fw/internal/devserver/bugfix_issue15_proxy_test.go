package devserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestBugfixIssue15DevEncodingAccepted covers #15 item 17: a coding listed
// with q=0 is refused, not served.
func TestBugfixIssue15DevEncodingAccepted(t *testing.T) {
	cases := []struct {
		name   string
		accept string
		coding string
		want   bool
	}{
		{name: "plain gzip", accept: "gzip, deflate", coding: "gzip", want: true},
		{name: "q zero refused", accept: "gzip;q=0, identity", coding: "gzip", want: false},
		{name: "q zero decimal", accept: "br;q=0.000, gzip", coding: "br", want: false},
		{name: "q positive", accept: "gzip;q=0.5", coding: "gzip", want: true},
		{name: "absent", accept: "identity", coding: "gzip", want: false},
		{name: "case and spacing", accept: " GZIP ; Q=1 ", coding: "gzip", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := devEncodingAccepted(tc.accept, tc.coding); got != tc.want {
				t.Fatalf("devEncodingAccepted(%q, %q) = %v, want %v", tc.accept, tc.coding, got, tc.want)
			}
		})
	}
}

// TestBugfixIssue15HeadHasNoBody covers #15 item 18: a HEAD request for an
// HTML asset must not write a body.
func TestBugfixIssue15HeadHasNoBody(t *testing.T) {
	projectDir := t.TempDir()
	distDir := filepath.Join(projectDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	page := []byte("<!doctype html><html><head></head><body>hi</body></html>")
	if err := os.WriteFile(filepath.Join(distDir, "page.html"), page, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	req := httptest.NewRequest(http.MethodHead, "/page.html", nil)
	rec := httptest.NewRecorder()
	serveLocalDevFallback(rec, req, projectDir, "", "dist", "tok", "localhost", false, false, "off")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if n := rec.Body.Len(); n != 0 {
		t.Fatalf("HEAD body length = %d, want 0", n)
	}
}

// TestBugfixIssue15EmptyCSSVarTokenRebuilds covers #15 item 15: a css.Token
// with an empty name must not produce a patch for the bare "--" property.
func TestBugfixIssue15EmptyCSSVarTokenRebuilds(t *testing.T) {
	prev := `package view
func Card() any {
	_ = css.Token("", "#fff")
	return h.Text("x")
}
`
	next := `package view
func Card() any {
	_ = css.Token("", "#000")
	return h.Text("x")
}
`
	ops, ok := DiffHotPatches(prev, next)
	if ok {
		t.Fatalf("DiffHotPatches ok = true with ops %+v, want false (rebuild)", ops)
	}
	for _, op := range ops {
		if op.Key == "--" {
			t.Fatalf("patch op emitted for empty CSS var name: %+v", op)
		}
	}
}
