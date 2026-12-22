// Package wasmsym maps positions in a Go js/wasm module back to Go source. It
// reads the module's custom sections, the Go pclntab in its data segments and
// its function bodies, so a Wasm function index and byte offset, as Chrome
// reports them in a stack trace, become a Go function, file and line.
//
// A position is exact only at a call that Go resumes from: the return address
// of such a call names the call's own PC. Every other position is known to a
// block of straight-line code (the segment between two resume points), and
// Frame.Lines lists the lines of that block.
//
// The package reads the layout of Go 1.25 through 1.28 only. A module built by
// another release is refused with an error that names its version.
package wasmsym

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// supportedMinor and supportedMaxMinor bound the Go minor releases whose
// pclntab and Wasm PC encoding this package reads. Each was checked against
// a built module in the tests: see TestGoldenMappingAcrossToolchains.
const (
	supportedMinor    = 25
	supportedMaxMinor = 27
)

// Module is a parsed Go js/wasm module. It is read-only after Open, except
// for the lazily decoded function bodies.
type Module struct {
	data       []byte
	version    string
	numImports int
	bodies     []span
	names      map[uint32]string
	pcl        *pclntab
	code       map[int]*codeBody
}

// span is a byte range of the module.
type span struct{ start, end int }

// codeBody is a decoded function body with its segment PC ranges.
type codeBody struct {
	*body
	firstPC []uint32 // firstPC[seg] is the lowest block of segment seg
	lastPC  []uint32 // lastPC[seg] is the highest block of segment seg
}

// Frame is one Go frame at a WebAssembly position.
type Frame struct {
	// Function is the Go name of the function, such as main.work. For an
	// inlined call it is the inlined function's name.
	Function string
	// File and Line are the Go source position of this frame.
	File string
	Line int
	// PC is the Go PC of the frame: the function's wasm PC_F shifted left 16
	// bits, OR'd with the block index.
	PC uint64
	// Exact reports that the position is a call that Go resumes from, so the
	// innermost frame's File and Line are the call's own line. For an inexact
	// position File and Line are those of the block's last block, and Lines
	// is set on the innermost frame.
	Exact bool
	// Lines lists every distinct source position of the block that holds an
	// inexact position, on the innermost frame only. Inlined blocks list their
	// physical positions, so Lines does not expand inlined frames.
	Lines []Position
	// Prologue reports that the position is before the function's dispatch:
	// the entry of a call, or of a resume, where no block has been chosen yet.
	Prologue bool
}

// Position is a Go source file and line.
type Position struct {
	File string
	Line int
}

