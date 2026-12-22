//go:build !windows

package builder

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWasmOpt writes a wasm-opt stand-in into dir. Pass 1 (the one that passes
// --symbolmap) writes its output with transform; pass 2 copies its input. The
// script uses absolute paths, because the tests reset PATH.
func fakeWasmOpt(t *testing.T, dir, transform string) {
	t.Helper()
	head, err := exec.LookPath("head")
	if err != nil {
		t.Skip("head not found: ", err)
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("cat not found: ", err)
	}
	script := `#!/bin/sh
out=""; sym=""; in=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    --symbolmap=*) sym="${1#--symbolmap=}" ;;
    -*) ;;
    *) in="$1" ;;
  esac
  shift
done
if [ -n "$sym" ]; then
  printf '0:main\n1:helper\n' > "$sym"
  ` + transform + `
else
  ` + cat + ` "$in" > "$out"
fi
`
	script = strings.ReplaceAll(script, "head -c", head+" -c")
	if err := os.WriteFile(filepath.Join(dir, "wasm-opt"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// incompressibleWasm returns n pseudo-random bytes, which Brotli cannot shrink.
func incompressibleWasm(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b)
	return b
}

// runFakeOpt writes the raw module, puts the fake wasm-opt first on PATH, and
// runs the pipeline in mode auto.
func runFakeOpt(t *testing.T, transform string, raw []byte) (wasmOptResult, string) {
	t.Helper()
	bin := t.TempDir()
	fakeWasmOpt(t, bin, transform)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := t.TempDir()
	rawPath := filepath.Join(out, "app.raw.wasm")
	if err := os.WriteFile(rawPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := runWasmOptPipeline(context.Background(), "auto", false, rawPath, out)
	if err != nil {
		t.Fatalf("runWasmOptPipeline: %v", err)
	}
	return res, out
}

// TestWasmOptKeepsTheSmallerDownload checks both outcomes of the comparison
// against a fake wasm-opt: one whose output compresses larger and one whose
// output compresses smaller. The build must ship the smaller brotli download.
func TestWasmOptKeepsTheSmallerDownload(t *testing.T) {
	raw := incompressibleWasm(64 << 10)
	t.Run("larger output is rejected", func(t *testing.T) {
		// The fake keeps the raw bytes and appends more incompressible bytes, so
		// the raw size and the brotli size both grow.
		res, _ := runFakeOpt(t, `{ `+"cat \"$in\""+`; head -c 200000 /dev/urandom; } > "$out"`, raw)
		if !bytes.Equal(res.Bytes, raw) {
			t.Errorf("shipped %d bytes, want the raw %d bytes", len(res.Bytes), len(raw))
		}
		if res.Sym != nil {
			t.Errorf("symbol map kept for the raw module: %d bytes", len(res.Sym))
		}
		if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "shipped without wasm-opt") {
			t.Fatalf("notes = %q, want one note saying the raw module shipped", res.Notes)
		}
		if !strings.Contains(res.Notes[0], "65536 bytes raw") {
			t.Errorf("note lacks the raw size: %q", res.Notes[0])
		}
	})
	t.Run("smaller output is kept", func(t *testing.T) {
		// The fake emits zeros of the same length, which Brotli shrinks far more
		// than the raw bytes.
		res, _ := runFakeOpt(t, `head -c 65536 /dev/zero > "$out"`, raw)
		if !bytes.Equal(res.Bytes, make([]byte, len(raw))) {
			t.Errorf("did not ship the wasm-opt output (%d bytes)", len(res.Bytes))
		}
		if !bytes.Contains(res.Sym, []byte(`"main"`)) {
			t.Errorf("symbol map does not match the shipped module: %s", res.Sym)
		}
		if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "shipped wasm-opt -Oz") {
			t.Fatalf("notes = %q, want one note saying wasm-opt shipped", res.Notes)
		}
		if !strings.Contains(res.Notes[0], "without wasm-opt") || !strings.Contains(res.Notes[0], "with wasm-opt -Oz") {
			t.Errorf("note does not report both sizes: %q", res.Notes[0])
		}
	})
}

// TestWasmOptAbsentWarnsWithoutOverselling checks the no-wasm-opt path: the raw
// module ships, and the warning says the pass is optional and not a sure win.
func TestWasmOptAbsentWarnsWithoutOverselling(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	out := t.TempDir()
	raw := incompressibleWasm(4096)
	rawPath := filepath.Join(out, "app.raw.wasm")
	if err := os.WriteFile(rawPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := runWasmOptPipeline(context.Background(), "auto", false, rawPath, out)
	if err != nil {
		t.Fatalf("runWasmOptPipeline: %v", err)
	}
	if !bytes.Equal(res.Bytes, raw) {
		t.Errorf("shipped %d bytes, want the raw %d bytes", len(res.Bytes), len(raw))
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "not found in PATH") {
		t.Fatalf("warnings = %q, want the not-found warning", res.Warnings)
	}
	if !strings.Contains(res.Warnings[0], "does not always shrink the brotli download") {
		t.Errorf("warning overstates wasm-opt: %q", res.Warnings[0])
	}
	if _, err := runWasmOptPipelineMode(t, "on", rawPath, out); err == nil {
		t.Error(`mode "on" without wasm-opt returned no error`)
	}
}

func runWasmOptPipelineMode(t *testing.T, mode, rawPath, out string) (wasmOptResult, error) {
	t.Helper()
	return runWasmOptPipeline(context.Background(), mode, false, rawPath, out)
}
