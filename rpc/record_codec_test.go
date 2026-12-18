//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type wireItem struct {
	ID    uint64
	Label string
	Score float64
	OK    bool
}

type wireRecord struct {
	Signed   int64
	Unsigned uint64
	Ratio    float64
	Active   bool
	Name     string
	Raw      []byte
	Tags     []string
	Nums     []int64
	UNums    []uint64
	Floats   []float64
	Flags    []bool
	Items    []wireItem
}

func encodeWireItem(w *WireWriter, it wireItem) {
	w.WriteUint64(it.ID)
	w.WriteString(it.Label)
	w.WriteFloat64(it.Score)
	w.WriteBool(it.OK)
}

func decodeWireItem(r *WireReader) (wireItem, error) {
	id, err := r.ReadUint64()
	if err != nil {
		return wireItem{}, err
	}
	label, err := r.ReadString()
	if err != nil {
		return wireItem{}, err
	}
	score, err := r.ReadFloat64()
	if err != nil {
		return wireItem{}, err
	}
	ok, err := r.ReadBool()
	if err != nil {
		return wireItem{}, err
	}
	return wireItem{ID: id, Label: label, Score: score, OK: ok}, nil
}

func encodeWireRecord(w *WireWriter, rec wireRecord) {
	w.WriteInt64(rec.Signed)
	w.WriteUint64(rec.Unsigned)
	w.WriteFloat64(rec.Ratio)
	w.WriteBool(rec.Active)
	w.WriteString(rec.Name)
	w.WriteBytes(rec.Raw)
	w.WriteStrings(rec.Tags)
	w.WriteInt64s(rec.Nums)
	w.WriteUint64s(rec.UNums)
	w.WriteFloat64s(rec.Floats)
	w.WriteBools(rec.Flags)
	WriteSlice(w, rec.Items, encodeWireItem)
}

func decodeWireRecord(r *WireReader) (wireRecord, error) {
	var rec wireRecord
	var err error
	if rec.Signed, err = r.ReadInt64(); err != nil {
		return wireRecord{}, err
	}
	if rec.Unsigned, err = r.ReadUint64(); err != nil {
		return wireRecord{}, err
	}
	if rec.Ratio, err = r.ReadFloat64(); err != nil {
		return wireRecord{}, err
	}
	if rec.Active, err = r.ReadBool(); err != nil {
		return wireRecord{}, err
	}
	if rec.Name, err = r.ReadString(); err != nil {
		return wireRecord{}, err
	}
	if rec.Raw, err = r.ReadBytes(); err != nil {
		return wireRecord{}, err
	}
	if rec.Tags, err = r.ReadStrings(); err != nil {
		return wireRecord{}, err
	}
	if rec.Nums, err = r.ReadInt64s(); err != nil {
		return wireRecord{}, err
	}
	if rec.UNums, err = r.ReadUint64s(); err != nil {
		return wireRecord{}, err
	}
	if rec.Floats, err = r.ReadFloat64s(); err != nil {
		return wireRecord{}, err
	}
	if rec.Flags, err = r.ReadBools(); err != nil {
		return wireRecord{}, err
	}
	if rec.Items, err = ReadSlice(r, decodeWireItem); err != nil {
		return wireRecord{}, err
	}
	return rec, nil
}

func assertWireRecordEqual(t *testing.T, got, want wireRecord) {
	t.Helper()
	if got.Signed != want.Signed ||
		got.Unsigned != want.Unsigned ||
		math.Float64bits(got.Ratio) != math.Float64bits(want.Ratio) ||
		got.Active != want.Active ||
		got.Name != want.Name ||
		!bytes.Equal(got.Raw, want.Raw) ||
		!slices.Equal(got.Tags, want.Tags) ||
		!slices.Equal(got.Nums, want.Nums) ||
		!slices.Equal(got.UNums, want.UNums) ||
		!slices.Equal(got.Flags, want.Flags) ||
		!slices.Equal(got.Items, want.Items) {
		t.Fatalf("decoded record mismatch:\n got=%+v\nwant=%+v", got, want)
	}
	if len(got.Floats) != len(want.Floats) {
		t.Fatalf("floats length mismatch: got %d want %d", len(got.Floats), len(want.Floats))
	}
	for i := range want.Floats {
		if math.Float64bits(got.Floats[i]) != math.Float64bits(want.Floats[i]) {
			t.Fatalf("floats[%d] bits mismatch: got %x want %x", i, math.Float64bits(got.Floats[i]), math.Float64bits(want.Floats[i]))
		}
	}
}