// Open parses a Go js/wasm module. It checks every length and offset against
// the input and refuses an unknown layout. It does not decode function bodies:
// Lookup does that on demand.
func Open(data []byte) (*Module, error) {
	if len(data) < 8 || !bytes.Equal(data[:8], []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
		return nil, errors.New("not a WebAssembly 1.0 module")
	}
	m := &Module{data: data, code: make(map[int]*codeBody)}
	var segs []segment
	var funcs int
	var sawData bool
	r := &reader{b: data, off: 8, end: len(data)}
	for !r.done() {
		id, err := r.byte()
		if err != nil {
			return nil, err
		}
		size, err := r.u32()
		if err != nil {
			return nil, fmt.Errorf("section %d: %w", id, err)
		}
		payload, err := r.bytes(uint64(size))
		if err != nil {
			return nil, fmt.Errorf("section %d: %w", id, err)
		}
		start := r.off - len(payload)
		sec := &reader{b: data, off: start, end: r.off}
		switch id {
		case 0:
			if err := m.parseCustom(sec); err != nil {
				return nil, err
			}
		case 1, 4, 5, 6, 7, 8, 9, 12:
			// Types, tables, memories, globals, exports, start, elements and the
			// data count are not needed to map a position.
		case 2:
			if err := m.parseImports(sec); err != nil {
				return nil, err
			}
		case 3:
			n, err := sec.count()
			if err != nil {
				return nil, fmt.Errorf("function section: %w", err)
			}
			funcs = n
		case 10:
			if err := m.parseCode(sec); err != nil {
				return nil, err
			}
		case 11:
			s, err := parseDataSection(sec)
			if err != nil {
				return nil, err
			}
			segs, sawData = s, true
		default:
			return nil, fmt.Errorf("unknown section id %d", id)
		}
	}
	if len(m.bodies) != funcs {
		return nil, fmt.Errorf("the function section declares %d functions but the code section has %d bodies", funcs, len(m.bodies))
	}
	if !sawData {
		return nil, errors.New("the module has no data section, so it has no pclntab")
	}
	minor, err := checkVersion(m.version)
	if err != nil {
		return nil, err
	}
	img, err := buildImage(segs)
	if err != nil {
		return nil, err
	}
	m.pcl, err = findPclntab(img, gofuncOffset[minor])
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Version returns the Go release that built the module, such as go1.27.5.
func (m *Module) Version() string { return m.version }

// WasmName returns the name section's name of wasm function index, if the
// module has a name section (the linker's -s flag removes it).
func (m *Module) WasmName(index uint32) (string, bool) {
	name, ok := m.names[index]
	return name, ok
}

// parseCustom reads the producers section, for the Go version, and the name
// section, for wasm function names. Other custom sections are ignored.
func (m *Module) parseCustom(r *reader) error {
	name, err := r.name(1 << 10)
	if err != nil {
		return fmt.Errorf("custom section: %w", err)
	}
	switch name {
	case "producers":
		return m.parseProducers(r)
	case "name":
		return m.parseNames(r)
	}
	return nil
}

// parseProducers reads the language field, which names the Go release.
func (m *Module) parseProducers(r *reader) error {
	nfields, err := r.count()
	if err != nil {
		return fmt.Errorf("producers: %w", err)
	}
	for i := 0; i < nfields; i++ {
		field, err := r.name(1 << 10)
		if err != nil {
			return fmt.Errorf("producers: %w", err)
		}
		nvals, err := r.count()
		if err != nil {
			return fmt.Errorf("producers: %w", err)
		}
		for j := 0; j < nvals; j++ {
			val, err := r.name(1 << 10)
			if err != nil {
				return fmt.Errorf("producers: %w", err)
			}
			ver, err := r.name(1 << 10)
			if err != nil {
				return fmt.Errorf("producers: %w", err)
			}
			if field == "language" && val == "Go" {
				m.version = ver
			}
		}
	}
	return nil
}

// parseNames reads the function names of the name section. Other subsections
// are skipped.
func (m *Module) parseNames(r *reader) error {
	for !r.done() {
		id, err := r.byte()
		if err != nil {
			return fmt.Errorf("name section: %w", err)
		}
		size, err := r.u32()
		if err != nil {
			return fmt.Errorf("name section: %w", err)
		}
		payload, err := r.bytes(uint64(size))
		if err != nil {
			return fmt.Errorf("name section: %w", err)
		}
		if id != 1 {
			continue
		}
		sub := &reader{b: r.b, off: r.off - len(payload), end: r.off}
		n, err := sub.count()
		if err != nil {
			return fmt.Errorf("function names: %w", err)
		}
		m.names = make(map[uint32]string, n)
		for i := 0; i < n; i++ {
			idx, err := sub.u32()
			if err != nil {
				return fmt.Errorf("function names: %w", err)
			}
			nm, err := sub.name(1 << 16)
			if err != nil {
				return fmt.Errorf("function names: %w", err)
			}
			m.names[idx] = nm
		}
	}
	return nil
}

// parseImports counts the imported functions, which come first in the
// function index space. Other import kinds are skipped by their descriptors.
func (m *Module) parseImports(r *reader) error {
	n, err := r.count()
	if err != nil {
		return fmt.Errorf("import section: %w", err)
	}
	for i := 0; i < n; i++ {
		if _, err := r.name(1 << 16); err != nil {
			return fmt.Errorf("import %d: %w", i, err)
		}
		if _, err := r.name(1 << 16); err != nil {
			return fmt.Errorf("import %d: %w", i, err)
		}
		kind, err := r.byte()
		if err != nil {
			return fmt.Errorf("import %d: %w", i, err)
		}
		switch kind {
		case 0: // function: type index
			if _, err := r.u32(); err != nil {
				return fmt.Errorf("import %d: %w", i, err)
			}
			m.numImports++
		case 1: // table: element type, limits
			if _, err := r.byte(); err != nil {
				return fmt.Errorf("import %d: %w", i, err)
			}
			if err := skipLimits(r); err != nil {
				return fmt.Errorf("import %d: %w", i, err)
			}
		case 2: // memory: limits
			if err := skipLimits(r); err != nil {
				return fmt.Errorf("import %d: %w", i, err)
			}
		case 3: // global: value type, mutability
			if _, err := r.bytes(2); err != nil {
				return fmt.Errorf("import %d: %w", i, err)
			}
		default:
			return fmt.Errorf("import %d: unknown kind %d", i, kind)
		}
	}
	return nil
}

// skipLimits skips a resizable limits descriptor.
func skipLimits(r *reader) error {
	flag, err := r.byte()
	if err != nil {
		return err
	}
	if flag > 1 {
		return fmt.Errorf("limits flag %d", flag)
	}
	if _, err := r.u32(); err != nil {
		return err
	}
	if flag == 1 {
		if _, err := r.u32(); err != nil {
			return err
		}
	}
	return nil
}

// parseCode records where each function body lies in the module.
func (m *Module) parseCode(r *reader) error {
	n, err := r.count()
	if err != nil {
		return fmt.Errorf("code section: %w", err)
	}
	m.bodies = make([]span, 0, n)
	for i := 0; i < n; i++ {
		size, err := r.u32()
		if err != nil {
			return fmt.Errorf("code body %d: %w", i, err)
		}
		if _, err := r.bytes(uint64(size)); err != nil {
			return fmt.Errorf("code body %d: %w", i, err)
		}
		m.bodies = append(m.bodies, span{start: r.off - int(size), end: r.off})
	}
	return nil
}

// gofuncOffset is the offset of the gofunc field in runtime.moduledata, by Go
// minor release. The field moved when the runtime gained the coverage
// counters; the release is read from the producers section to pick it.
var gofuncOffset = map[int]uint64{25: 320, 26: 320, 27: 344}

// checkVersion refuses a Go release whose layout this package does not read,
// and returns its minor release number.
func checkVersion(v string) (int, error) {
	if v == "" {
		return 0, errors.New("the producers section names no Go release, so the pclntab layout is unknown")
	}
	rest, ok := strings.CutPrefix(v, "go1.")
	if !ok {
		return 0, fmt.Errorf("Go release %q is not a go1.x release wasmsym reads", v)
	}
	minor := rest
	if i := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		minor = rest[:i]
	}
	n, err := strconv.Atoi(minor)
	if err != nil || n < supportedMinor || n > supportedMaxMinor {
		return 0, fmt.Errorf("Go release %s is not supported: wasmsym reads go1.%d to go1.%d", v, supportedMinor, supportedMaxMinor)
	}
	return n, nil
}

