package wasmsym

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
)

// wasmPosition matches a position as Chrome and Node print it:
// wasm-function[N]:0xOFF, with N the module's function index and OFF its byte
// offset.
var wasmPosition = regexp.MustCompile(`wasm-function\[(\d+)\]:0x([0-9a-fA-F]+)`)

// Resolve maps function index and byte offset to the Go frames at that
// position, innermost first. Unlike Lookup, the offset need not be an
// instruction start: the position is the instruction that holds it. The
// offset must lie in function index, so a trace from another build is refused.
func (m *Module) Resolve(index, offset uint32) ([]Frame, error) {
	k := sortBodies(m, offset)
	if k < 0 {
		return nil, fmt.Errorf("offset %#x is outside the code of every function", offset)
	}
	if got := m.numImports + k; got != int(index) {
		return nil, fmt.Errorf("offset %#x is in wasm function %d, not %d", offset, got, index)
	}
	return m.LookupPC(offset)
}

// FormatFrame renders the innermost frame as "pkg.Func (file.go:line)". A
// position whose line is a block's last line rather than an exact call is
// marked "block", since its line is one of several the block holds.
func FormatFrame(f Frame) string {
	s := fmt.Sprintf("%s (%s:%d", f.Function, filepath.Base(f.File), f.Line)
	if !f.Exact {
		s += " block"
	}
	return s + ")"
}

// Annotate replaces each wasm-function[N]:0xOFF position in trace with the Go
// frame it maps to, as FormatFrame renders it. A position that does not map is
// left as it is. It returns the annotated trace and how many positions mapped.
func (m *Module) Annotate(trace string) (string, int) {
	mapped := 0
	out := wasmPosition.ReplaceAllStringFunc(trace, func(tok string) string {
		sub := wasmPosition.FindStringSubmatch(tok)
		index, err1 := strconv.ParseUint(sub[1], 10, 32)
		off, err2 := strconv.ParseUint(sub[2], 16, 32)
		if err1 != nil || err2 != nil {
			return tok
		}
		frames, err := m.Resolve(uint32(index), uint32(off))
		if err != nil || len(frames) == 0 {
			return tok
		}
		mapped++
		return FormatFrame(frames[0])
	})
	return out, mapped
}

// AnnotateNames replaces each wasm-function[N]:0xOFF position with the name
// the module's name section gives function N. It is the fallback when the line
// table cannot be read. It returns the annotated trace and how many mapped.
func AnnotateNames(names map[uint32]string, trace string) (string, int) {
	mapped := 0
	out := wasmPosition.ReplaceAllStringFunc(trace, func(tok string) string {
		sub := wasmPosition.FindStringSubmatch(tok)
		index, err := strconv.ParseUint(sub[1], 10, 32)
		if err != nil {
			return tok
		}
		name, ok := names[uint32(index)]
		if !ok {
			return tok
		}
		mapped++
		return name
	})
	return out, mapped
}

// ReadNames returns the name section of a module, which the linker's -s flag
// removes. Unlike Open it does not check the Go release, so a module that Open
// refuses can still be named.
func ReadNames(data []byte) (map[uint32]string, error) {
	if len(data) < 8 || string(data[:4]) != "\x00asm" {
		return nil, fmt.Errorf("not a WebAssembly module")
	}
	m := &Module{data: data}
	r := &reader{b: data, off: 8, end: len(data)}
	for !r.done() {
		id, err := r.byte()
		if err != nil {
			return nil, err
		}
		size, err := r.u32()
		if err != nil {
			return nil, err
		}
		payload, err := r.bytes(uint64(size))
		if err != nil {
			return nil, err
		}
		if id != 0 {
			continue
		}
		sec := &reader{b: data, off: r.off - len(payload), end: r.off}
		if err := m.parseCustom(sec); err != nil {
			return nil, err
		}
	}
	return m.names, nil
}

// sortBodies returns the index in m.bodies of the body that holds offset, or
// -1. Bodies are in module order, so a binary search finds it.
func sortBodies(m *Module, offset uint32) int {
	lo, hi := 0, len(m.bodies)
	for lo < hi {
		mid := (lo + hi) / 2
		b := m.bodies[mid]
		switch {
		case int(offset) < b.start:
			hi = mid
		case int(offset) >= b.end:
			lo = mid + 1
		default:
			return mid
		}
	}
	return -1
}

// FunctionAt returns the WebAssembly function index whose code holds offset.
// It reports false when the offset is outside every function's code.
func (m *Module) FunctionAt(offset uint32) (uint32, bool) {
	k := sortBodies(m, offset)
	if k < 0 {
		return 0, false
	}
	return uint32(m.numImports + k), true
}