func TestRecordWireCodecRoundTripComplexStruct(t *testing.T) {
	codec := NewRecordWireCodec(encodeWireRecord, decodeWireRecord)
	// Also verify rx.TypedCodec[T] compatibility.
	var typed rx.TypedCodec[wireRecord] = NewRecordWireCodecWithLimit(encodeWireRecord, decodeWireRecord, 0)

	in := wireRecord{
		Signed:   math.MinInt64,
		Unsigned: math.MaxUint64,
		Ratio:    -3.141592653589793,
		Active:   true,
		Name:     "helios-μs 🚀",
		Raw:      []byte{0x00, 0x01, 0x7f, 0x80, 0xff},
		Tags:     []string{"", "alpha", "beta-2"},
		Nums:     []int64{0, -1, 1, math.MinInt64, math.MaxInt64},
		UNums:    []uint64{0, 1, 127, 128, math.MaxUint64},
		Floats:   []float64{0, math.Copysign(0, -1), math.Inf(1), math.Inf(-1), math.NaN()},
		Flags:    []bool{true, false, true, true},
		Items: []wireItem{
			{ID: 1, Label: "first", Score: 1.5, OK: true},
			{ID: 42, Label: "second", Score: -99.25, OK: false},
		},
	}

	raw, err := codec.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	raw2, err := codec.Marshal(&in)
	if err != nil {
		t.Fatalf("Marshal pointer failed: %v", err)
	}
	if !bytes.Equal(raw, raw2) {
		t.Fatalf("encoding not deterministic between value and pointer")
	}

	var out wireRecord
	if err := codec.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	assertWireRecordEqual(t, out, in)

	typedRaw, err := typed.Encode(in)
	if err != nil {
		t.Fatalf("TypedCodec Encode failed: %v", err)
	}
	typedOut, err := typed.Decode(typedRaw)
	if err != nil {
		t.Fatalf("TypedCodec Decode failed: %v", err)
	}
	assertWireRecordEqual(t, typedOut, in)

	// Empty / zero record round-trip.
	var zero wireRecord
	zeroRaw, err := codec.Marshal(zero)
	if err != nil {
		t.Fatalf("Marshal zero failed: %v", err)
	}
	var zeroOut wireRecord
	if err := codec.Unmarshal(zeroRaw, &zeroOut); err != nil {
		t.Fatalf("Unmarshal zero failed: %v", err)
	}
	assertWireRecordEqual(t, zeroOut, zero)
}