// Lookup maps a WebAssembly function index and a byte offset in the module
// (the position Chrome reports as wasm-function[index]:0xoffset) to the Go
// frames at that position, innermost first. Inlined calls give one frame per
// logical call, as runtime.CallersFrames does. The offset must be the start
// of an instruction.
func (m *Module) Lookup(index, offset uint32) ([]Frame, error) {
	fn, cb, err := m.resolve(index)
	if err != nil {
		return nil, err
	}
	i := sort.Search(len(cb.instrs), func(i int) bool { return cb.instrs[i].off >= offset })
	if i == len(cb.instrs) || cb.instrs[i].off != offset {
		return nil, fmt.Errorf("offset %#x of wasm function %d is not an instruction start", offset, index)
	}
	return m.frames(index, fn, cb, i)
}

// LookupPC maps a byte offset inside a function body, such as the position a
// CPU profile reports, to the frames of the instruction that holds it. The
// offset need not be an instruction start.
func (m *Module) LookupPC(offset uint32) ([]Frame, error) {
	k := sort.Search(len(m.bodies), func(i int) bool { return m.bodies[i].end > int(offset) })
	if k == len(m.bodies) || m.bodies[k].start > int(offset) {
		return nil, fmt.Errorf("offset %#x is outside the code of every function", offset)
	}
	index := uint32(m.numImports + k)
	fn, cb, err := m.resolve(index)
	if err != nil {
		return nil, err
	}
	i := sort.Search(len(cb.instrs), func(i int) bool { return cb.instrs[i].off > offset }) - 1
	if i < 0 {
		// The offset is in the body's header, before its first instruction.
		// A CPU profile reports a function's start this way, with no
		// instruction, so the position is the function's entry, PC_B 0.
		frames, err := m.logicalFrames(fn, 0)
		if err != nil {
			return nil, err
		}
		lines, err := m.blockLines(fn, 0, 0)
		if err != nil {
			return nil, err
		}
		frames[0].Lines = lines
		frames[0].Prologue = true
		return frames, nil
	}
	return m.frames(index, fn, cb, i)
}

