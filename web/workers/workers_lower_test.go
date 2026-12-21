//go:build !js || !wasm

package workers

import "testing"

func TestToLowerASCII(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"already lower", "already lower"},
		{"MiXeD-Case_123", "mixed-case_123"},
		{"JAVASCRIPT", "javascript"},
		{"\u00c9COLE", "\u00c9cole"}, // non-ASCII bytes pass through unchanged
	}
	for _, tc := range tests {
		if got := toLowerASCII(tc.in); got != tc.want {
			t.Errorf("toLowerASCII(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
