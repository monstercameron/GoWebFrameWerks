//go:build !js || !wasm

package builder

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// wasmProbeSource is the smallest js/wasm main package that still links the Go
// runtime, so the custom sections written by the linker are the real ones.
const wasmProbeSource = `package main

func main() {
	println("wasm probe")
}
`

// wasmSection is one section of a WebAssembly module. Name is set only for
// custom sections (id 0), where it holds the section's name.
type wasmSection struct {
	ID      byte
	Name    string
	Payload []byte
}

// TestWasmCustomSectionsMatchDebugDocs builds a js/wasm probe through the same
// argument list `fw build --profile dev` uses, with and without the
// --fast-no-dwarf flag (-ldflags=-w), and checks the custom sections the Go
// linker writes. docs/14-devtools-and-debugging.md and
// docs/18-troubleshooting.md say standard Go writes no DWARF for js/wasm and that
// Chrome can show Go function names from the name section. If a future Go
// release starts writing .debug_* sections, this test fails: the Chrome DWARF
// claims in those docs must be revisited before the test is changed.
//
// The probe also pins what -w does on js/wasm: on Go 1.27 it leaves the name
// section in place, so --fast-no-dwarf does not strip Go function names.
func TestWasmCustomSectionsMatchDebugDocs(t *testing.T) {
	if testing.Short() {
		t.Skip("builds js/wasm probes; skipped under -short")
	}

	cases := []struct {
		name        string
		fastNoDwarf bool
	}{
		{name: "dev build", fastNoDwarf: false},
		{name: "fast-no-dwarf (-ldflags=-w)", fastNoDwarf: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sections, err := parseWasmSections(buildWasmProbe(t, tc.fastNoDwarf))
			if err != nil {
				t.Fatalf("parse probe wasm: %v", err)
			}

			var names []string
			var nameSection *wasmSection
			for i := range sections {
				s := &sections[i]
				if s.ID != 0 {
					continue
				}
				names = append(names, s.Name)
				if bytes.HasPrefix([]byte(s.Name), []byte(".debug_")) {
					t.Fatalf("got custom section %q, want no .debug_* sections: Go now writes DWARF for js/wasm; "+
						"the Chrome DWARF claims in docs/14-devtools-and-debugging.md and docs/18-troubleshooting.md must be revisited", s.Name)
				}
				if s.Name == "name" {
					nameSection = s
				}
			}
			t.Logf("custom sections: %q", names)

			if nameSection == nil {
				t.Fatalf("got no name section, want one: Chrome would show Wasm frames without Go function names")
			}
			if !bytes.Contains(nameSection.Payload, []byte("main.main")) {
				t.Fatalf("name section does not contain main.main: Chrome would not show Go function names in Wasm frames")
			}
		})
	}
}

// buildWasmProbe compiles wasmProbeSource into a fresh temp module and returns
// the wasm bytes. The flags come from clientWasmBuildArgs, so the probe tracks the
// real dev build rather than a hand-written copy of it.
func buildWasmProbe(t *testing.T, fastNoDwarf bool) []byte {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go toolchain not found in PATH: %v", err)
	}

	dir := t.TempDir()
	mustWriteProbeFile(t, filepath.Join(dir, "go.mod"), "module wasmprobe\n\ngo 1.25.0\n")
	mustWriteProbeFile(t, filepath.Join(dir, "main.go"), wasmProbeSource)
	outWasm := filepath.Join(dir, "probe.wasm")

	args := clientWasmBuildArgs(BuildOptions{Profile: ProfileDev, FastNoDwarf: fastNoDwarf}, outWasm, ".")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %v (fastNoDwarf=%v): %v\n%s", args, fastNoDwarf, err, output)
	}
	b, err := os.ReadFile(outWasm)
	if err != nil {
		t.Fatalf("read probe wasm: %v", err)
	}
	return b
}

func mustWriteProbeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// parseWasmSections splits a WebAssembly binary into its top-level sections.
// Only the module header and the section framing (id byte, LEB128 size) are
// decoded; custom section names are read from the start of their payload.
func parseWasmSections(b []byte) ([]wasmSection, error) {
	if len(b) < 8 || !bytes.Equal(b[:4], []byte{0x00, 'a', 's', 'm'}) {
		return nil, errors.New("missing wasm magic header")
	}
	var out []wasmSection
	pos := 8
	for pos < len(b) {
		id := b[pos]
		pos++
		size, n, err := readULEB32(b[pos:])
		if err != nil {
			return nil, fmt.Errorf("section %d size at offset %d: %w", id, pos, err)
		}
		pos += n
		end := pos + int(size)
		if end < pos || end > len(b) {
			return nil, fmt.Errorf("section %d at offset %d overruns the module", id, pos)
		}
		sec := wasmSection{ID: id, Payload: b[pos:end]}
		if id == 0 {
			nameLen, m, err := readULEB32(sec.Payload)
			if err != nil {
				return nil, fmt.Errorf("custom section name length: %w", err)
			}
			start := m + int(nameLen)
			if start < m || start > len(sec.Payload) {
				return nil, errors.New("custom section name overruns its payload")
			}
			sec.Name = string(sec.Payload[m:start])
		}
		out = append(out, sec)
		pos = end
	}
	return out, nil
}

// readULEB32 decodes an unsigned LEB128 value of at most 32 bits and returns the
// value and the number of bytes consumed.
func readULEB32(b []byte) (uint32, int, error) {
	var value uint32
	for i := 0; i < len(b) && i < 5; i++ {
		value |= uint32(b[i]&0x7f) << (7 * uint(i))
		if b[i]&0x80 == 0 {
			return value, i + 1, nil
		}
	}
	return 0, 0, errors.New("truncated or oversized LEB128 value")
}