// resolve returns the Go function and decoded body of a WebAssembly function.
func (m *Module) resolve(index uint32) (goFunc, *codeBody, error) {
	if int(index) < m.numImports {
		return goFunc{}, nil, fmt.Errorf("wasm function %d is an import, not Go code", index)
	}
	k := int(index) - m.numImports
	if k >= len(m.bodies) {
		return goFunc{}, nil, fmt.Errorf("wasm function %d is outside the module's %d functions", index, m.numImports+len(m.bodies))
	}
	fi, ok := m.pcl.funcIndex(uint32(funcValueOffset + k))
	if !ok {
		return goFunc{}, nil, fmt.Errorf("wasm function %d is not in the Go function table", index)
	}
	fn, err := m.pcl.function(fi)
	if err != nil {
		return goFunc{}, nil, err
	}
	cb, err := m.body(k, fn)
	if err != nil {
		return goFunc{}, nil, fmt.Errorf("function %s: %w", fn.name, err)
	}
	return fn, cb, nil
}

// frames returns the frames of instruction i of a decoded body.
func (m *Module) frames(index uint32, fn goFunc, cb *codeBody, i int) ([]Frame, error) {
	seg := cb.instrs[i].seg
	if seg < 0 {
		// Before the dispatch (the prologue and the br_table itself) no resume
		// point has been passed, so the position is the function's entry, PC_B 0.
		frames, err := m.logicalFrames(fn, 0)
		if err != nil {
			return nil, err
		}
		lines, err := m.blockLines(fn, 0, 0)
		if err != nil {
			return nil, err
		}
		frames[0].Lines = lines
		frames[0].Prologue = true
		return frames, nil
	}
	if isResumedCall(cb.instrs, i) {
		frames, err := m.logicalFrames(fn, cb.lastPC[seg])
		for j := range frames {
			frames[j].Exact = true
		}
		return frames, err
	}
	if int(seg) >= len(cb.lastPC) {
		return nil, fmt.Errorf("offset %#x of wasm function %d has no segment", cb.instrs[i].off, index)
	}
	rep := cb.lastPC[seg]
	frames, err := m.logicalFrames(fn, rep)
	if err != nil {
		return nil, err
	}
	lines, err := m.blockLines(fn, cb.firstPC[seg], cb.lastPC[seg])
	if err != nil {
		return nil, err
	}
	frames[0].Lines = lines
	return frames, nil
}

