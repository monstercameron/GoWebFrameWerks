package wasmsym

import (
	"errors"
	"fmt"
)

// errTruncated reports a read past the end of the module or of a section.
var errTruncated = errors.New("truncated WebAssembly data")

// reader reads WebAssembly binary primitives from b[off:end]. Every read is
// bounds-checked, and a LEB128 value must fit its declared width.
type reader struct {
	b   []byte
	off int
	end int
}

func (r *reader) done() bool { return r.off >= r.end }

func (r *reader) byte() (byte, error) {
	if r.off >= r.end {
		return 0, errTruncated
	}
	c := r.b[r.off]
	r.off++
	return c, nil
}

// bytes returns the next n bytes without copying them.
func (r *reader) bytes(n uint64) ([]byte, error) {
	if n > uint64(r.end-r.off) {
		return nil, errTruncated
	}
	s := r.b[r.off : r.off+int(n)]
	r.off += int(n)
	return s, nil
}

// u32 reads an unsigned LEB128 value of at most 32 bits.
func (r *reader) u32() (uint32, error) {
	v, err := r.uleb(32)
	return uint32(v), err
}

// uleb reads an unsigned LEB128 value of at most bits bits.
func (r *reader) uleb(bits uint) (uint64, error) {
	var v uint64
	for shift := uint(0); ; shift += 7 {
		c, err := r.byte()
		if err != nil {
			return 0, err
		}
		p := uint64(c & 0x7f)
		// A byte at or past the width, or a payload that sets a bit past it,
		// is an overflow.
		if shift >= bits || (shift+7 > bits && p>>(bits-shift) != 0) {
			return 0, fmt.Errorf("LEB128 value wider than %d bits", bits)
		}
		v |= p << shift
		if c&0x80 == 0 {
			return v, nil
		}
	}
}

// skipSleb skips a signed LEB128 value of at most bits bits, such as a block
// type or an i32.const immediate. The value is not needed, only its length.
func (r *reader) skipSleb(bits uint) error {
	maxBytes := (bits + 6) / 7
	for n := uint(1); ; n++ {
		c, err := r.byte()
		if err != nil {
			return err
		}
		if c&0x80 == 0 {
			return nil
		}
		if n >= maxBytes {
			return fmt.Errorf("LEB128 value wider than %d bits", bits)
		}
	}
}

// name reads a length-prefixed UTF-8 name of at most max bytes.
func (r *reader) name(max uint64) (string, error) {
	n, err := r.u32()
	if err != nil {
		return "", err
	}
	if uint64(n) > max {
		return "", fmt.Errorf("name of %d bytes exceeds %d", n, max)
	}
	s, err := r.bytes(uint64(n))
	return string(s), err
}

// count reads an element count and rejects one larger than the bytes left,
// since every element takes at least one byte. This caps every allocation a
// count drives by the input size.
func (r *reader) count() (int, error) {
	n, err := r.u32()
	if err != nil {
		return 0, err
	}
	if int(n) > r.end-r.off {
		return 0, fmt.Errorf("element count %d exceeds the %d bytes left", n, r.end-r.off)
	}
	return int(n), nil
}
