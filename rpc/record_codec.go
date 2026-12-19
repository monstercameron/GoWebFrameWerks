package rpc

import (
	"encoding/binary"
	"errors"
	"math"
)

// DefaultMaxWireBytes is the default maximum payload size (1 MiB) accepted by
// WireReader and RecordWireCodec.
const DefaultMaxWireBytes = int(defaultMaxBodyBytes)

var (
	// ErrTruncated is returned when a wire payload ends before a complete value
	// or declared length can be read.
	ErrTruncated = errors.New("rpc: wire payload truncated")
	// ErrOversized is returned when a wire payload or declared length exceeds
	// the configured maximum byte limit.
	ErrOversized = errors.New("rpc: wire payload exceeds maximum size")
	// ErrVarintOverflow is returned when a varint exceeds 64 bits.
	ErrVarintOverflow = errors.New("rpc: wire varint overflow")
	// ErrInvalidBool is returned when a wire boolean byte is neither 0 nor 1.
	ErrInvalidBool = errors.New("rpc: invalid wire bool value")
	// ErrTrailingBytes is returned when unexpected bytes remain after decoding
	// a complete record.
	ErrTrailingBytes = errors.New("rpc: trailing bytes in wire payload")
	// ErrWireCodecNil is returned when RecordWireCodec is missing its encoder or
	// decoder function.
	ErrWireCodecNil = errors.New("rpc: record wire codec function is nil")
	// ErrWireCodecType is returned when Marshal or Unmarshal receives an
	// unexpected Go type.
	ErrWireCodecType = errors.New("rpc: record wire codec type mismatch")
)

// WireWriter encodes deterministic, compact binary records without reflection.
type WireWriter struct {
	buf []byte
}

// NewWireWriter returns a WireWriter pre-allocated with capacity bytes.
func NewWireWriter(capacity int) *WireWriter {
	if capacity < 0 {
		capacity = 0
	}
	return &WireWriter{buf: make([]byte, 0, capacity)}
}

// Reset clears the buffered bytes while retaining capacity for reuse.
func (w *WireWriter) Reset() {
	w.buf = w.buf[:0]
}

// Len returns the number of encoded bytes written so far.
func (w *WireWriter) Len() int {
	return len(w.buf)
}

// Bytes returns the encoded bytes. The returned slice aliases the writer's
// internal buffer and is valid until the next write or Reset call.
func (w *WireWriter) Bytes() []byte {
	return w.buf
}

// WriteUint8 appends a single raw byte.
func (w *WireWriter) WriteUint8(v uint8) {
	w.buf = append(w.buf, v)
}

// WriteBool appends a boolean encoded as 0 (false) or 1 (true).
func (w *WireWriter) WriteBool(v bool) {
	if v {
		w.buf = append(w.buf, 1)
		return
	}
	w.buf = append(w.buf, 0)
}

// WriteUint64 appends an unsigned integer using LEB128 varint encoding.
func (w *WireWriter) WriteUint64(v uint64) {
	w.buf = binary.AppendUvarint(w.buf, v)
}

// WriteInt64 appends a signed integer using zigzag varint encoding.
func (w *WireWriter) WriteInt64(v int64) {
	w.buf = binary.AppendVarint(w.buf, v)
}

// WriteFloat64 appends an IEEE-754 float64 in little-endian byte order.
func (w *WireWriter) WriteFloat64(v float64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, math.Float64bits(v))
}

// WriteBytes appends a length-prefixed byte slice.
func (w *WireWriter) WriteBytes(b []byte) {
	w.WriteUint64(uint64(len(b)))
	w.buf = append(w.buf, b...)
}

// WriteString appends a length-prefixed UTF-8 string.
func (w *WireWriter) WriteString(s string) {
	w.WriteUint64(uint64(len(s)))
	w.buf = append(w.buf, s...)
}

// WriteStrings appends a count-prefixed slice of strings.
func (w *WireWriter) WriteStrings(xs []string) {
	w.WriteUint64(uint64(len(xs)))
	for _, s := range xs {
		w.WriteString(s)
	}
}

// WriteInt64s appends a count-prefixed slice of signed 64-bit integers.
func (w *WireWriter) WriteInt64s(xs []int64) {
	w.WriteUint64(uint64(len(xs)))
	for _, v := range xs {
		w.WriteInt64(v)
	}
}

// WriteUint64s appends a count-prefixed slice of unsigned 64-bit integers.
func (w *WireWriter) WriteUint64s(xs []uint64) {
	w.WriteUint64(uint64(len(xs)))
	for _, v := range xs {
		w.WriteUint64(v)
	}
}

// WriteFloat64s appends a count-prefixed slice of float64 values.
func (w *WireWriter) WriteFloat64s(xs []float64) {
	w.WriteUint64(uint64(len(xs)))
	for _, v := range xs {
		w.WriteFloat64(v)
	}
}

