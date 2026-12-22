package wasmsym

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

// funcValueOffset is added to the Go function number to form a Go function's
// wasm PC_F, so that a PC never collides with a heap address (cmd/link
// assigns PC_F = funcValueOffset + k).
const funcValueOffset = 0x1000

// pclnMagic is the pclntab magic of Go 1.20 and later, the only header
// layout this package reads. The older magics are reported as unsupported.
const pclnMagic = 0xfffffff1

// olderPclnMagics are the magics of Go releases before 1.20, mapped to a
// description for the error message.
var olderPclnMagics = map[uint32]string{
	0xfffffffb: "Go 1.2 to 1.15",
	0xfffffffa: "Go 1.16 to 1.17",
	0xfffffff0: "Go 1.18 to 1.19",
}

// funcEntry is one entry of the functab: the function's PC_F and the offset
// of its _func record from the functab.
type funcEntry struct {
	entry uint32
	off   uint32
}

// pclntab reads a Go pclntab laid out by Go 1.20 or later. Offsets in the
// header and in the tables are relative to the header, which is b[0].
type pclntab struct {
	img         []byte // the linear-memory image, which holds the funcdata
	gofunc      uint64 // address of the funcdata block (moduledata.gofunc)
	b           []byte // the pclntab, from its header to the end of the image
	quantum     uint64 // PC quantum: 1 for WebAssembly
	nfunctab    uint64
	funcnametab uint64
	cutab       uint64
	filetab     uint64
	pctab       uint64
	functab     uint64 // also the base of the _func records
	funcs       []funcEntry
	steps       map[uint32][]pcStep // decoded pc-value tables, by offset
}

// pcStep is one entry of a pc-value table: val applies up to the next pc.
type pcStep struct {
	pc  uint32
	val int32
}

// findPclntab locates the pclntab in the linear-memory image. A candidate is
// the header magic followed by two zero bytes, the quantum and the pointer
// size of a WebAssembly build. Exactly one candidate must be a well-formed
// Go 1.20+ header. gofuncOff is the offset of the gofunc field in the
// module's runtime.moduledata for the Go release that built the module.
func findPclntab(img []byte, gofuncOff uint64) (*pclntab, error) {
	var found []*pclntab
	var olderLayout string
	for magic, desc := range olderPclnMagics {
		if idx := bytes.Index(img, header(magic)); idx >= 0 {
			olderLayout = desc
		}
	}
	for start := 0; ; {
		i := bytes.Index(img[start:], header(pclnMagic))
		if i < 0 {
			break
		}
		h := start + i
		if p, err := parsePclntab(img[h:]); err == nil {
			found = append(found, p)
		}
		start = h + 1
	}
	switch {
	case len(found) == 1:
		p := found[0]
		p.img = img
		gofunc, err := findGofunc(img, uint64(len(img)-len(p.b)), p.funcnametab, gofuncOff)
		if err != nil {
			return nil, err
		}
		p.gofunc = gofunc
		return p, nil
	case len(found) > 1:
		return nil, fmt.Errorf("%d well-formed pclntab headers found; the module is ambiguous", len(found))
	case olderLayout != "":
		return nil, fmt.Errorf("the module has a %s pclntab layout, which wasmsym does not read (go1.20 and later only)", olderLayout)
	}
	return nil, errors.New("no Go pclntab found: the module is not a Go js/wasm binary, or its pclntab is malformed")
}

// findGofunc finds runtime.moduledata in the image and returns its gofunc
// field. The moduledata starts with a pointer to the pclntab header at h, and
// its second field is the funcnametab slice, whose pointer is h + funcnametab.
// Only one moduledata may match.
func findGofunc(img []byte, h, funcnametab, gofuncOff uint64) (uint64, error) {
	var found []uint64
	for p := uint64(0); p+8 <= uint64(len(img)); p += 8 {
		if binary.LittleEndian.Uint64(img[p:]) != h {
			continue
		}
		if p+8+8 > uint64(len(img)) || binary.LittleEndian.Uint64(img[p+8:]) != h+funcnametab {
			continue
		}
		if p+gofuncOff+8 > uint64(len(img)) {
			continue
		}
		found = append(found, p)
	}
	if len(found) != 1 {
		return 0, fmt.Errorf("found %d runtime.moduledata candidates, want 1; the funcdata cannot be located", len(found))
	}
	gofunc := binary.LittleEndian.Uint64(img[found[0]+gofuncOff:])
	if gofunc >= uint64(len(img)) {
		return 0, fmt.Errorf("moduledata gofunc %#x lies outside the image", gofunc)
	}
	return gofunc, nil
}

