package tools

import (
	"go/parser"
	"go/token"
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
	if !strings.Contains(string(goModBytes), FrameworkModuleVersion) {
		t.Fatalf("default go.mod missing FrameworkModuleVersion %q:\n%s", FrameworkModuleVersion, string(goModBytes))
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

func TestScaffoldLocalFirstTemplate(t *testing.T) {
	base := t.TempDir()

	if _, err := ScaffoldProjectWithOptions(base, "bad-tmpl", ScaffoldOptions{Template: "does-not-exist"}); err == nil {
		t.Fatalf("expected error for unknown scaffold template")
	}

	// Verify alias "local-first-crud" works as well.
	aliasRes, err := ScaffoldProjectWithOptions(base, "crud-alias", ScaffoldOptions{Template: "local-first-crud"})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(local-first-crud) err = %v", err)
	}
	if aliasRes.Template != TemplateLocalFirst {
		t.Fatalf("aliasRes.Template = %q, want %q", aliasRes.Template, TemplateLocalFirst)
	}

	res, err := ScaffoldProjectWithOptions(base, "local-tasks", ScaffoldOptions{Template: TemplateLocalFirst})
	if err != nil {
		t.Fatalf("ScaffoldProjectWithOptions(local-first) err = %v", err)
	}
	if res.Template != TemplateLocalFirst {
		t.Fatalf("res.Template = %q, want %q", res.Template, TemplateLocalFirst)
	}

	expectedFiles := []string{
		"fw.json",
		"go.mod",
		"assets.go",
		"ui/store.go",
		"ui/app.go",
		"ui/app_test.go",
		"cmd/client/main.go",
		"cmd/server/main.go",
		"dist/.gitkeep",
	}
	fset := token.NewFileSet()
	for _, rel := range expectedFiles {
		full := filepath.Join(res.ProjectDir, filepath.FromSlash(rel))
		if _, err := os.Stat(full); err != nil {
			t.Fatalf("expected scaffolded file %q: %v", rel, err)
		}
		if strings.HasSuffix(rel, ".go") {
			f, err := parser.ParseFile(fset, full, nil, parser.ParseComments)
			if err != nil {
				t.Fatalf("scaffolded Go file %q failed AST parse: %v", rel, err)
			}
			if !strings.HasSuffix(rel, "_test.go") {
				if diags := checkBlockingInHandlers(fset, f, rel); len(diags) != 0 {
					t.Fatalf("unexpected FW-VET-BLOCKING-HANDLER in %s: %+v", rel, diags)
				}
				if diags := checkGetNilMisuse(fset, f, rel); len(diags) != 0 {
					t.Fatalf("unexpected FW-VET-GET-NIL in %s: %+v", rel, diags)
				}
			}
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root go.mod not found at %s: %v", repoRoot, err)
	}

	goModPath := filepath.Join(res.ProjectDir, "go.mod")
	goModBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read scaffolded go.mod: %v", err)
	}
	if !strings.Contains(string(goModBytes), FrameworkModuleVersion) {
		t.Fatalf("local-first go.mod missing FrameworkModuleVersion %q:\n%s", FrameworkModuleVersion, string(goModBytes))
	}
	updatedGoMod := string(goModBytes) + "\nreplace github.com/monstercameron/GoWebFrameWerks => " + filepath.ToSlash(repoRoot) + "\n"
	if err := os.WriteFile(goModPath, []byte(updatedGoMod), 0o644); err != nil {
		t.Fatalf("update go.mod with replace: %v", err)
	}

	// Verify native build across all packages.
	nativeCmd := exec.Command("go", "build", "./...")
	nativeCmd.Dir = res.ProjectDir
	if out, err := nativeCmd.CombinedOutput(); err != nil {
		t.Fatalf("local-first native `go build ./...` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify generated testkit unit tests pass.
	testCmd := exec.Command("go", "test", "-count=1", "./...")
	testCmd.Dir = res.ProjectDir
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("local-first `go test ./...` failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify js/wasm client build.
	outDir := t.TempDir()
	wasmOut := filepath.Join(outDir, "app.wasm")
	wasmCmd := exec.Command("go", "build", "-o", wasmOut, "./cmd/client")
	wasmCmd.Dir = res.ProjectDir
	wasmCmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := wasmCmd.CombinedOutput(); err != nil {
		t.Fatalf("local-first wasm build failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}

	// Verify fw vet passes with zero errors.
	vetRes, err := RunVet(res.ProjectDir)
	if err != nil {
		t.Fatalf("RunVet on local-first project: %v", err)
	}
	for _, d := range vetRes.Diagnostics {
		if d.Severity == "error" {
			t.Fatalf("unexpected vet error on local-first project: %+v", d)
		}
	}
}