// WriteBools appends a count-prefixed slice of booleans.
func (w *WireWriter) WriteBools(xs []bool) {
	w.WriteUint64(uint64(len(xs)))
	for _, v := range xs {
		w.WriteBool(v)
	}
}

// WriteSlice appends a count-prefixed slice using encode for each element.
func WriteSlice[T any](w *WireWriter, xs []T, encode func(*WireWriter, T)) {
	w.WriteUint64(uint64(len(xs)))
	for _, item := range xs {
		encode(w, item)
	}
}

// WireReader decodes compact binary records with strict bounds and size checks.
type WireReader struct {
	data     []byte
	pos      int
	maxBytes int
}

// NewWireReader returns a WireReader capped at DefaultMaxWireBytes.
func NewWireReader(data []byte) *WireReader {
	return &WireReader{
		data:     data,
		maxBytes: DefaultMaxWireBytes,
	}
}

// NewWireReaderWithLimit returns a WireReader capped at maxBytes.
// When maxBytes <= 0, DefaultMaxWireBytes is used.
func NewWireReaderWithLimit(data []byte, maxBytes int) *WireReader {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWireBytes
	}
	return &WireReader{
		data:     data,
		maxBytes: maxBytes,
	}
}

// Remaining returns the number of unread bytes in the payload.
func (r *WireReader) Remaining() int {
	if r == nil || r.pos >= len(r.data) {
		return 0
	}
	return len(r.data) - r.pos
}

// Offset returns the current read offset within the payload.
func (r *WireReader) Offset() int {
	if r == nil {
		return 0
	}
	return r.pos
}

// MaxBytes returns the configured maximum payload size in bytes.
func (r *WireReader) MaxBytes() int {
	if r == nil {
		return 0
	}
	return r.maxBytes
}

func (r *WireReader) checkLimit() error {
	if r == nil {
		return ErrTruncated
	}
	if r.maxBytes > 0 && len(r.data) > r.maxBytes {
		return ErrOversized
	}
	return nil
}

func (r *WireReader) checkLen(n uint64, elemBytes uint64) error {
	if r.maxBytes > 0 && n > uint64(r.maxBytes) {
		return ErrOversized
	}
	rem := uint64(len(r.data) - r.pos)
	if elemBytes > 1 {
		if n > rem/elemBytes {
			return ErrTruncated
		}
		return nil
	}
	if n > rem {
		return ErrTruncated
	}
	return nil
}

// ReadByte reads a single raw byte.
func (r *WireReader) ReadByte() (byte, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	if r.pos >= len(r.data) {
		return 0, ErrTruncated
	}
	b := r.data[r.pos]
	r.pos++
	return b, nil
}

// ReadBool reads a boolean byte (0 or 1).
func (r *WireReader) ReadBool() (bool, error) {
	b, err := r.ReadByte()
	if err != nil {
		return false, err
	}
	switch b {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, ErrInvalidBool
	}
}

// ReadUint64 reads a LEB128-encoded unsigned 64-bit integer.
func (r *WireReader) ReadUint64() (uint64, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	if r.pos >= len(r.data) {
		return 0, ErrTruncated
	}
	v, n := binary.Uvarint(r.data[r.pos:])
	if n == 0 {
		return 0, ErrTruncated
	}
	if n < 0 {
		return 0, ErrVarintOverflow
	}
	r.pos += n
	return v, nil
}

// ReadInt64 reads a zigzag-encoded signed 64-bit integer.
func (r *WireReader) ReadInt64() (int64, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	if r.pos >= len(r.data) {
		return 0, ErrTruncated
	}
	v, n := binary.Varint(r.data[r.pos:])
	if n == 0 {
		return 0, ErrTruncated
	}
	if n < 0 {
		return 0, ErrVarintOverflow
	}
	r.pos += n
	return v, nil
}

// ReadFloat64 reads a little-endian IEEE-754 float64.
func (r *WireReader) ReadFloat64() (float64, error) {
	if err := r.checkLimit(); err != nil {
		return 0, err
	}
	if len(r.data)-r.pos < 8 {
		return 0, ErrTruncated
	}
	bits := binary.LittleEndian.Uint64(r.data[r.pos : r.pos+8])
	r.pos += 8
	return math.Float64frombits(bits), nil
}

// ReadBytes reads a length-prefixed byte slice and returns an independent copy.
func (r *WireReader) ReadBytes() ([]byte, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 1); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	end := r.pos + int(n)
	out := make([]byte, int(n))
	copy(out, r.data[r.pos:end])
	r.pos = end
	return out, nil
}

// ReadString reads a length-prefixed UTF-8 string.
func (r *WireReader) ReadString() (string, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return "", err
	}
	if err := r.checkLen(n, 1); err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	end := r.pos + int(n)
	s := string(r.data[r.pos:end])
	r.pos = end
	return s, nil
}

