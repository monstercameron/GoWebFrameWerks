package wasmsym

import (
	"encoding/binary"
	"fmt"
)

// pcdataInlTree is the pcdata table that holds each block's index into the
// inline tree, and funcdataInlTree the funcdata that holds the tree itself
// (cmd/compile's PCDATA_InlTreeIndex and FUNCDATA_InlTree).
const (
	pcdataInlTree   = 2
	funcdataInlTree = 3
	inlinedCallSize = 16 // funcID, 3 bytes padding, nameOff, parentPc, startLine
	maxInlineDepth  = 1 << 12
)

// logicalFrames expands block pc of fn into the Go frames that the runtime
// reports for it, innermost first. A block inside an inlined call belongs to
// the inlined function, and the call site in its caller is found from the
// inline tree, as the runtime's inlineUnwinder does.
func (m *Module) logicalFrames(fn goFunc, pc uint32) ([]Frame, error) {
	p := m.pcl
	idxTable, hasIdx := p.pcdataOff(fn, pcdataInlTree)
	treeAt, hasTree := p.funcdataAt(fn, funcdataInlTree)
	var out []Frame
	idx := int32(-1)
	if hasIdx && hasTree {
		v, err := p.pcValue(idxTable, pc)
		if err != nil {
			return nil, err
		}
		idx = v
	}
	for depth := 0; ; depth++ {
		if depth > maxInlineDepth {
			return nil, fmt.Errorf("function %s: inline tree is deeper than %d", fn.name, maxInlineDepth)
		}
		name := fn.name
		var parentPc int32
		if idx >= 0 {
			nameOff, pp, err := p.inlinedCall(treeAt, idx)
			if err != nil {
				return nil, fmt.Errorf("function %s: %w", fn.name, err)
			}
			n, err := p.cstring(p.funcnametab + uint64(nameOff))
			if err != nil {
				return nil, fmt.Errorf("function %s: inlined name: %w", fn.name, err)
			}
			name, parentPc = n, pp
		}
		file, line, err := m.position(fn, pc)
		if err != nil {
			return nil, err
		}
		out = append(out, Frame{Function: name, File: file, Line: line, PC: uint64(fn.entry)<<16 | uint64(pc)})
		if idx < 0 {
			return out, nil
		}
		if parentPc < 0 {
			return nil, fmt.Errorf("function %s: inlined call has a negative parent PC", fn.name)
		}
		pc = uint32(parentPc)
		idx, err = p.pcValue(idxTable, pc)
		if err != nil {
			return nil, err
		}
	}
}

// inlinedCall reads entry idx of the inline tree at treeAt and returns its
// name offset and the block of its call site in the caller. treeAt is an
// address in the image.
func (p *pclntab) inlinedCall(treeAt uint64, idx int32) (int32, int32, error) {
	at := treeAt + uint64(idx)*inlinedCallSize
	if at+inlinedCallSize > uint64(len(p.img)) {
		return 0, 0, fmt.Errorf("inline tree entry %d lies outside the image", idx)
	}
	nameOff := int32(binary.LittleEndian.Uint32(p.img[at+4:]))
	parentPc := int32(binary.LittleEndian.Uint32(p.img[at+8:]))
	return nameOff, parentPc, nil
}
