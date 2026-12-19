//go:build !js || !wasm

package assets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAddr(t *testing.T) {
	tests := []struct {
		name        string
		addrEnv     string
		portEnv     string
		defaultAddr string
		want        string
	}{
		{name: "default", defaultAddr: ":8080", want: ":8080"},
		{name: "addr_wins", addrEnv: "127.0.0.1:9001", portEnv: "9002", defaultAddr: ":8080", want: "127.0.0.1:9001"},
		{name: "port_number", portEnv: "9002", defaultAddr: ":8080", want: ":9002"},
		{name: "port_with_host", portEnv: "127.0.0.1:9003", defaultAddr: ":8080", want: "127.0.0.1:9003"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ADDR", tc.addrEnv)
			t.Setenv("PORT", tc.portEnv)
			if got := Addr(tc.defaultAddr); got != tc.want {
				t.Fatalf("Addr(%q) = %q, want %q", tc.defaultAddr, got, tc.want)
			}
		})
	}
}

func TestIsDistFreshAndCleanStale(t *testing.T) {
	dir := t.TempDir()
	exDir := filepath.Join(dir, "examples", "01-demo")
	distDir := filepath.Join(exDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srcPath := filepath.Join(exDir, "ui.go")
	if err := os.WriteFile(srcPath, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(srcPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	if isDistFresh(exDir, distDir) {
		t.Fatal("got fresh=true with missing manifest, want false")
	}

	files := map[string]string{
		"app.new.wasm":     "wasm",
		"app.old.wasm":     "old",
		"wasm_exec.new.js": "exec",
		"loader.new.js":    "loader",
		"fw-manifest.json": "",
	}
	mf := manifest{
		SchemaVersion: 1,
		BuildHash:     "new",
		Assets: manifestAssets{
			Wasm:     "app.new.wasm",
			WasmExec: "wasm_exec.new.js",
			Loader:   "loader.new.js",
		},
	}
	mfBytes, err := json.Marshal(mf)
	if err != nil {
		t.Fatal(err)
	}
	files["fw-manifest.json"] = string(mfBytes)
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(distDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if !isDistFresh(exDir, distDir) {
		t.Fatal("got fresh=false for valid up-to-date dist, want true")
	}

	if err := cleanStaleAssets(distDir, "app.new.wasm", "wasm_exec.new.js", "loader.new.js"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(distDir, "app.old.wasm")); !os.IsNotExist(err) {
		t.Fatalf("expected app.old.wasm to be removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(distDir, "app.new.wasm")); err != nil {
		t.Fatalf("expected app.new.wasm to remain, stat err = %v", err)
	}

	// Touch source file newer than manifest: dist should become stale.
	newTime := time.Now().Add(time.Minute)
	if err := os.Chtimes(srcPath, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	if isDistFresh(exDir, distDir) {
		t.Fatal("got fresh=true after source file became newer, want false")
	}
}

func TestOpenRejectsTraversal(t *testing.T) {
	if _, err := OpenInRoot(t.TempDir(), "../escape"); err == nil {
		t.Fatal("got nil error for path traversal, want error")
	}
	if _, err := OpenInRoot(t.TempDir(), ""); err == nil {
		t.Fatal("got nil error for empty path, want error")
	}
}

func TestLoaderJSIncludesWorkerAndSRI(t *testing.T) {
	js := loaderJS()
	for _, needle := range []string{
		"WorkerGlobalScope",
		`msg.type !== "fw-init"`,
		"window.__FW_LOADER__",
		`preload.getAttribute("integrity")`,
		"integrity: wasmSRI",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("loaderJS missing %q", needle)
		}
	}
}
