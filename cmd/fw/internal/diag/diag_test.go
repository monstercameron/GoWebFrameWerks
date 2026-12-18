package diag

import (
	"os"
	"path/filepath"
	"strings"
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

func TestParseGoTestJSONPackageFailure(t *testing.T) {
	// 1. Package-level failure (e.g. TestMain panic or build failure) with no individual test fail.
	rawPkgOnly := []byte(`{"Action":"output","Package":"example/broken","Output":"panic: init boom\n"}
{"Action":"output","Package":"example/broken","Output":"FAIL\texample/broken\t0.012s\n"}
{"Action":"fail","Package":"example/broken","Elapsed":0.012}
`)
	sum, diags := ParseGoTestJSON(rawPkgOnly)
	if sum.Failed != 1 {
		t.Fatalf("sum.Failed = %d, want 1", sum.Failed)
	}
	if sum.Elapsed != 0.012 {
		t.Fatalf("sum.Elapsed = %v, want 0.012", sum.Elapsed)
	}
	if len(diags) != 1 || diags[0].Code != "FW-TEST-FAIL" {
		t.Fatalf("expected 1 FW-TEST-FAIL diagnostic, got %+v", diags)
	}
	if !strings.Contains(diags[0].Message, "example/broken") || !strings.Contains(diags[0].Message, "panic: init boom") {
		t.Fatalf("unexpected package failure message: %q", diags[0].Message)
	}

	// 2. Package-level fail after an individual test already failed must NOT double-count.
	rawTestAndPkg := []byte(`{"Action":"output","Package":"example/rx","Test":"TestOne","Output":"rx_test.go:5: fail\n"}
{"Action":"fail","Package":"example/rx","Test":"TestOne","Elapsed":0.01}
{"Action":"output","Package":"example/rx","Output":"FAIL\texample/rx\t0.02s\n"}
{"Action":"fail","Package":"example/rx","Elapsed":0.02}
`)
	sum2, diags2 := ParseGoTestJSON(rawTestAndPkg)
	if sum2.Failed != 1 {
		t.Fatalf("sum2.Failed = %d, want 1 (must not double-count package fail)", sum2.Failed)
	}
	if len(diags2) != 1 {
		t.Fatalf("len(diags2) = %d, want 1", len(diags2))
	}
}

func TestClassifyStackPathsWithSpaces(t *testing.T) {
	trace := `panic: boom
main.handler()
	/Users/my user/my project/ui/app.go:42 +0x1a
main.winHelper()
	C:\Users\my user\My App\main.go:99 +0x2b
main.noOffset()
	/path with spaces/plain.go:7
`
	b := ClassifyStack(trace)
	if len(b.App) != 3 {
		t.Fatalf("len(App) = %d, want 3 (%+v)", len(b.App), b.App)
	}
	if b.App[0].File != "/Users/my user/my project/ui/app.go" || b.App[0].Line != 42 {
		t.Fatalf("frame[0] = %+v, want /Users/my user/my project/ui/app.go:42", b.App[0])
	}
	if b.App[1].File != "C:/Users/my user/My App/main.go" || b.App[1].Line != 99 {
		t.Fatalf("frame[1] = %+v, want C:/Users/my user/My App/main.go:99", b.App[1])
	}
	if b.App[2].File != "/path with spaces/plain.go" || b.App[2].Line != 7 {
		t.Fatalf("frame[2] = %+v, want /path with spaces/plain.go:7", b.App[2])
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
