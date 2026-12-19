package tools

import (
	"errors"
	"strings"
	"testing"
)

// TestBugfixIssue16SoakStderrTailInError covers the soak failure path where the
// driver exits non-zero without a JSON summary: the returned error must carry
// the tail of the driver's stderr, so the browser's own message is visible.
func TestBugfixIssue16SoakStderrTailInError(t *testing.T) {
	sentinel := errors.New("exit status 1")
	longJunk := strings.Repeat("node frame junk line\n", 400) // about 8 KB
	cases := []struct {
		name       string
		stderr     string
		wantTail   string
		wantAbsent string
		wantUnwrap bool
	}{
		{name: "empty stderr returns the error unchanged", stderr: "", wantUnwrap: true},
		{
			name:       "short stderr is quoted whole",
			stderr:     "Error: Chromium exited early\nFailed to create socket: path too long\n",
			wantTail:   "Failed to create socket: path too long",
			wantUnwrap: true,
		},
		{
			name:       "long stderr keeps only the final bytes",
			stderr:     longJunk + "FINAL: Chromium said the profile path is too long\n",
			wantTail:   "FINAL: Chromium said the profile path is too long",
			wantAbsent: strings.Repeat("node frame junk line\n", 200),
			wantUnwrap: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := withSoakStderr(sentinel, []byte(tc.stderr))
			if err == nil {
				t.Fatalf("got nil error, want an error")
			}
			if tc.wantUnwrap && !errors.Is(err, sentinel) {
				t.Fatalf("errors.Is(err, sentinel) = false, want true; err=%v", err)
			}
			if tc.wantTail == "" {
				if err != sentinel {
					t.Fatalf("got %v, want the original error unchanged", err)
				}
				return
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantTail) {
				t.Fatalf("got %q, want it to contain %q", msg, tc.wantTail)
			}
			if !strings.HasPrefix(msg, sentinel.Error()) {
				t.Fatalf("got %q, want it to start with %q", msg, sentinel.Error())
			}
			if tc.wantAbsent != "" && strings.Contains(msg, tc.wantAbsent) {
				t.Fatalf("got %d bytes of stderr, want only the tail of about %d bytes", len(msg), soakStderrTailBytes)
			}
			if len(msg) > soakStderrTailBytes+256 {
				t.Fatalf("got %d bytes, want at most %d", len(msg), soakStderrTailBytes+256)
			}
		})
	}
}

// TestBugfixIssue16SoakStderrTailStartsOnLine checks that a cut in the middle of
// a line drops the partial first line instead of quoting a fragment.
func TestBugfixIssue16SoakStderrTailStartsOnLine(t *testing.T) {
	raw := strings.Repeat("x", soakStderrTailBytes) + "\nlast line\n"
	got := soakStderrTail([]byte(raw))
	if got != "last line" {
		t.Fatalf("got %q, want %q", got, "last line")
	}
}
