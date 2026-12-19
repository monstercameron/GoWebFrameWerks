package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

// TestIssue28EscapeSrcsetURL pins the srcset candidate escaper used for issue
// #28 H-07. The no-escape row must return the input unchanged.
func TestIssue28EscapeSrcsetURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "fast path no special bytes", in: "/a/b-320w.jpg", want: "/a/b-320w.jpg"},
		{name: "fast path empty", in: "", want: ""},
		{name: "comma", in: "/a,b.jpg", want: "/a%2Cb.jpg"},
		{name: "space", in: "/a b.jpg", want: "/a%20b.jpg"},
		{name: "all whitespace kinds", in: "a\tb\nc\fd\re", want: "a%09b%0Ac%0Cd%0De"},
		{name: "percent kept", in: "/a%20b,c", want: "/a%20b%2Cc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := escapeSrcsetURL(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIssue28EscapeSrcsetURLNoAlloc proves the fast path allocates nothing.
func TestIssue28EscapeSrcsetURLNoAlloc(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	in := "/static/images/hero-640w.webp"
	allocs := testing.AllocsPerRun(100, func() {
		_ = escapeSrcsetURL(in)
	})
	if allocs != 0 {
		t.Fatalf("got %v allocs/op, want 0", allocs)
	}
}
