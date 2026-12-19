package grpcws

import (
	"encoding"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Codec serializes and deserializes typed RPC messages without reflection.
type Codec[T any] interface {
	Marshal(v T) ([]byte, error)
	Unmarshal(data []byte) (T, error)
}

// RawBytesCodec passes raw []byte payloads through without transformation.
type RawBytesCodec struct{}

// Marshal clones v into a new byte slice.
func (RawBytesCodec) Marshal(v []byte) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	cp := make([]byte, len(v))
	copy(cp, v)
	return cp, nil
}

// Unmarshal clones data into a new byte slice.
func (RawBytesCodec) Unmarshal(data []byte) ([]byte, error) {
	if data == nil {
		return nil, nil
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	return cp, nil
}

// StringCodec encodes and decodes UTF-8 string payloads.
type StringCodec struct{}

// Marshal converts v to UTF-8 bytes.
func (StringCodec) Marshal(v string) ([]byte, error) {
	return []byte(v), nil
}

// Unmarshal converts data bytes to string.
func (StringCodec) Unmarshal(data []byte) (string, error) {
	return string(data), nil
}

// ProtoMessage is the structural interface satisfied by vtprotobuf-style
// generated protobuf pointer types without importing reflect or protobuf.
type ProtoMessage interface {
	MarshalVT() ([]byte, error)
	UnmarshalVT([]byte) error
}

// ProtoCodec adapts any ProtoMessage type T to Codec[T] with zero reflection.
// Provide New to instantiate non-nil pointer values during Unmarshal.
type ProtoCodec[T ProtoMessage] struct {
	New func() T
}

// NewProtoCodec constructs a ProtoCodec using factory to allocate each decoded message.
func NewProtoCodec[T ProtoMessage](factory func() T) ProtoCodec[T] {
	return ProtoCodec[T]{New: factory}
}

// NewProtoStructCodec constructs a ProtoCodec for pointer type PT pointing to struct T.
func NewProtoStructCodec[T any, PT interface {
	*T
	ProtoMessage
}]() ProtoCodec[PT] {
	return ProtoCodec[PT]{New: func() PT { return new(T) }}
}

// Marshal serializes v via MarshalVT.
func (c ProtoCodec[T]) Marshal(v T) ([]byte, error) {
	return v.MarshalVT()
}

// Unmarshal allocates a new T via c.New and decodes data via UnmarshalVT.
func (c ProtoCodec[T]) Unmarshal(data []byte) (T, error) {
	if c.New == nil {
		var zero T
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: ProtoCodec.New factory is nil", nil)
	}
	dst := c.New()
	if err := dst.UnmarshalVT(data); err != nil {
		var zero T
		return zero, err
	}
	return dst, nil
}

// BinaryMessage is the structural constraint for stdlib encoding.BinaryMarshaler
// and encoding.BinaryUnmarshaler types.
type BinaryMessage interface {
	encoding.BinaryMarshaler
	encoding.BinaryUnmarshaler
}

// BinaryCodec adapts any BinaryMessage type T to Codec[T] with zero reflection.
type BinaryCodec[T BinaryMessage] struct {
	New func() T
}

// NewBinaryCodec constructs a BinaryCodec using factory to allocate each decoded message.
func NewBinaryCodec[T BinaryMessage](factory func() T) BinaryCodec[T] {
	return BinaryCodec[T]{New: factory}
}

// NewBinaryStructCodec constructs a BinaryCodec for pointer type PT pointing to struct T.
func NewBinaryStructCodec[T any, PT interface {
	*T
	BinaryMessage
}]() BinaryCodec[PT] {
	return BinaryCodec[PT]{New: func() PT { return new(T) }}
}

// Marshal serializes v via MarshalBinary.
func (c BinaryCodec[T]) Marshal(v T) ([]byte, error) {
	return v.MarshalBinary()
}

// Unmarshal allocates a new T via c.New and decodes data via UnmarshalBinary.
func (c BinaryCodec[T]) Unmarshal(data []byte) (T, error) {
	if c.New == nil {
		var zero T
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: BinaryCodec.New factory is nil", nil)
	}
	dst := c.New()
	if err := dst.UnmarshalBinary(data); err != nil {
		var zero T
		return zero, err
	}
	return dst, nil
}

// AnyCodec matches rx.Codec structurally without introducing an import dependency on rx.
type AnyCodec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, dst any) error
}

// TypedCodec matches rx.TypedCodec[T] structurally without introducing an import dependency on rx.
type TypedCodec[T any] interface {
	Encode(v T) ([]byte, error)
	Decode(data []byte) (T, error)
}

type rxCodecAdapter[T any] struct {
	c AnyCodec
}

// RXCodec wraps a framework rx.Codec (or any AnyCodec) as a typed grpcws.Codec[T].
func RXCodec[T any](c AnyCodec) Codec[T] {
	return rxCodecAdapter[T]{c: c}
}

func (a rxCodecAdapter[T]) Marshal(v T) ([]byte, error) {
	if a.c == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil rx.Codec", nil)
	}
	return a.c.Marshal(v)
}

func (a rxCodecAdapter[T]) Unmarshal(data []byte) (T, error) {
	var zero T
	if a.c == nil {
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: nil rx.Codec", nil)
	}
	if err := a.c.Unmarshal(data, &zero); err != nil {
		var empty T
		return empty, err
	}
	return zero, nil
}

type rxTypedCodecAdapter[T any] struct {
	c TypedCodec[T]
}

// RXTypedCodec wraps an rx.TypedCodec[T] (or any TypedCodec[T]) as a grpcws.Codec[T].
func RXTypedCodec[T any](c TypedCodec[T]) Codec[T] {
	return rxTypedCodecAdapter[T]{c: c}
}

func (a rxTypedCodecAdapter[T]) Marshal(v T) ([]byte, error) {
	if a.c == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil rx.TypedCodec", nil)
	}
	return a.c.Encode(v)
}

func (a rxTypedCodecAdapter[T]) Unmarshal(data []byte) (T, error) {
	if a.c == nil {
		var zero T
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: nil rx.TypedCodec", nil)
	}
	return a.c.Decode(data)
}
