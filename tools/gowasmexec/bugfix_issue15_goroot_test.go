//go:build !js || !wasm

package main

import (
	"os"
	"testing"
)

// TestBugfixIssue15BlankGOROOTFallsBackToGoEnv covers #15 item 24: a
// whitespace-only GOROOT must not be passed to `go env GOROOT`, which exits 2
// on the invalid value instead of reporting the real root.
func TestBugfixIssue15BlankGOROOTFallsBackToGoEnv(t *testing.T) {
	for _, value := range []string{"   ", "\t", " \t "} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv("GOROOT", value)
			root, err := getGoRoot()
			if err != nil {
				t.Fatalf("getGoRoot() with GOROOT=%q: got error %v, want a root", value, err)
			}
			if _, statErr := os.Stat(root); statErr != nil {
				t.Fatalf("getGoRoot() = %q, want an existing directory: %v", root, statErr)
			}
		})
	}
}
