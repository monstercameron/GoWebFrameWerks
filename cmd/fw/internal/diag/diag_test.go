package diag

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseGoBuildJSON(t *testing.T) {
	raw := []byte(`{"ImportPath":"example/app","Action":"build-output","Output":"# example/app\n"}
{"ImportPath":"example/app","Action":"build-output","Output":"ui/app.go:42:13: undefined: rx.Unknown\n"}
{"ImportPath":"example/app","Action":"build-fail"}
`)
	diags := ParseGoBuildJSON(raw, "")
	if len(diags) != 1 {
		t.Fatalf("len(diags) = %d, want 1", len(diags))
	}
	d := diags[0]
	if d.Code != "FW-BUILD-TYPE" || d.File != "ui/app.go" || d.Line != 42 || d.Col != 13 {
		t.Fatalf("unexpected diagnostic: %+v", d)
	}
}

func TestParseGoTestJSON(t *testing.T) {
	raw := []byte(`{"Action":"pass","Package":"example/rx","Test":"TestSignal","Elapsed":0.01}
{"Action":"output","Package":"example/rx","Test":"TestFail","Output":"rx_test.go:10: got 1, want 2\n"}
{"Action":"fail","Package":"example/rx","Test":"TestFail","Elapsed":0.02}
{"Action":"skip","Package":"example/rx","Test":"TestSkip","Elapsed":0.00}
`)
	sum, diags := ParseGoTestJSON(raw)
	if sum.Passed != 1 || sum.Failed != 1 || sum.Skipped != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if len(diags) != 1 || diags[0].Code != "FW-TEST-FAIL" {
		t.Fatalf("unexpected test diagnostics: %+v", diags)
	}
}

func TestClassifyStack(t *testing.T) {
	trace := `panic: boom
main.handler()
	/work/ui/app.go:10 +0x1
main.helper()
	/work/ui/helper.go:20 +0x2
main.third()
	/work/ui/third.go:30 +0x3
main.fourth()
	/work/ui/fourth.go:40 +0x4
github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set()
	/fw/rx/signal.go:50 +0x5
runtime.gopanic()
	/usr/local/go/src/runtime/panic.go:100 +0x6
runtime.other()
	/usr/local/go/src/runtime/other.go:200 +0x7
`
	b := ClassifyStack(trace)
	if len(b.App) != 3 {
		t.Fatalf("len(App) = %d, want 3", len(b.App))
	}
	if len(b.Framework) != 1 {
		t.Fatalf("len(Framework) = %d, want 1", len(b.Framework))
	}
	if len(b.Platform) != 1 {
		t.Fatalf("len(Platform) = %d, want 1", len(b.Platform))
	}
}

func TestSymbolicate(t *testing.T) {
	dir := t.TempDir()
	symPath := filepath.Join(dir, "app.sym")
	jsonPath := filepath.Join(dir, "app.sym.json")
	if err := os.WriteFile(symPath, []byte("0:runtime.wasmExit\n42:main.handleClick\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := BuildSymbolMapJSON(symPath, jsonPath); err != nil {
		t.Fatalf("BuildSymbolMapJSON() err = %v", err)
	}
	name, ok := Symbolicate(jsonPath, 42)
	if !ok || name != "main.handleClick" {
		t.Fatalf("Symbolicate(42) = (%q, %v), want (main.handleClick, true)", name, ok)
	}
}