func TestWireReaderBoundsAndMalformedRejection(t *testing.T) {
	codec := NewRecordWireCodecWithLimit(encodeWireRecord, decodeWireRecord, 1024)
	sample := wireRecord{
		Signed:   -42,
		Unsigned: 9001,
		Ratio:    2.71828,
		Active:   true,
		Name:     "bounds-check",
		Raw:      []byte{1, 2, 3, 4},
		Tags:     []string{"a", "b"},
		Nums:     []int64{-5, 5},
		UNums:    []uint64{10, 20},
		Floats:   []float64{1.25, 2.5},
		Flags:    []bool{false, true},
		Items:    []wireItem{{ID: 7, Label: "seven", Score: 7.0, OK: true}},
	}
	encoded, err := codec.Encode(sample)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}

	// Every strict prefix must fail with ErrTruncated.
	for cut := 0; cut < len(encoded); cut++ {
		if _, err := codec.Decode(encoded[:cut]); !errors.Is(err, ErrTruncated) {
			t.Fatalf("cut=%d: expected ErrTruncated, got %v", cut, err)
		}
	}

	// Trailing garbage must fail with ErrTrailingBytes.
	trailing := append(append([]byte(nil), encoded...), 0xaa)
	if _, err := codec.Decode(trailing); !errors.Is(err, ErrTrailingBytes) {
		t.Fatalf("expected ErrTrailingBytes, got %v", err)
	}

	// Payload exceeding MaxBytes must fail with ErrOversized.
	smallCodec := NewRecordWireCodecWithLimit(encodeWireRecord, decodeWireRecord, 16)
	if _, err := smallCodec.Encode(sample); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized on Encode, got %v", err)
	}
	if _, err := smallCodec.Decode(encoded); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized on Decode, got %v", err)
	}

	// Length prefix claiming > maxBytes inside a tiny buffer must fail with ErrOversized.
	var craft []byte
	craft = binary.AppendUvarint(craft, 2048)
	r := NewWireReaderWithLimit(craft, 128)
	if _, err := r.ReadString(); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized for string length prefix, got %v", err)
	}
	r = NewWireReaderWithLimit(craft, 128)
	if _, err := r.ReadBytes(); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized for bytes length prefix, got %v", err)
	}
	r = NewWireReaderWithLimit(craft, 128)
	if _, err := r.ReadFloat64s(); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized for float64s count prefix, got %v", err)
	}
	r = NewWireReaderWithLimit(craft, 128)
	if _, err := ReadSlice(r, decodeWireItem); !errors.Is(err, ErrOversized) {
		t.Fatalf("expected ErrOversized for generic slice count prefix, got %v", err)
	}

	// Count <= maxBytes but > remaining bytes must fail with ErrTruncated.
	var truncSlice []byte
	truncSlice = binary.AppendUvarint(truncSlice, 10)
	r = NewWireReaderWithLimit(truncSlice, 128)
	if _, err := r.ReadFloat64s(); !errors.Is(err, ErrTruncated) {
		t.Fatalf("expected ErrTruncated for float64s, got %v", err)
	}
	r = NewWireReaderWithLimit(truncSlice, 128)
	if _, err := ReadSlice(r, decodeWireItem); !errors.Is(err, ErrTruncated) {
		t.Fatalf("expected ErrTruncated for ReadSlice, got %v", err)
	}

	// Varint overflow (11 continuation bytes).
	overflow := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}
	r = NewWireReader(overflow)
	if _, err := r.ReadUint64(); !errors.Is(err, ErrVarintOverflow) {
		t.Fatalf("expected ErrVarintOverflow, got %v", err)
	}
	r = NewWireReader(overflow)
	if _, err := r.ReadInt64(); !errors.Is(err, ErrVarintOverflow) {
		t.Fatalf("expected ErrVarintOverflow, got %v", err)
	}

	// Invalid bool byte.
	r = NewWireReader([]byte{2})
	if _, err := r.ReadBool(); !errors.Is(err, ErrInvalidBool) {
		t.Fatalf("expected ErrInvalidBool, got %v", err)
	}

	// ReadBytes returns an independent copy.
	w := NewWireWriter(16)
	w.WriteBytes([]byte{1, 2, 3})
	buf := append([]byte(nil), w.Bytes()...)
	r = NewWireReader(buf)
	copied, err := r.ReadBytes()
	if err != nil {
		t.Fatalf("ReadBytes failed: %v", err)
	}
	copied[0] = 99
	if buf[1] == 99 {
		t.Fatalf("ReadBytes aliased the input buffer")
	}

	// Codec type and nil guards.
	if _, err := codec.Marshal("wrong-type"); !errors.Is(err, ErrWireCodecType) {
		t.Fatalf("expected ErrWireCodecType on Marshal, got %v", err)
	}
	var nilPtr *wireRecord
	if _, err := codec.Marshal(nilPtr); !errors.Is(err, ErrWireCodecType) {
		t.Fatalf("expected ErrWireCodecType on nil *T Marshal, got %v", err)
	}
	var wrongDst int
	if err := codec.Unmarshal(encoded, &wrongDst); !errors.Is(err, ErrWireCodecType) {
		t.Fatalf("expected ErrWireCodecType on Unmarshal, got %v", err)
	}
	if err := codec.Unmarshal(encoded, nilPtr); !errors.Is(err, ErrWireCodecType) {
		t.Fatalf("expected ErrWireCodecType on nil *T Unmarshal, got %v", err)
	}
	emptyCodec := NewRecordWireCodec[wireRecord](nil, nil)
	if _, err := emptyCodec.Marshal(sample); !errors.Is(err, ErrWireCodecNil) {
		t.Fatalf("expected ErrWireCodecNil on nil encode, got %v", err)
	}
	var out wireRecord
	if err := emptyCodec.Unmarshal(encoded, &out); !errors.Is(err, ErrWireCodecNil) {
		t.Fatalf("expected ErrWireCodecNil on nil decode, got %v", err)
	}
}

