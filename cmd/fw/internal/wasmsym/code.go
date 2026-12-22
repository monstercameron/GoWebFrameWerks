package wasmsym

import (
	"fmt"
)

// instr is one decoded instruction of a function body.
type instr struct {
	off    uint32 // byte offset of the opcode in the module
	op     byte
	seg    int32 // resume segment of the instruction
	resume bool  // the end that starts a new segment: a Go resume point
}

// body is the decoded code of one function. Go's Wasm backend emits, after
// the prologue, a br_table that dispatches on PC_B to one of N+1 nested
// blocks. The code after the dispatch is N+1 segments; each resume point ends
// one segment, so a call's return address resumes the next segment.
type body struct {
	instrs []instr
	// labels[pc] is the segment that holds block pc. Blocks past the end of
	// labels, after the last resume point, are in the default segment dflt.
	labels []int32
	dflt   int32
	// dispatched reports whether the function has a br_table dispatch. A
	// function without one has no resume points, so every instruction is in
	// segment 0.
	dispatched bool
}

// decodeBody decodes the function body at data[start:end] (module offsets).
// It accepts the instruction set of the Go backend and rejects an opcode it
// does not know, so an unknown instruction never shifts the offsets it reports.
func decodeBody(data []byte, start, end int) (*body, error) {
	r := &reader{b: data, off: start, end: end}
	nlocals, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("locals: %w", err)
	}
	for i := 0; i < nlocals; i++ {
		if _, err := r.u32(); err != nil {
			return nil, fmt.Errorf("locals: %w", err)
		}
		if _, err := r.byte(); err != nil {
			return nil, fmt.Errorf("locals: %w", err)
		}
	}
	b := &body{}
	// stack holds the open blocks; true marks a dispatch block.
	var stack []bool
	seg := int32(-1)
	cb := 0             // consecutive block opcodes right before this instruction
	tried := false      // a br_table has been considered as the dispatch
	lastLocal0 := false // the previous instruction was local.get 0
	pending := 0        // blocks opened right before that local.get 0
	for !r.done() {
		at := r.off
		op, err := r.byte()
		if err != nil {
			return nil, err
		}
		in := instr{off: uint32(at), op: op, seg: seg}
		curLocal0 := false
		blocksBefore := cb
		switch {
		case op == 0x02 || op == 0x03 || op == 0x04: // block, loop, if
			if err := r.skipSleb(33); err != nil {
				return nil, fmt.Errorf("block type at %#x: %w", at, err)
			}
			stack = append(stack, false)
		case op == 0x0b: // end
			if len(stack) > 0 {
				isDispatch := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if isDispatch {
					if seg < 0 {
						seg = 0 // the first dispatch end starts segment 0
					} else {
						seg++
						in.resume = true
					}
					in.seg = seg
				}
			}
		case op == 0x0e: // br_table
			labels, err := r.vec()
			if err != nil {
				return nil, fmt.Errorf("br_table at %#x: %w", at, err)
			}
			def, err := r.u32()
			if err != nil {
				return nil, fmt.Errorf("br_table at %#x: %w", at, err)
			}
			// The first br_table after local.get 0 and N+1 blocks is the
			// dispatch. A user switch can have the same shape, so the choice is
			// checked against the whole body below and undone if it fails.
			// The dispatch blocks are the last def+1 of the run of blocks before
			// local.get 0; an unwind block may come before them in the run.
			if lastLocal0 && !tried {
				tried = true
				if n := int(def) + 1; n <= pending && n <= len(stack) {
					for i := len(stack) - n; i < len(stack); i++ {
						stack[i] = true
					}
					b.dispatched = true
					b.dflt = int32(def)
					b.labels = make([]int32, len(labels))
					for i, l := range labels {
						b.labels[i] = int32(l)
					}
					seg = -1
				}
			}
		case op == 0x0c || op == 0x0d || op == 0x10 || (op >= 0x20 && op <= 0x24) || op == 0x25 || op == 0x26 || op == 0xd2:
			// br, br_if, call, return_call, local/global/table access, ref.func
			v, err := r.u32()
			if err != nil {
				return nil, fmt.Errorf("immediate of %#x at %#x: %w", op, at, err)
			}
			curLocal0 = op == 0x20 && v == 0
		case op == 0x11: // call_indirect: type index, table index
			if _, err := r.u32(); err != nil {
				return nil, fmt.Errorf("call_indirect at %#x: %w", at, err)
			}
			if _, err := r.u32(); err != nil {
				return nil, fmt.Errorf("call_indirect at %#x: %w", at, err)
			}
		case op == 0x1c: // select with result types: one byte each
			n, err := r.count()
			if err != nil {
				return nil, fmt.Errorf("select at %#x: %w", at, err)
			}
			if _, err := r.bytes(uint64(n)); err != nil {
				return nil, fmt.Errorf("select at %#x: %w", at, err)
			}
		case op >= 0x28 && op <= 0x3e: // loads and stores: align, offset
			if _, err := r.u32(); err != nil {
				return nil, fmt.Errorf("memarg at %#x: %w", at, err)
			}
			if _, err := r.u32(); err != nil {
				return nil, fmt.Errorf("memarg at %#x: %w", at, err)
			}
		case op == 0x3f || op == 0x40: // memory.size, memory.grow
			if _, err := r.byte(); err != nil {
				return nil, fmt.Errorf("memory op at %#x: %w", at, err)
			}
		case op == 0x41: // i32.const
			if err := r.skipSleb(32); err != nil {
				return nil, fmt.Errorf("i32.const at %#x: %w", at, err)
			}
		case op == 0x42: // i64.const
			if err := r.skipSleb(64); err != nil {
				return nil, fmt.Errorf("i64.const at %#x: %w", at, err)
			}
		case op == 0x43: // f32.const
			if _, err := r.bytes(4); err != nil {
				return nil, err
			}
		case op == 0x44: // f64.const
			if _, err := r.bytes(8); err != nil {
				return nil, err
			}
		case op == 0xd0: // ref.null: heap type
			if err := r.skipSleb(33); err != nil {
				return nil, fmt.Errorf("ref.null at %#x: %w", at, err)
			}
		case op == 0xfc:
			if err := skipPrefixed(r); err != nil {
				return nil, fmt.Errorf("0xfc instruction at %#x: %w", at, err)
			}
		case op == 0x00 || op == 0x01 || op == 0x05 || op == 0x0f || op == 0x1a || op == 0x1b ||
			(op >= 0x45 && op <= 0xc4) || op == 0xd1:
			// no immediates
		default:
			return nil, fmt.Errorf("unsupported opcode %#x at %#x", op, at)
		}
		if curLocal0 {
			pending = blocksBefore
		}
		if op == 0x02 {
			cb++
		} else {
			cb = 0
		}
		lastLocal0 = curLocal0
		b.instrs = append(b.instrs, in)
	}
	if b.dispatched && !validDispatch(b) {
		b.dispatched, b.labels, b.dflt = false, nil, 0
	}
	if !b.dispatched {
		for i := range b.instrs {
			b.instrs[i] = instr{off: b.instrs[i].off, op: b.instrs[i].op}
		}
	}
	return b, nil
}