// isResumedCall reports whether instrs[i] is a call whose return address is a
// resume point. Go emits the call, some instructions that restore the stack
// pointer, the br_if that checks for an unwind, and then the end that starts
// the next segment. No other control instruction may come in between, so the
// pattern cannot match a call whose return goes elsewhere.
func isResumedCall(instrs []instr, i int) bool {
	if instrs[i].op != 0x10 && instrs[i].op != 0x11 {
		return false
	}
	const window = 8
	for j := i + 1; j < len(instrs) && j <= i+window; j++ {
		in := instrs[j]
		switch {
		case in.op == 0x0d:
			return j+1 < len(instrs) && instrs[j+1].resume
		case in.resume:
			return false
		case in.op == 0x10 || in.op == 0x11 || in.op == 0x0c || in.op == 0x0e || in.op == 0x0f ||
			in.op == 0x02 || in.op == 0x03 || in.op == 0x04 || in.op == 0x0b:
			return false
		}
	}
	return false
}

// position returns the file and line of block pc of fn.
func (m *Module) position(fn goFunc, pc uint32) (string, int, error) {
	fileno, err := m.pcl.pcValue(fn.pcfile, pc)
	if err != nil {
		return "", 0, err
	}
	line, err := m.pcl.pcValue(fn.pcln, pc)
	if err != nil {
		return "", 0, err
	}
	file, err := m.pcl.file(fn, fileno)
	if err != nil {
		return "", 0, err
	}
	return file, int(line), nil
}

// blockLines returns the distinct positions of blocks lo to hi of fn.
func (m *Module) blockLines(fn goFunc, lo, hi uint32) ([]Position, error) {
	var out []Position
	seen := make(map[Position]bool)
	for pc := lo; pc <= hi; pc++ {
		file, line, err := m.position(fn, pc)
		if err != nil {
			return nil, err
		}
		p := Position{File: file, Line: line}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// body decodes function k, whose _func record is fn, once and derives its
// segment PC ranges.
func (m *Module) body(k int, fn goFunc) (*codeBody, error) {
	if cb, ok := m.code[k]; ok {
		return cb, nil
	}
	sp := m.bodies[k]
	b, err := decodeBody(m.data, sp.start, sp.end)
	if err != nil {
		return nil, err
	}
	cb := &codeBody{body: b}
	steps, err := m.pcl.decodeSteps(fn.pcln)
	if err != nil {
		return nil, fmt.Errorf("function %s: %w", fn.name, err)
	}
	// end is one past the function's last block: the table's final PC.
	var end uint32
	if len(steps) > 0 {
		end = steps[len(steps)-1].pc
	}
	if end == 0 {
		return nil, fmt.Errorf("function %s: its pc-value table covers no blocks", fn.name)
	}
	if !b.dispatched {
		// Without a dispatch the function is one segment of every block.
		cb.firstPC, cb.lastPC = []uint32{0}, []uint32{end - 1}
		for i := range cb.instrs {
			cb.instrs[i].seg = 0
		}
		m.code[k] = cb
		return cb, nil
	}
	// Segments 0..N-1 each end at a resume point, the last block labelled k;
	// segment N, the default, runs from the first unlabelled block to the end.
	nseg := int(b.dflt) + 1
	for _, in := range b.instrs {
		if int(in.seg) >= nseg {
			return nil, fmt.Errorf("function %s: instruction segment %d is past the default %d", fn.name, in.seg, b.dflt)
		}
	}
	cb.firstPC = make([]uint32, nseg)
	cb.lastPC = make([]uint32, nseg)
	seen := make([]bool, nseg)
	for pc, seg := range b.labels {
		if seg < 0 || int(seg) >= nseg {
			return nil, fmt.Errorf("function %s: block %d has segment %d outside the %d segments", fn.name, pc, seg, nseg)
		}
		if !seen[seg] {
			seen[seg] = true
			cb.firstPC[seg] = uint32(pc)
		}
		cb.lastPC[seg] = uint32(pc)
	}
	for seg := 0; seg < nseg-1; seg++ {
		if !seen[seg] {
			return nil, fmt.Errorf("function %s: segment %d holds no block", fn.name, seg)
		}
	}
	cb.firstPC[nseg-1] = uint32(len(b.labels))
	cb.lastPC[nseg-1] = end - 1
	m.code[k] = cb
	return cb, nil
}
