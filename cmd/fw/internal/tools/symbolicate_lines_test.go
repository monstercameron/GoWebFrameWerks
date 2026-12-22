package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/wasmsym"
)

// symProgram is a Go program whose lines the test breaks at by offset.
const symProgram = `package main

//go:noinline
func work(n int) int {
	s := 0
	for i := 0; i < n; i++ {
		s += i
	}
	return s
}

func main() {
	println(work(3))
}
`

// buildSymModule builds symProgram as a js/wasm module in a temp dir. The
// ldflags are "" for a dev build and "-s -w" for a stripped one.
func buildSymModule(t *testing.T, ldflags string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go is not on PATH: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(symProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/sym\n\ngo 1.25.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "app.wasm")
	args := []string{"build", "-o", out}
	if ldflags != "" {
		args = append(args, "-ldflags="+ldflags)
	}
	args = append(args, ".")
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, msg)
	}
	return out
}

// positionIn returns the trace position "wasm-function[N]:0xOFF" of the first
// offset Breakpoints gives for line of main.go.
func positionIn(t *testing.T, path string, line int) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := wasmsym.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	offs, err := m.Breakpoints("main.go", line)
	if err != nil || len(offs) == 0 {
		t.Fatalf("line %d: offsets %v, %v", line, offs, err)
	}
	idx, ok := m.FunctionAt(offs[0])
	if !ok {
		t.Fatalf("offset %#x is in no function", offs[0])
	}
	return fmt.Sprintf("    at wasm-function[%d]:0x%x", idx, offs[0])
}

// TestSymbolicateLineTable checks that a dev build and a -s -w build are
// symbolicated from the line table, with no symbol map, and that the result
// names the function and its file and line.
func TestSymbolicateLineTable(t *testing.T) {
	for _, variant := range []struct{ name, ldflags string }{{"dev", ""}, {"stripped", "-s -w"}} {
		t.Run(variant.name, func(t *testing.T) {
			path := buildSymModule(t, variant.ldflags)
			trace := positionIn(t, path, 6) // the loop's first line
			res, err := Symbolicate(filepath.Dir(path), config.Config{}, path, "boom\n"+trace)
			if err != nil {
				t.Fatal(err)
			}
			if res.Mode != "line-table" {
				t.Fatalf("mode %q with warnings %v, want line-table", res.Mode, res.Warnings)
			}
			if !strings.Contains(res.SymbolicatedTrace, "main.work (main.go:") {
				t.Errorf("trace %q, want main.work with main.go:line", res.SymbolicatedTrace)
			}
			if strings.Contains(res.SymbolicatedTrace, "wasm-function") {
				t.Errorf("trace still has a raw position: %q", res.SymbolicatedTrace)
			}
		})
	}
}

// TestSymbolicateFallsBackWithReason refuses the line table by rewriting the
// module's Go release to one it does not read. The names come from the name
// section, and the reason is in Warnings.
func TestSymbolicateFallsBackWithReason(t *testing.T) {
	path := buildSymModule(t, "")
	trace := positionIn(t, path, 6)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The same length, whichever release built the module: go1.NN becomes go1.24.
	release := regexp.MustCompile(`go1\.[0-9]{2}`)
	if !release.Match(data) {
		t.Fatal("module names no Go release")
	}
	data = release.ReplaceAll(data, []byte("go1.24"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Symbolicate(filepath.Dir(path), config.Config{}, path, trace)
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "names" {
		t.Fatalf("mode %q, want names", res.Mode)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "go1.24") {
		t.Errorf("warnings %v, want the unsupported release named", res.Warnings)
	}
	if !strings.Contains(res.SymbolicatedTrace, "main.work") {
		t.Errorf("trace %q, want the name from the name section", res.SymbolicatedTrace)
	}
}
