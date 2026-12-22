package wasmsym

import (
	"fmt"
	"sort"
)

// maxImage caps the linear-memory image built from the data segments. A Go
// js/wasm module keeps its pclntab and string data well under this size.
const maxImage = 64 << 20

// segment is one active data segment: bytes that start at address addr.
type segment struct {
	addr uint32
	data []byte
}

// parseDataSection reads the data section into active segments. Passive
// segments are not in linear memory, so they are skipped.
func parseDataSection(r *reader) ([]segment, error) {
	n, err := r.count()
	if err != nil {
		return nil, fmt.Errorf("data section: %w", err)
	}
	segs := make([]segment, 0, n)
	for i := 0; i < n; i++ {
		flags, err := r.u32()
		if err != nil {
			return nil, fmt.Errorf("data segment %d: %w", i, err)
		}
		active := flags == 0 || flags == 2
		if flags == 2 {
			if _, err := r.u32(); err != nil { // memory index
				return nil, fmt.Errorf("data segment %d: %w", i, err)
			}
		}
		if flags > 2 {
			return nil, fmt.Errorf("data segment %d: unknown flags %d", i, flags)
		}
		var addr uint32
		if active {
			addr, err = constOffset(r)
			if err != nil {
				return nil, fmt.Errorf("data segment %d: %w", i, err)
			}
		}
		size, err := r.u32()
		if err != nil {
			return nil, fmt.Errorf("data segment %d: %w", i, err)
		}
		body, err := r.bytes(uint64(size))
		if err != nil {
			return nil, fmt.Errorf("data segment %d: %w", i, err)
		}
		if active {
			segs = append(segs, segment{addr: addr, data: body})
		}
	}
	return segs, nil
}

// constOffset reads the i32.const offset expression of an active segment.
func constOffset(r *reader) (uint32, error) {
	op, err := r.byte()
	if err != nil {
		return 0, err
	}
	if op != 0x41 {
		return 0, fmt.Errorf("data offset is not an i32.const")
	}
	start := r.off
	if err := r.skipSleb(32); err != nil {
		return 0, err
	}
	v, err := sleb32(r.b[start:r.off])
	if err != nil {
		return 0, err
	}
	if end, err := r.byte(); err != nil || end != 0x0b {
		return 0, fmt.Errorf("data offset expression does not end")
	}
	if v < 0 {
		return 0, fmt.Errorf("negative data offset %d", v)
	}
	return uint32(v), nil
}

// sleb32 decodes a signed LEB128 value already bounded by skipSleb.
func sleb32(b []byte) (int64, error) {
	var v int64
	var shift uint
	for i, c := range b {
		v |= int64(c&0x7f) << shift
		shift += 7
		if c&0x80 != 0 {
			continue
		}
		if i != len(b)-1 {
			break
		}
		if shift < 64 && c&0x40 != 0 {
			v |= -1 << shift
		}
		return v, nil
	}
	return 0, fmt.Errorf("malformed i32.const offset")
}

// buildImage lays the active segments out as linear memory from address 0.
// Gaps are zero, as they are in a WebAssembly instance. Overlapping segments
// are an error, because a module built by the Go linker has none.
func buildImage(segs []segment) ([]byte, error) {
	sort.Slice(segs, func(i, j int) bool { return segs[i].addr < segs[j].addr })
	var end uint64
	for i, s := range segs {
		e := uint64(s.addr) + uint64(len(s.data))
		if i > 0 && uint64(s.addr) < end {
			return nil, fmt.Errorf("data segments overlap at address %#x", s.addr)
		}
		if e > maxImage {
			return nil, fmt.Errorf("data segments reach %#x, beyond the %d MiB limit", e, maxImage>>20)
		}
		end = e
	}
	img := make([]byte, end)
	for _, s := range segs {
		copy(img[s.addr:], s.data)
	}
	return img, nil
}
