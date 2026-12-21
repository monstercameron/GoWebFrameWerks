//go:build !js || !wasm

package grpcws

import (
	"os/exec"
	"strings"
	"testing"
)

func TestMethodDescriptorRejectsMismatchedTypesAtCompileTime(t *testing.T) {
	for _, name := range []string{"wrong_request", "wrong_response"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("go", "test", "./testdata/compilefail/"+name)
			cmd.Dir = "."
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("compile-fail fixture built successfully, want type error: %s", out)
			}
			if !strings.Contains(string(out), "cannot use") {
				t.Fatalf("compile-fail fixture output = %s, want type mismatch diagnostic", out)
			}
		})
	}
}