// header is the first bytes of a pclntab for magic on a WebAssembly build.
func header(magic uint32) []byte {
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:], magic)
	h[6] = 1 // PC quantum of WebAssembly
	h[7] = 8 // pointer size of WebAssembly
	return h[:]
}

// parsePclntab reads the header at b[0] and checks every table it points to
// against the image, so a candidate that is not a pclntab is rejected here.
func parsePclntab(b []byte) (*pclntab, error) {
	if len(b) < 72 || !bytes.Equal(b[:8], header(pclnMagic)) {
		return nil, errors.New("not a pclntab header")
	}
	word := func(i int) uint64 { return binary.LittleEndian.Uint64(b[8+8*i:]) }
	p := &pclntab{
		b:           b,
		quantum:     1,
		nfunctab:    word(0),
		funcnametab: word(3),
		cutab:       word(4),
		filetab:     word(5),
		pctab:       word(6),
		functab:     word(7),
		steps:       make(map[uint32][]pcStep),
	}
	n := uint64(len(b))
	if p.nfunctab == 0 || p.nfunctab > n/8 {
		return nil, fmt.Errorf("function count %d does not fit the pclntab", p.nfunctab)
	}
	if p.funcnametab >= n || p.cutab >= n || p.filetab >= n || p.pctab >= n {
		return nil, errors.New("a pclntab table offset lies outside the pclntab")
	}
	if p.functab > n || (p.nfunctab+1)*8 > n-p.functab {
		return nil, errors.New("the functab lies outside the pclntab")
	}
	p.funcs = make([]funcEntry, 0, p.nfunctab)
	prev := int64(-1)
	for i := uint64(0); i <= p.nfunctab; i++ {
		at := p.functab + 8*i
		e := binary.LittleEndian.Uint32(b[at:])
		if int64(e) <= prev {
			return nil, errors.New("functab entries are not sorted by PC")
		}
		prev = int64(e)
		if i < p.nfunctab {
			p.funcs = append(p.funcs, funcEntry{entry: e, off: binary.LittleEndian.Uint32(b[at+4:])})
		}
	}
	return p, nil
}

// funcIndex returns the index in functab of the function whose entry is entry.
func (p *pclntab) funcIndex(entry uint32) (int, bool) {
	i := sort.Search(len(p.funcs), func(i int) bool { return p.funcs[i].entry >= entry })
	return i, i < len(p.funcs) && p.funcs[i].entry == entry
}

// goFunc is the part of a _func record this package reads. Its fields follow
// runtime._func: entryOff, nameOff, then pcfile at byte 20, pcln at 24,
// cuOffset at 32 and startLine at 36 (Go 1.20 and later).
type goFunc struct {
	entry     uint32
	name      string
	cuOffset  uint32
	pcfile    uint32
	pcln      uint32
	rec       uint64 // offset of the _func record in the pclntab
	npcdata   uint32
	nfuncdata uint8
}

// function reads the _func record of functab entry i.
func (p *pclntab) function(i int) (goFunc, error) {
	fe := p.funcs[i]
	rec := p.functab + uint64(fe.off)
	if rec >= uint64(len(p.b)) || rec+44 > uint64(len(p.b)) {
		return goFunc{}, fmt.Errorf("_func record of entry %#x lies outside the pclntab", fe.entry)
	}
	at := p.b[rec:]
	f := goFunc{
		entry:     fe.entry,
		pcfile:    binary.LittleEndian.Uint32(at[20:]),
		pcln:      binary.LittleEndian.Uint32(at[24:]),
		cuOffset:  binary.LittleEndian.Uint32(at[32:]),
		npcdata:   binary.LittleEndian.Uint32(at[28:]),
		nfuncdata: at[43],
		rec:       rec,
	}
	// The pcdata and funcdata offset arrays follow the 44-byte record.
	if rec+44+4*uint64(f.npcdata)+4*uint64(f.nfuncdata) > uint64(len(p.b)) {
		return goFunc{}, fmt.Errorf("_func record of entry %#x has tables outside the pclntab", fe.entry)
	}
	name, err := p.cstring(p.funcnametab + uint64(binary.LittleEndian.Uint32(at[4:])))
	if err != nil {
		return goFunc{}, fmt.Errorf("function name of entry %#x: %w", fe.entry, err)
	}
	f.name = name
	return f, nil
}

