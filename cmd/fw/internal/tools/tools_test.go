package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestScaffoldProject(t *testing.T) {
	base := t.TempDir()
	res, err := ScaffoldProject(base, "my-app")
	if err != nil {
		t.Fatalf("ScaffoldProject() err = %v", err)
	}
	wantFiles := []string{
		"fw.json",
		"go.mod",
		"assets.go",
		"shared/rpc.go",
		"ui/app.go",
		"cmd/client/main.go",
		"cmd/server/main.go",
		"dist/.gitkeep",
	}
	for _, rel := range wantFiles {
		p := filepath.Join(res.ProjectDir, filepath.FromSlash(rel))
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing scaffolded file %s: %v", rel, err)
		}
	}
}

func TestRunDoctor(t *testing.T) {
	rep := RunDoctor(context.Background())
	if !rep.OK {
		t.Fatalf("expected RunDoctor().OK = true on Go toolchain machine, got %+v", rep)
	}
	var foundGo, foundWasmExec bool
	for _, d := range rep.Dependencies {
		if d.Name == "go" && d.Found {
			foundGo = true
		}
		if d.Name == "wasm_exec.js" && d.Found {
			foundWasmExec = true
		}
	}
	if !foundGo || !foundWasmExec {
		t.Fatalf("expected go and wasm_exec.js to be found: %+v", rep.Dependencies)
	}
}

func TestConvertMarkup(t *testing.T) {
	jsx := `<div className="flex p-4 unknown-btn">
  <h1>Title</h1>
  <CustomWidget />
  {count}
</div>`
	res, err := ConvertMarkup("App.jsx", jsx)
	if err != nil {
		t.Fatalf("ConvertMarkup() err = %v", err)
	}
	if !strings.Contains(res.GoCode, `css.Display("flex")`) || !strings.Contains(res.GoCode, `css.UnsafeExternalClass("unknown-btn")`) || !strings.Contains(res.GoCode, `h.T("Title")`) {
		t.Fatalf("unexpected converted Go code:\n%s", res.GoCode)
	}
	if strings.Contains(res.GoCode, "h.Text(") {
		t.Fatalf("ConvertMarkup emitted legacy h.Text:\n%s", res.GoCode)
	}
	if res.TodoCount < 2 {
		t.Fatalf("expected >= 2 TODOs for CustomWidget and {count}, got %d", res.TodoCount)
	}
}

func TestRunVet(t *testing.T) {
	dir := t.TempDir()
	badFile := filepath.Join(dir, "cmd", "client", "bad_wasm.go")
	if err := os.MkdirAll(filepath.Dir(badFile), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package main

import (
	"reflect"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var globalSig = rx.New(0)

func View() h.Node {
	_ = reflect.TypeOf(0)
	return h.Table(h.Tr())
}
`
	if err := os.WriteFile(badFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	codes := make(map[string]bool)
	for _, d := range res.Diagnostics {
		codes[d.Code] = true
	}
	for _, want := range []string{"FW-VET-GLOBAL-SIGNAL", "FW-VET-BANNED-WASM-IMPORT", "FW-VET-TABLE-TBODY"} {
		if !codes[want] {
			t.Fatalf("missing expected vet code %s in %+v", want, res.Diagnostics)
		}
	}
}

func TestRunDocLint(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "README.md")
	content := "# Demo\n\nRun `fw build --json`.\n\n```go\npackage main\nfunc main() {}\n```\n"
	if err := os.WriteFile(md, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := RunDocLint(dir, []string{md})
	if err != nil {
		t.Fatalf("RunDocLint() err = %v", err)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
	}
}

func TestAnalyzeSizeBudget(t *testing.T) {
	dir := t.TempDir()
	wasmFile := filepath.Join(dir, "app.wasm")
	if err := os.WriteFile(wasmFile, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Budgets.MaxWasmRawBytes = 1024
	rep, err := AnalyzeSize(context.Background(), "", cfg, wasmFile)
	if err != nil {
		t.Fatalf("AnalyzeSize() err = %v", err)
	}
	if rep.BudgetPassed {
		t.Fatalf("expected BudgetPassed=false when 2048 > 1024")
	}
}

func TestAnalyzeSizeFlagAndPathValidation(t *testing.T) {
	cfg := config.Default()
	if _, err := AnalyzeSize(context.Background(), "", cfg, "-toolexec=/bin/sh"); err == nil {
		t.Fatalf("expected error for leading '-' wasmPath")
	}
	dir := t.TempDir()
	if _, err := AnalyzeSize(context.Background(), dir, cfg, "../outside.wasm"); err == nil {
		t.Fatalf("expected error for escaping wasmPath")
	}
}
