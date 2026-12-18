package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScaffoldCompilesNativeAndWasm(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root go.mod not found at %s: %v", repoRoot, err)
	}

	base := t.TempDir()
	res, err := Scaffold(base, "demo-app")
	if err != nil {
		t.Fatalf("Scaffold() err = %v", err)
	}

	goModPath := filepath.Join(res.ProjectDir, "go.mod")
	goModBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read scaffolded go.mod: %v", err)
	}
	updatedGoMod := string(goModBytes) + "\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(goModPath, []byte(updatedGoMod), 0o644); err != nil {
		t.Fatalf("update go.mod with replace: %v", err)
	}

	// Verify native build across all packages (including root embed before fw build).
	nativeCmd := exec.Command("go", "build", "./...")
	nativeCmd.Dir = res.ProjectDir
	if out, err := nativeCmd.CombinedOutput(); err != nil {
		t.Fatalf("native `go build ./...` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	outDir := t.TempDir()
	srvBin := filepath.Join(outDir, "server")
	srvCmd := exec.Command("go", "build", "-o", srvBin, "./cmd/server")
	srvCmd.Dir = res.ProjectDir
	if out, err := srvCmd.CombinedOutput(); err != nil {
		t.Fatalf("native `go build ./cmd/server` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify js/wasm client build.
	wasmOut := filepath.Join(outDir, "app.wasm")
	wasmCmd := exec.Command("go", "build", "-o", wasmOut, "./cmd/client")
	wasmCmd.Dir = res.ProjectDir
	wasmCmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := wasmCmd.CombinedOutput(); err != nil {
		t.Fatalf("wasm `GOOS=js GOARCH=wasm go build ./cmd/client` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify scaffolded project also passes fw vet with zero errors.
	vetRes, err := RunVet(res.ProjectDir)
	if err != nil {
		t.Fatalf("RunVet on scaffolded project: %v", err)
	}
	for _, d := range vetRes.Diagnostics {
		if d.Severity == "error" {
			t.Fatalf("unexpected vet error on scaffolded project: %+v", d)
		}
	}
}
