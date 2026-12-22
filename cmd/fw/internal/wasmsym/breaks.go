package wasmsym

import (
	"fmt"
	"strings"
)

// Breakpoints returns the module byte offsets at which a pause reports Go
// source position file:line. The file matches by its trailing path elements,
// so "ui/app.go" matches "/work/app/ui/app.go".
//
// Each block of a function holds one offset: its first instruction, where
// Lookup reports the block's source lines. A call that resumes at the line
// is its own offset, since its position is exact. Only functions whose entry
// lies in the file are scanned, so a line that exists only as inlined code in
// another file is not found. The result is in module order, and an empty
// result means the line has no code.
func (m *Module) Breakpoints(file string, line int) ([]uint32, error) {
	if line <= 0 {
		return nil, fmt.Errorf("line %d is not a Go source line", line)
	}
	var out []uint32
	for k := range m.bodies {
		fi, ok := m.pcl.funcIndex(uint32(funcValueOffset + k))
		if !ok {
			continue
		}
		fn, err := m.pcl.function(fi)
		if err != nil {
			continue
		}
		entryFile, _, err := m.position(fn, 0)
		if err != nil || !matchesFile(entryFile, file) {
			continue
		}
		cb, err := m.body(k, fn)
		if err != nil {
			continue
		}
		index := uint32(m.numImports + k)
		seen := int32(-2)
		for i, in := range cb.instrs {
			first := in.seg != seen
			seen = in.seg
			if !first && !isResumedCall(cb.instrs, i) {
				continue
			}
			frames, err := m.frames(index, fn, cb, i)
			if err != nil || len(frames) == 0 {
				continue
			}
			if frames[0].Exact {
				if matchesFile(frames[0].File, file) && frames[0].Line == line {
					out = append(out, in.off)
				}
				continue
			}
			for _, p := range frames[0].Lines {
				if matchesFile(p.File, file) && p.Line == line {
					out = append(out, in.off)
					break
				}
			}
		}
	}
	return out, nil
}

// MatchFile reports whether the Go file path p ends in the path element
// sequence want, such as "ui/app.go".
func MatchFile(p, want string) bool { return matchesFile(p, want) }

// matchesFile reports whether the Go file path p ends in the path element
// sequence want, such as "ui/app.go".
func matchesFile(p, want string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	want = strings.Trim(strings.ReplaceAll(want, "\\", "/"), "/")
	return want != "" && (p == want || strings.HasSuffix(p, "/"+want))
}
