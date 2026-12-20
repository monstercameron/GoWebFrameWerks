// Package wire is a small reflection-free binary codec for the restaurant's
// saved state. It exists because encoding/json pulls reflect and fmt into a
// WebAssembly client, which cost this app megabytes. Values are written as
// varints and length-prefixed strings, and the whole buffer travels as text in
// an URL-safe base64 alphabet implemented here, so no encoding package is
// linked at all.
package wire

import "errors"

// ErrCorrupt is reported when a buffer is truncated or malformed.
var ErrCorrupt = errors.New("wire: corrupt data")

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// Writer accumulates values. The zero value is ready to use.
type Writer struct{ b []byte }

// Uint writes an unsigned varint.
func (w *Writer) Uint(v uint64) {
	for v >= 0x80 {
		w.b = append(w.b, byte(v)|0x80)
		v >>= 7
	}
	w.b = append(w.b, byte(v))
}

// Int writes a signed integer using zigzag encoding.
func (w *Writer) Int(v int64) { w.Uint(uint64(v<<1) ^ uint64(v>>63)) }

// Bool writes a boolean.
func (w *Writer) Bool(v bool) {
	if v {
		w.b = append(w.b, 1)
		return
	}
	w.b = append(w.b, 0)
}

// Str writes a length-prefixed string.
func (w *Writer) Str(s string) {
	w.Uint(uint64(len(s)))
	w.b = append(w.b, s...)
}

// Len writes a collection length.
func (w *Writer) Len(n int) { w.Uint(uint64(n)) }

// Raw writes a length-prefixed byte string, so one encoded value can carry
// another. The slice is copied.
func (w *Writer) Raw(b []byte) {
	w.Uint(uint64(len(b)))
	w.b = append(w.b, b...)
}

// Bytes returns the bytes written so far. The slice is valid until the next
// write or Reset.
func (w *Writer) Bytes() []byte { return w.b }

// Size is the number of bytes written so far.
func (w *Writer) Size() int { return len(w.b) }

// Reset empties the writer and keeps its buffer for reuse.
func (w *Writer) Reset() { w.b = w.b[:0] }

// Text returns the written values as URL-safe base64 without padding.
func (w *Writer) Text() string {
	out := make([]byte, 0, (len(w.b)*4+2)/3)
	for i := 0; i < len(w.b); i += 3 {
		var v uint32
		n := min(3, len(w.b)-i)
		for j := 0; j < 3; j++ {
			v <<= 8
			if j < n {
				v |= uint32(w.b[i+j])
			}
		}
		for j := 0; j <= n; j++ {
			out = append(out, alphabet[(v>>(18-6*uint(j)))&63])
		}
	}
	return string(out)
}

// Reader consumes values. After the first failure every read returns a zero
// value and Err reports the failure, so a decoder can read straight through
// and check once at the end.
type Reader struct {
	b   []byte
	i   int
	err error
}

var decode = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(alphabet); i++ {
		t[alphabet[i]] = int8(i)
	}
	return t
}()

// NewReader decodes text produced by Writer.Text.
func NewReader(text string) *Reader {
	r := &Reader{b: make([]byte, 0, len(text)*3/4)}
	var v uint32
	var bits uint
	for i := 0; i < len(text); i++ {
		d := decode[text[i]]
		if d < 0 {
			r.err = ErrCorrupt
			return r
		}
		v = v<<6 | uint32(d)
		bits += 6
		if bits >= 8 {
			bits -= 8
			r.b = append(r.b, byte(v>>bits))
			v &= 1<<bits - 1
		}
	}
	return r
}

// NewReaderBytes reads values from raw bytes, such as a value carried by
// Writer.Raw. The slice is not copied and must not change while it is read.
func NewReaderBytes(b []byte) *Reader { return &Reader{b: b} }

// Err reports the first decoding failure, or nil.
func (r *Reader) Err() error { return r.err }

func (r *Reader) fail() { r.err = ErrCorrupt }

// Uint reads an unsigned varint.
func (r *Reader) Uint() uint64 {
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if r.err != nil || r.i >= len(r.b) {
			r.fail()
			return 0
		}
		c := r.b[r.i]
		r.i++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v
		}
	}
	r.fail()
	return 0
}

// Int reads a zigzag integer.
func (r *Reader) Int() int64 {
	u := r.Uint()
	return int64(u>>1) ^ -int64(u&1)
}

// Bool reads a boolean.
func (r *Reader) Bool() bool {
	if r.err != nil || r.i >= len(r.b) {
		r.fail()
		return false
	}
	c := r.b[r.i]
	r.i++
	return c == 1
}

// Str reads a length-prefixed string.
func (r *Reader) Str() string {
	n := r.Uint()
	if r.err != nil || n > uint64(len(r.b)-r.i) {
		r.fail()
		return ""
	}
	s := string(r.b[r.i : r.i+int(n)])
	r.i += int(n)
	return s
}

// Raw reads a byte string written by Writer.Raw. The result aliases the
// reader's buffer.
func (r *Reader) Raw() []byte {
	n := r.Uint()
	if r.err != nil || n > uint64(len(r.b)-r.i) {
		r.fail()
		return nil
	}
	b := r.b[r.i : r.i+int(n) : r.i+int(n)]
	r.i += int(n)
	return b
}

// Len reads a collection length. A length larger than the bytes left is
// corrupt, because every element takes at least one byte.
func (r *Reader) Len() int {
	n := r.Uint()
	if r.err != nil || n > uint64(len(r.b)-r.i) {
		r.fail()
		return 0
	}
	return int(n)
}