// pcdataOff returns the pc-value table offset of pcdata table i of fn, and
// false when fn has no such table.
func (p *pclntab) pcdataOff(fn goFunc, i uint32) (uint32, bool) {
	if i >= fn.npcdata {
		return 0, false
	}
	return binary.LittleEndian.Uint32(p.b[fn.rec+44+4*uint64(i):]), true
}

// funcdataAt returns the address in the image of funcdata i of fn, and false
// when fn has no such funcdata. Funcdata offsets are relative to gofunc.
func (p *pclntab) funcdataAt(fn goFunc, i uint8) (uint64, bool) {
	if i >= fn.nfuncdata {
		return 0, false
	}
	off := binary.LittleEndian.Uint32(p.b[fn.rec+44+4*uint64(fn.npcdata)+4*uint64(i):])
	if off == ^uint32(0) {
		return 0, false
	}
	return p.gofunc + uint64(off), true
}

// cstring reads the NUL-terminated string at off.
func (p *pclntab) cstring(off uint64) (string, error) {
	if off >= uint64(len(p.b)) {
		return "", errors.New("string offset outside the pclntab")
	}
	end := bytes.IndexByte(p.b[off:], 0)
	if end < 0 {
		return "", errors.New("unterminated string in the pclntab")
	}
	return string(p.b[off : off+uint64(end)]), nil
}

// file returns the source file that the pcfile value fileno names in function f.
func (p *pclntab) file(f goFunc, fileno int32) (string, error) {
	if fileno < 0 {
		return "", errors.New("no file for this PC")
	}
	idx := uint64(f.cuOffset) + uint64(fileno)
	at := p.cutab + 4*idx
	if at+4 > uint64(len(p.b)) {
		return "", errors.New("file index outside the cutab")
	}
	off := binary.LittleEndian.Uint32(p.b[at:])
	if off == ^uint32(0) {
		return "", errors.New("file index has no name")
	}
	return p.cstring(p.filetab + uint64(off))
}

// decodeSteps decodes the pc-value table at off (relative to pctab), as the
// runtime's step does. The result is cached per offset.
func (p *pclntab) decodeSteps(off uint32) ([]pcStep, error) {
	if off == 0 {
		return nil, nil
	}
	if s, ok := p.steps[off]; ok {
		return s, nil
	}
	pos := p.pctab + uint64(off)
	if pos >= uint64(len(p.b)) {
		return nil, errors.New("pc-value table outside the pclntab")
	}
	var out []pcStep
	pc := uint64(0)
	val := int32(-1)
	for first := true; ; first = pc == 0 {
		if pos >= uint64(len(p.b)) {
			return nil, errors.New("pc-value table runs past the pclntab")
		}
		uv := uint32(p.b[pos])
		if uv == 0 && !first {
			break
		}
		n, v, err := varint(p.b[pos:])
		if err != nil {
			return nil, err
		}
		val += int32(v>>1) ^ -int32(v&1)
		pos += uint64(n)
		if pos >= uint64(len(p.b)) {
			return nil, errors.New("pc-value table runs past the pclntab")
		}
		n, d, err := varint(p.b[pos:])
		if err != nil {
			return nil, err
		}
		pos += uint64(n)
		pc += uint64(d) * p.quantum
		if pc > 1<<32-1 {
			return nil, errors.New("pc-value table exceeds the function's PC range")
		}
		out = append(out, pcStep{pc: uint32(pc), val: val})
	}
	p.steps[off] = out
	return out, nil
}

// pcValue returns the value of the table at off for block index pc, as the
// runtime's pcvalue does: the first step whose PC is above pc gives the value.
func (p *pclntab) pcValue(off uint32, pc uint32) (int32, error) {
	steps, err := p.decodeSteps(off)
	if err != nil {
		return -1, err
	}
	i := sort.Search(len(steps), func(i int) bool { return steps[i].pc > pc })
	if i == len(steps) {
		return -1, fmt.Errorf("block %d is past the end of its function's table", pc)
	}
	return steps[i].val, nil
}

// varint reads the 1 to 5 byte varint that the runtime's readvarint reads.
func varint(b []byte) (int, uint32, error) {
	var v uint32
	for i := 0; i < len(b) && i < 5; i++ {
		v |= uint32(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return i + 1, v, nil
		}
	}
	return 0, 0, errors.New("malformed varint in the pclntab")
}