// validDispatch reports whether the dispatch that decodeBody picked is
// consistent: the body has exactly dflt resume points, one per segment after
// the first. A dispatch chosen wrongly would not produce that count.
func validDispatch(b *body) bool {
	resumes := 0
	for _, in := range b.instrs {
		if in.resume {
			resumes++
		}
	}
	return resumes == int(b.dflt)
}

// skipPrefixed skips the immediates of a 0xfc instruction (saturating
// truncation, bulk memory and table operations).
func skipPrefixed(r *reader) error {
	sub, err := r.u32()
	if err != nil {
		return err
	}
	// u32s and bytes give the immediates in order: indices are LEB128 values,
	// memory indices are single bytes.
	var u32s, bytes int
	switch {
	case sub <= 7: // saturating truncation: no immediates
	case sub == 8: // memory.init: data index, memory index
		u32s, bytes = 1, 1
	case sub == 9, sub == 13, sub == 15, sub == 16, sub == 17: // data.drop, elem.drop, table.grow/size/fill
		u32s = 1
	case sub == 10: // memory.copy: two memory indices
		bytes = 2
	case sub == 11: // memory.fill: memory index
		bytes = 1
	case sub == 12, sub == 14: // table.init, table.copy: two table or element indices
		u32s = 2
	default:
		return fmt.Errorf("unknown sub-opcode %d", sub)
	}
	for i := 0; i < u32s; i++ {
		if _, err := r.u32(); err != nil {
			return err
		}
	}
	if _, err := r.bytes(uint64(bytes)); err != nil {
		return err
	}
	return nil
}

// vec reads a vector of u32 values, bounded by the bytes left.
func (r *reader) vec() ([]uint32, error) {
	n, err := r.count()
	if err != nil {
		return nil, err
	}
	out := make([]uint32, n)
	for i := range out {
		if out[i], err = r.u32(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