func TestRecordWireCodecWithQueryAndAction(t *testing.T) {
	codec := NewRecordWireCodec(encodeWireRecord, decodeWireRecord)
	reg := NewRegistry()

	q := Query[wireRecord, wireRecord](reg, "wire.echo", WithCodec(codec))
	a := Action[wireRecord, wireRecord](reg, "wire.mutate", WithCodec(codec))

	// 1. Mock transport path exercises the custom codec directly.
	var sawWireCodec bool
	ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, c Codec, in any, outPtr any) error {
		if _, ok := c.(*RecordWireCodec[wireRecord]); !ok {
			t.Fatalf("expected *RecordWireCodec, got %T", c)
		}
		sawWireCodec = true
		raw, err := c.Marshal(in)
		if err != nil {
			return err
		}
		return c.Unmarshal(raw, outPtr)
	})

	input := wireRecord{
		Signed:   -123,
		Unsigned: 456,
		Ratio:    9.5,
		Active:   true,
		Name:     "rpc-wire",
		Raw:      []byte{0xde, 0xad, 0xbe, 0xef},
		Tags:     []string{"rpc", "binary"},
	}

	gotQ, err := q.Call(ctx, input)
	if err != nil {
		t.Fatalf("QueryDef.Call failed: %v", err)
	}
	if !sawWireCodec {
		t.Fatalf("transport did not receive RecordWireCodec")
	}
	assertWireRecordEqual(t, gotQ, input)

	gotA, err := a.Call(ctx, input)
	if err != nil {
		t.Fatalf("ActionDef.Call failed: %v", err)
	}
	assertWireRecordEqual(t, gotA, input)

	// 2. End-to-end HTTP server + handler dispatch with binary RecordWireCodec.
	Handle(reg, q, func(_ context.Context, in wireRecord) (wireRecord, error) {
		in.Signed++
		in.Name += ":q"
		return in, nil
	})
	Handle(reg, a, func(_ context.Context, in wireRecord) (wireRecord, error) {
		in.Unsigned += 10
		in.Name += ":a"
		return in, nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	base := WithBaseURL(context.Background(), srv.URL)
	srvQ, err := q.Call(base, input)
	if err != nil {
		t.Fatalf("HTTP QueryDef.Call failed: %v", err)
	}
	if srvQ.Signed != input.Signed+1 || srvQ.Name != "rpc-wire:q" {
		t.Fatalf("unexpected HTTP query response: %+v", srvQ)
	}

	srvA, err := a.Call(base, input)
	if err != nil {
		t.Fatalf("HTTP ActionDef.Call failed: %v", err)
	}
	if srvA.Unsigned != input.Unsigned+10 || srvA.Name != "rpc-wire:a" {
		t.Fatalf("unexpected HTTP action response: %+v", srvA)
	}
}
