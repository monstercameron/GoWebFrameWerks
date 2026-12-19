package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestBugfixIssue16SoakLeavesNoProfiles covers #16 item 2: Chromium profiles
// and browser processes must not survive a soak run, whether it finishes or is
// cancelled mid-run. The temp root is redirected so any leftover is visible.
func TestBugfixIssue16SoakLeavesNoProfiles(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	if FindChromiumBinary() == "" {
		t.Skip("chromium not installed")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body><h1>Soak Cleanup</h1></body></html>`))
	}))
	t.Cleanup(srv.Close)

	cases := []struct {
		name    string
		timeout time.Duration
		actions int
		wantOK  bool
	}{
		{name: "completed run", timeout: 60 * time.Second, actions: 2, wantOK: true},
		{name: "cancelled mid-run", timeout: 4 * time.Second, actions: 400, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// t.TempDir() embeds the test and subtest names, which can push Chromium's
			// SingletonSocket path past the 108-byte Unix socket limit on Linux. A short
			// root keeps the check about leftovers, not about path length.
			root, err := os.MkdirTemp("", "fs")
			if err != nil {
				t.Fatalf("create short temp root: %v", err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(root) })
			t.Setenv("TMPDIR", root)
			t.Setenv("TMP", root)
			t.Setenv("TEMP", root)

			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			res, err := RunSoak(ctx, SoakOptions{URL: srv.URL + "/", Actions: tc.actions, Seed: 3, IntervalMs: 20})
			if tc.wantOK && (err != nil || !res.OK) {
				t.Fatalf("RunSoak err=%v res.OK=%v, want success", err, res.OK)
			}

			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatalf("read temp root: %v", err)
			}
			if len(entries) != 0 {
				names := make([]string, 0, len(entries))
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Fatalf("soak left %d entries in temp root: %v", len(entries), names)
			}
		})
	}
}
