//go:build !js || !wasm

package main

import "testing"

// TestBugfixIssue15CoverProfileRejectsNegativeCounts covers #15: a profile
// line with a negative statement or hit count is corrupt and must be an error
// instead of being counted as zero.
func TestBugfixIssue15CoverProfileRejectsNegativeCounts(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		wantErr bool
	}{
		{name: "valid", line: "a/b.go:1.1,2.2 3 1", wantErr: false},
		{name: "zero hits", line: "a/b.go:1.1,2.2 3 0", wantErr: false},
		{name: "negative hit count", line: "a/b.go:1.1,2.2 3 -1", wantErr: true},
		{name: "negative statement count", line: "a/b.go:1.1,2.2 -3 1", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parseCoverProfile("mode: set\n" + tc.line + "\n")
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseCoverProfile error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}