// ReadStrings reads a count-prefixed slice of strings.
func (r *WireReader) ReadStrings() ([]string, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 1); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]string, int(n))
	for i := range out {
		s, err := r.ReadString()
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

// ReadInt64s reads a count-prefixed slice of signed 64-bit integers.
func (r *WireReader) ReadInt64s() ([]int64, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 1); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]int64, int(n))
	for i := range out {
		v, err := r.ReadInt64()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// ReadUint64s reads a count-prefixed slice of unsigned 64-bit integers.
func (r *WireReader) ReadUint64s() ([]uint64, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 1); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]uint64, int(n))
	for i := range out {
		v, err := r.ReadUint64()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// ReadFloat64s reads a count-prefixed slice of float64 values.
func (r *WireReader) ReadFloat64s() ([]float64, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 8); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]float64, int(n))
	for i := range out {
		v, err := r.ReadFloat64()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// ReadBools reads a count-prefixed slice of booleans.
func (r *WireReader) ReadBools() ([]bool, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 1); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	out := make([]bool, int(n))
	for i := range out {
		v, err := r.ReadBool()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// ReadSlice reads a count-prefixed slice using decode for each element.
func ReadSlice[T any](r *WireReader, decode func(*WireReader) (T, error)) ([]T, error) {
	n, err := r.ReadUint64()
	if err != nil {
		return nil, err
	}
	if err := r.checkLen(n, 0); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	if decode == nil {
		return nil, ErrWireCodecNil
	}
	// Cap initial allocation so a malicious count cannot OOM even before decode
	// observes ErrTruncated on the first missing element.
	initCap := int(n)
	if rem := r.Remaining(); rem < initCap {
		initCap = rem
	}
	if initCap < 0 {
		initCap = 0
	}
	out := make([]T, 0, initCap)
	for i := uint64(0); i < n; i++ {
		v, err := decode(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// RecordWireCodec is a zero-reflection binary Codec for values of type T.
// It satisfies both rpc.Codec (Marshal/Unmarshal) and rx.TypedCodec[T]
// (Encode/Decode).
type RecordWireCodec[T any] struct {
	encode   func(*WireWriter, T)
	decode   func(*WireReader) (T, error)
	maxBytes int
}

// NewRecordWireCodec constructs a reflect-free binary Codec for T capped at
// DefaultMaxWireBytes.
func NewRecordWireCodec[T any](encode func(*WireWriter, T), decode func(*WireReader) (T, error)) Codec {
	return NewRecordWireCodecWithLimit(DefaultMaxWireBytes, encode, decode)
}

// NewRecordWireCodecWithLimit constructs a reflect-free binary codec for T with
// an explicit maximum payload size in bytes. When maxBytes <= 0,
// DefaultMaxWireBytes is used.
func NewRecordWireCodecWithLimit[T any](maxBytes int, encode func(*WireWriter, T), decode func(*WireReader) (T, error)) *RecordWireCodec[T] {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxWireBytes
	}
	return &RecordWireCodec[T]{
		encode:   encode,
		decode:   decode,
		maxBytes: maxBytes,
	}
}

// MaxBytes returns the maximum payload size enforced by this codec.
func (c *RecordWireCodec[T]) MaxBytes() int {
	if c == nil {
		return 0
	}
	return c.maxBytes
}

// Encode serializes v into a compact binary payload.
func (c *RecordWireCodec[T]) Encode(v T) ([]byte, error) {
	if c == nil || c.encode == nil {
		return nil, ErrWireCodecNil
	}
	w := NewWireWriter(64)
	c.encode(w, v)
	if c.maxBytes > 0 && w.Len() > c.maxBytes {
		return nil, ErrOversized
	}
	return w.Bytes(), nil
}

// Decode deserializes a compact binary payload into a value of type T.
func (c *RecordWireCodec[T]) Decode(data []byte) (T, error) {
	var zero T
	if c == nil || c.decode == nil {
		return zero, ErrWireCodecNil
	}
	r := NewWireReaderWithLimit(data, c.maxBytes)
	if err := r.checkLimit(); err != nil {
		return zero, err
	}
	v, err := c.decode(r)
	if err != nil {
		return zero, err
	}
	if r.Remaining() != 0 {
		return zero, ErrTrailingBytes
	}
	return v, nil
}

// Marshal implements Codec for both T and *T values.
func (c *RecordWireCodec[T]) Marshal(v any) ([]byte, error) {
	if c == nil || c.encode == nil {
		return nil, ErrWireCodecNil
	}
	switch val := v.(type) {
	case T:
		return c.Encode(val)
	case *T:
		if val == nil {
			return nil, ErrWireCodecType
		}
		return c.Encode(*val)
	default:
		return nil, ErrWireCodecType
	}
}

// Unmarshal implements Codec, decoding data into a non-nil *T destination.
func (c *RecordWireCodec[T]) Unmarshal(data []byte, dst any) error {
	if c == nil || c.decode == nil {
		return ErrWireCodecNil
	}
	out, ok := dst.(*T)
	if !ok || out == nil {
		return ErrWireCodecType
	}
	val, err := c.Decode(data)
	if err != nil {
		return err
	}
	*out = val
	return nil
}
