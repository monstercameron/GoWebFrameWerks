package idb

import (
	"errors"
	"math"
)

func appendUvarint(buf []byte, x uint64) []byte {
	for x >= 0x80 {
		buf = append(buf, byte(x)|0x80)
		x >>= 7
	}
	return append(buf, byte(x))
}

func readUvarint(buf []byte) (uint64, int) {
	var x uint64
	var s uint
	for i, b := range buf {
		if i == 10 {
			return 0, -(i + 1)
		}
		if b < 0x80 {
			if i == 9 && b > 1 {
				return 0, -(i + 1)
			}
			return x | uint64(b)<<s, i + 1
		}
		x |= uint64(b&0x7f) << s
		s += 7
	}
	return 0, 0
}

func appendVarint(buf []byte, x int64) []byte {
	ux := uint64(x) << 1
	if x < 0 {
		ux = ^ux
	}
	return appendUvarint(buf, ux)
}

func readVarint(buf []byte) (int64, int) {
	ux, n := readUvarint(buf)
	if n <= 0 {
		return 0, n
	}
	x := int64(ux >> 1)
	if ux&1 != 0 {
		x = ^x
	}
	return x, n
}

func appendUint64LE(buf []byte, v uint64) []byte {
	return append(buf,
		byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
		byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56),
	)
}

func readUint64LE(b []byte) uint64 {
	_ = b[7]
	return uint64(b[0]) |
		uint64(b[1])<<8 |
		uint64(b[2])<<16 |
		uint64(b[3])<<24 |
		uint64(b[4])<<32 |
		uint64(b[5])<<40 |
		uint64(b[6])<<48 |
		uint64(b[7])<<56
}

// ErrCodec indicates a corrupt, truncated, or version-mismatched record payload.
var ErrCodec = errors.New("idb: corrupt or incompatible record payload")

type codecError struct {
	msg string
}

func (e codecError) Error() string { return "idb: " + e.msg }
func (e codecError) Unwrap() error { return ErrCodec }

// FuncCodec adapts encode and decode functions into a zero-reflection Codec[T].
type FuncCodec[T any] struct {
	EncodeFn func(T) ([]byte, error)
	DecodeFn func([]byte) (T, error)
}

// NewFuncCodec returns a Codec[T] backed by the provided encode and decode functions.
func NewFuncCodec[T any](encode func(T) ([]byte, error), decode func([]byte) (T, error)) Codec[T] {
	return FuncCodec[T]{EncodeFn: encode, DecodeFn: decode}
}

// Encode encodes v using EncodeFn.
func (c FuncCodec[T]) Encode(v T) ([]byte, error) {
	if c.EncodeFn == nil {
		return nil, codecError{msg: "encode function is nil"}
	}
	return c.EncodeFn(v)
}

// Decode decodes data using DecodeFn.
func (c FuncCodec[T]) Decode(data []byte) (T, error) {
	if c.DecodeFn == nil {
		var zero T
		return zero, codecError{msg: "decode function is nil"}
	}
	return c.DecodeFn(data)
}

var recordMagic = [4]byte{'G', 'W', 'F', 'R'}

// RecordWriter encodes binary-safe, length-prefixed fields with a magic and
// version header using LEB128 varints and zero reflection.
type RecordWriter struct {
	buf []byte
}

// NewRecordWriter allocates a RecordWriter initialized with the binary magic
// header and schema version v.
func NewRecordWriter(version uint32) *RecordWriter {
	buf := make([]byte, 0, 64)
	buf = append(buf, recordMagic[0], recordMagic[1], recordMagic[2], recordMagic[3])
	buf = appendUvarint(buf, uint64(version))
	return &RecordWriter{buf: buf}
}

func (w *RecordWriter) ensureHeader() {
	if len(w.buf) == 0 {
		w.buf = append(w.buf, recordMagic[0], recordMagic[1], recordMagic[2], recordMagic[3])
		w.buf = appendUvarint(w.buf, 0)
	}
}

// String appends a length-prefixed UTF-8 or arbitrary binary string.
func (w *RecordWriter) String(s string) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	w.buf = appendUvarint(w.buf, uint64(len(s)))
	w.buf = append(w.buf, s...)
	return w
}

// Bytes appends a length-prefixed byte slice.
func (w *RecordWriter) Bytes(b []byte) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	w.buf = appendUvarint(w.buf, uint64(len(b)))
	w.buf = append(w.buf, b...)
	return w
}

// Int64 appends a zigzag-encoded signed 64-bit varint.
func (w *RecordWriter) Int64(v int64) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	w.buf = appendVarint(w.buf, v)
	return w
}

// Uint64 appends an unsigned 64-bit varint.
func (w *RecordWriter) Uint64(v uint64) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	w.buf = appendUvarint(w.buf, v)
	return w
}

// Int appends a signed integer encoded as a 64-bit zigzag varint.
func (w *RecordWriter) Int(v int) *RecordWriter {
	return w.Int64(int64(v))
}

// Float64 appends an IEEE-754 float64 in 8-byte little-endian order.
func (w *RecordWriter) Float64(v float64) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	w.buf = appendUint64LE(w.buf, math.Float64bits(v))
	return w
}

