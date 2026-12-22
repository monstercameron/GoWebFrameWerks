package wasmsym

import "testing"

// TestBreakpointsReachTheLine checks that every offset Breakpoints returns for
// a line is a position whose Lookup reports that line: the exact line of a
// resumed call, or one of the lines of its block.
func TestBreakpointsReachTheLine(t *testing.T) {
	goBin := requireTool(t, "go")
	for _, tc := range goldenToolchains() {
		t.Run(tc, func(t *testing.T) {
			wasm, _ := buildGo(t, goBin, tc, goldenSrc, "")
			m, err := Open(wasm)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range []int{37, 40, 45} {
				offs, err := m.Breakpoints("main.go", line)
				if err != nil {
					t.Fatalf("line %d: %v", line, err)
				}
				if len(offs) == 0 {
					t.Fatalf("line %d: no breakpoint offsets, want at least one", line)
				}
				for _, off := range offs {
					frames, err := m.LookupPC(off)
					if err != nil {
						t.Fatalf("line %d offset %#x: %v", line, off, err)
					}
					if !reachesLine(frames[0], "main.go", line) {
						t.Errorf("line %d offset %#x: got %s at %s:%d (exact %v, lines %v)", line, off, frames[0].Function, frames[0].File, frames[0].Line, frames[0].Exact, frames[0].Lines)
					}
				}
			}
		})
	}
}

// reachesLine reports whether a pause at frame f shows file:line.
func reachesLine(f Frame, file string, line int) bool {
	if f.Exact {
		return matchesFile(f.File, file) && f.Line == line
	}
	for _, p := range f.Lines {
		if matchesFile(p.File, file) && p.Line == line {
			return true
		}
	}
	return false
}
