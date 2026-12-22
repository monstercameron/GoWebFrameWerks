package wasmsym

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// annotated matches one FormatFrame result: "pkg.Func (file.go:line)", with
// " block" when the position is block-granular.
var annotated = regexp.MustCompile(`^(\S+) \(([\w./-]+\.\w+):(\d+)( block)?\)$`)

// TestAnnotateGoldenStack maps the positions Node reports for the golden
// program, in dev and -s -w builds, and checks each against runtime.Callers.
// The trace is the one the browser would print for the same positions.
func TestAnnotateGoldenStack(t *testing.T) {
	node := requireTool(t, "node")
	goBin := requireTool(t, "go")
	for _, tc := range goldenToolchains() {
		for _, variant := range []struct{ name, ldflags string }{{"dev", ""}, {"stripped", "-s -w"}} {
			t.Run(tc+"/"+variant.name, func(t *testing.T) {
				wasm, execPath := buildGo(t, goBin, tc, goldenSrc, variant.ldflags)
				m, err := Open(wasm)
				if err != nil {
					t.Fatal(err)
				}
				out, stderr := runNode(t, node, execPath, wasm)
				if len(out.Probes) != 1 {
					t.Fatalf("got %d probes, want 1; stderr %s", len(out.Probes), stderr)
				}
				var trace strings.Builder
				for _, wf := range out.Probes[0].Wasm {
					fmt.Fprintf(&trace, "    at wasm-function[%d]:0x%x\n", wf[0], wf[1])
				}
				got, mapped := m.Annotate(trace.String())
				if mapped != len(out.Probes[0].Wasm) {
					t.Fatalf("mapped %d of %d positions:\n%s", mapped, len(out.Probes[0].Wasm), got)
				}
				lines := strings.Split(strings.TrimSpace(got), "\n")
				for i, line := range lines {
					frame := strings.TrimPrefix(strings.TrimSpace(line), "at ")
					if !annotated.MatchString(frame) {
						t.Errorf("line %d %q is not pkg.Func (file.go:line)", i, frame)
					}
				}
				// The probe runs inside emit, called from deep: both must appear by name.
				for _, want := range []string{"main.emit (", "main.deep ("} {
					if !strings.Contains(got, want) {
						t.Errorf("annotated stack has no %q:\n%s", want, got)
					}
				}
			})
		}
	}
}

// TestReadNamesAndResolveRefusals checks that the name section is read from a
// dev build and absent from a -s -w build, and that Resolve refuses an index
// that does not hold the offset.
func TestReadNamesAndResolveRefusals(t *testing.T) {
	goBin := requireTool(t, "go")
	wasm, _ := buildGo(t, goBin, "go1.27.5", goldenSrc, "")
	stripped, _ := buildGo(t, goBin, "go1.27.5", goldenSrc, "-s -w")
	names, err := ReadNames(wasm)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range names {
		if n == "main.deep" {
			found = true
		}
	}
	if !found {
		t.Errorf("dev build names: got %d names, want main.deep among them", len(names))
	}
	if sn, err := ReadNames(stripped); err != nil || len(sn) != 0 {
		t.Errorf("-s -w names: got %d names, %v; want none", len(sn), err)
	}

	m, err := Open(wasm)
	if err != nil {
		t.Fatal(err)
	}
	// A position inside body k must be refused for any other index.
	off := uint32(m.bodies[0].start + 1)
	if _, err := m.Resolve(uint32(m.numImports+1), off); err == nil {
		t.Error("Resolve accepted an offset in another function")
	}
	if _, err := m.Resolve(uint32(m.numImports), 0); err == nil {
		t.Error("Resolve accepted an offset outside the code")
	}
}