// Bool appends a single byte (0 for false, 1 for true).
func (w *RecordWriter) Bool(v bool) *RecordWriter {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	if v {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
	return w
}

// Finish returns an owned copy of the encoded record bytes.
func (w *RecordWriter) Finish() []byte {
	if w == nil {
		return nil
	}
	w.ensureHeader()
	out := make([]byte, len(w.buf))
	copy(out, w.buf)
	return out
}

// RecordReader decodes fields written by RecordWriter with full bounds checks
// and a sticky error state. It never panics on truncated or corrupted input.
type RecordReader struct {
	data    []byte
	pos     int
	version uint32
	err     error
}

// NewRecordReader validates the magic header and decodes the record version.
func NewRecordReader(data []byte) (*RecordReader, error) {
	if len(data) < len(recordMagic) {
		return nil, codecError{msg: "record payload truncated before magic header"}
	}
	if data[0] != recordMagic[0] ||
		data[1] != recordMagic[1] ||
		data[2] != recordMagic[2] ||
		data[3] != recordMagic[3] {
		return nil, codecError{msg: "invalid record magic header"}
	}
	v, n := readUvarint(data[len(recordMagic):])
	if n == 0 {
		return nil, codecError{msg: "record payload truncated reading version"}
	}
	if n < 0 || v > math.MaxUint32 {
		return nil, codecError{msg: "invalid record version varint"}
	}
	return &RecordReader{
		data:    data,
		pos:     len(recordMagic) + n,
		version: uint32(v),
	}, nil
}

// Version returns the record schema version decoded from the header.
func (r *RecordReader) Version() uint32 {
	if r == nil {
		return 0
	}
	return r.version
}

// Err returns the first decode error encountered, if any.
func (r *RecordReader) Err() error {
	if r == nil {
		return ErrCodec
	}
	return r.err
}

func (r *RecordReader) readSlice() []byte {
	if r == nil || r.err != nil {
		return nil
	}
	u, n := readUvarint(r.data[r.pos:])
	if n == 0 {
		r.err = codecError{msg: "unexpected EOF reading length prefix"}
		return nil
	}
	if n < 0 {
		r.err = codecError{msg: "length prefix varint overflow"}
		return nil
	}
	r.pos += n
	rem := uint64(len(r.data) - r.pos)
	if u > rem {
		r.err = codecError{msg: "unexpected EOF reading length-prefixed payload"}
		return nil
	}
	end := r.pos + int(u)
	slice := r.data[r.pos:end]
	r.pos = end
	return slice
}

// String reads a length-prefixed string.
func (r *RecordReader) String() string {
	b := r.readSlice()
	if len(b) == 0 {
		return ""
	}
	return string(b)
}

// Bytes reads a length-prefixed byte slice as an owned copy.
func (r *RecordReader) Bytes() []byte {
	b := r.readSlice()
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// Int64 reads a zigzag-encoded signed 64-bit varint.
func (r *RecordReader) Int64() int64 {
	if r == nil || r.err != nil {
		return 0
	}
	v, n := readVarint(r.data[r.pos:])
	if n == 0 {
		r.err = codecError{msg: "unexpected EOF reading int64"}
		return 0
	}
	if n < 0 {
		r.err = codecError{msg: "int64 varint overflow"}
		return 0
	}
	r.pos += n
	return v
}

// Uint64 reads an unsigned 64-bit varint.
func (r *RecordReader) Uint64() uint64 {
	if r == nil || r.err != nil {
		return 0
	}
	v, n := readUvarint(r.data[r.pos:])
	if n == 0 {
		r.err = codecError{msg: "unexpected EOF reading uint64"}
		return 0
	}
	if n < 0 {
		r.err = codecError{msg: "uint64 varint overflow"}
		return 0
	}
	r.pos += n
	return v
}

// Int reads a signed integer, verifying it fits in the platform int range.
func (r *RecordReader) Int() int {
	v := r.Int64()
	if r == nil || r.err != nil {
		return 0
	}
	if v < int64(math.MinInt) || v > int64(math.MaxInt) {
		r.err = codecError{msg: "int value out of range"}
		return 0
	}
	return int(v)
}

// Float64 reads an 8-byte little-endian IEEE-754 float64.
func (r *RecordReader) Float64() float64 {
	if r == nil || r.err != nil {
		return 0
	}
	if len(r.data)-r.pos < 8 {
		r.err = codecError{msg: "unexpected EOF reading float64"}
		return 0
	}
	bits := readUint64LE(r.data[r.pos : r.pos+8])
	r.pos += 8
	return math.Float64frombits(bits)
}

// Bool reads a single boolean byte (0 or 1).
func (r *RecordReader) Bool() bool {
	if r == nil || r.err != nil {
		return false
	}
	if len(r.data)-r.pos < 1 {
		r.err = codecError{msg: "unexpected EOF reading bool"}
		return false
	}
	b := r.data[r.pos]
	r.pos++
	switch b {
	case 0:
		return false
	case 1:
		return true
	default:
		r.err = codecError{msg: "invalid bool byte"}
		return false
	}
}

// RecordCodec builds a version-checked, zero-reflection Codec[T] using
// RecordWriter and RecordReader. Version mismatches, invalid magic headers,
// and truncated payloads return errors matching ErrCodec.
func RecordCodec[T any](
	version uint32,
	encode func(w *RecordWriter, v T),
	decode func(r *RecordReader) (T, error),
) Codec[T] {
	return FuncCodec[T]{
		EncodeFn: func(v T) ([]byte, error) {
			if encode == nil {
				return nil, codecError{msg: "record codec encode function is nil"}
			}
			w := NewRecordWriter(version)
			encode(w, v)
			return w.Finish(), nil
		},
		DecodeFn: func(data []byte) (T, error) {
			var zero T
			if decode == nil {
				return zero, codecError{msg: "record codec decode function is nil"}
			}
			r, err := NewRecordReader(data)
			if err != nil {
				return zero, err
			}
			if r.Version() != version {
				return zero, codecError{msg: "record version mismatch"}
			}
			val, err := decode(r)
			if err != nil {
				return zero, err
			}
			if err := r.Err(); err != nil {
				return zero, err
			}
			return val, nil
		},
	}
}
