package builder

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestPruneStaleBuildsKeepsCurrentAndPrevious guards issue #43: rebuilds must
// not accumulate hashed bundles in dist. Only the current and the previous build
// survive; unrelated files are never removed.
func TestPruneStaleBuildsKeepsCurrentAndPrevious(t *testing.T) {
	outDir := t.TempDir()
	files := []string{
		"app.aaaaaaaaaaaa.wasm",
		"app.aaaaaaaaaaaa.sym.json",
		"app.aaaaaaaaaaaa.wasm.br",
		"app.bbbbbbbbbbbb.wasm",
		"app.bbbbbbbbbbbb.wasm.br",
		"app.bbbbbbbbbbbb.simd.wasm",
		"loader.bbbbbbbbbbbb.js",
		"wasm_exec.bbbbbbbbbbbb.js",
		"app.cccccccccccc.wasm",
		"app.cccccccccccc.wasm.br",
		"loader.cccccccccccc.js",
		"wasm_exec.cccccccccccc.js",
		"app.raw.wasm",
		"app.opt.final.wasm",
		"index.html",
		"fw-manifest.json",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	current := config.Manifest{Assets: config.ManifestAssets{
		Wasm: "app.cccccccccccc.wasm", WasmExec: "wasm_exec.cccccccccccc.js", Loader: "loader.cccccccccccc.js",
	}}
	previous := config.Manifest{Assets: config.ManifestAssets{
		Wasm: "app.bbbbbbbbbbbb.wasm", WasmSIMD: "app.bbbbbbbbbbbb.simd.wasm",
		WasmExec: "wasm_exec.bbbbbbbbbbbb.js", Loader: "loader.bbbbbbbbbbbb.js",
	}}

	if err := pruneStaleBuilds(outDir, current, previous); err != nil {
		t.Fatalf("pruneStaleBuilds() err = %v", err)
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"app.bbbbbbbbbbbb.simd.wasm",
		"app.bbbbbbbbbbbb.wasm",
		"app.bbbbbbbbbbbb.wasm.br",
		"app.cccccccccccc.wasm",
		"app.cccccccccccc.wasm.br",
		"app.opt.final.wasm",
		"app.raw.wasm",
		"fw-manifest.json",
		"index.html",
		"loader.bbbbbbbbbbbb.js",
		"loader.cccccccccccc.js",
		"wasm_exec.bbbbbbbbbbbb.js",
		"wasm_exec.cccccccccccc.js",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("remaining files = %v, want %v", got, want)
	}
}

func TestIsHashedBundleName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "app.0123456789ab.wasm", want: true},
		{name: "app.0123456789ab.sym.json", want: true},
		{name: "wasm_exec.0123456789ab.js", want: true},
		{name: "app.0123456789AB.wasm", want: false},
		{name: "app.0123.wasm", want: false},
		{name: "app.raw.wasm", want: false},
		{name: "other.0123456789ab.wasm", want: false},
		{name: "app.0123456789ab.", want: false},
		{name: "index.html", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isHashedBundleName(tc.name); got != tc.want {
				t.Fatalf("isHashedBundleName(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
