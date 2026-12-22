package tools

import (
	"strings"
	"testing"
)

func TestWasmOptStatusHintsBinaryenInstall(t *testing.T) {
	missing := wasmOptStatus(DepStatus{Name: "wasm-opt", Found: false})
	if !strings.Contains(missing.Note, "Binaryen") {
		t.Fatalf("missing wasm-opt note does not name Binaryen: %q", missing.Note)
	}
	found := wasmOptStatus(DepStatus{Name: "wasm-opt", Found: true, Note: "kept"})
	if found.Note != "kept" {
		t.Fatalf("found wasm-opt note changed: %q", found.Note)
	}
}
