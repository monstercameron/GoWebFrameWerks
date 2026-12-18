// Package grpcws implements native gRPC tunneled over WebSockets with
// binary stream multiplexing, standard 5-byte gRPC Length-Prefixed Message
// (LPM) framing, zero-reflection generic codecs, and an HTTP/2 upstream
// gRPC proxy bridge.
//
// The client and wire layers share one portable API across native Go and
// js/wasm without importing reflect, fmt, regexp, encoding/json, or net/http
// on WebAssembly builds.
package grpcws

import (
	"context"
	"encoding"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	// Subprotocol is the WebSocket subprotocol negotiated by grpcws tunnels.
	Subprotocol = "grpc-ws.v1"

	// DefaultMaxMessageBytes is the default 4 MiB per-message LPM payload cap.
	DefaultMaxMessageBytes = 4 << 20

	// DefaultMaxConcurrentStreams is the default per-connection cap on active multiplexed streams.
	DefaultMaxConcurrentStreams = 128

	// DefaultMaxStreamQueueBytes is the default 4 MiB per-stream inbound queue cap.
	DefaultMaxStreamQueueBytes = 4 << 20

	// FrameHeaderSize is the fixed 10-byte binary tunnel header size:
	// [streamID: 4B BE][frameType: 1B][flags: 1B][len: 4B BE].
	FrameHeaderSize = 10

	lpmHeaderSize       = 5
	lpmFlagUncompressed = 0x00
	lpmFlagCompressed   = 0x01
)

// Code represents a canonical gRPC status code (0..16).
type Code uint32

const (
	// OK indicates the RPC completed successfully.
	OK Code = 0
	// Canceled indicates the operation was canceled (typically by the caller).
	Canceled Code = 1
	// Unknown indicates an unknown or non-status error.
	Unknown Code = 2
	// InvalidArgument indicates the client specified an invalid argument.
	InvalidArgument Code = 3
	// DeadlineExceeded indicates the operation expired before completion.
	DeadlineExceeded Code = 4
	// NotFound indicates a requested entity was not found.
	NotFound Code = 5
	// AlreadyExists indicates an entity attempted to be created already exists.
	AlreadyExists Code = 6
	// PermissionDenied indicates the caller does not have permission.
	PermissionDenied Code = 7
	// ResourceExhausted indicates a resource or quota limit was exceeded.
	ResourceExhausted Code = 8
	// FailedPrecondition indicates the system is not in the required state.
	FailedPrecondition Code = 9
	// Aborted indicates the operation was aborted (e.g., concurrency conflict).
	Aborted Code = 10
	// OutOfRange indicates the operation was attempted past the valid range.
	OutOfRange Code = 11
	// Unimplemented indicates the operation is not implemented or supported.
	Unimplemented Code = 12
	// Internal indicates an internal invariant failure or panic.
	Internal Code = 13
	// Unavailable indicates the service is currently unavailable.
	Unavailable Code = 14
	// DataLoss indicates unrecoverable data loss or corruption.
	DataLoss Code = 15
	// Unauthenticated indicates missing or invalid authentication credentials.
	Unauthenticated Code = 16
)

// String returns the canonical gRPC name of c.
func (c Code) String() string {
	switch c {
	case OK:
		return "OK"
	case Canceled:
		return "Canceled"
	case Unknown:
		return "Unknown"
	case InvalidArgument:
		return "InvalidArgument"
	case DeadlineExceeded:
		return "DeadlineExceeded"
	case NotFound:
		return "NotFound"
	case AlreadyExists:
		return "AlreadyExists"
	case PermissionDenied:
		return "PermissionDenied"
	case ResourceExhausted:
		return "ResourceExhausted"
	case FailedPrecondition:
		return "FailedPrecondition"
	case Aborted:
		return "Aborted"
	case OutOfRange:
		return "OutOfRange"
	case Unimplemented:
		return "Unimplemented"
	case Internal:
		return "Internal"
	case Unavailable:
		return "Unavailable"
	case DataLoss:
		return "DataLoss"
	case Unauthenticated:
		return "Unauthenticated"
	default:
		return "Code(" + strconv.FormatUint(uint64(c), 10) + ")"
	}
}

// HTTPStatus maps c to the canonical HTTP status code per gRPC-over-HTTP conventions.
func (c Code) HTTPStatus() int {
	switch c {
	case OK:
		return 200
	case Canceled:
		return 499
	case Unknown:
		return 500
	case InvalidArgument:
		return 400
	case DeadlineExceeded:
		return 504
	case NotFound:
		return 404
	case AlreadyExists:
		return 409
	case PermissionDenied:
		return 403
	case ResourceExhausted:
		return 429
	case FailedPrecondition:
		return 400
	case Aborted:
		return 409
	case OutOfRange:
		return 400
	case Unimplemented:
		return 501
	case Internal:
		return 500
	case Unavailable:
		return 503
	case DataLoss:
		return 500
	case Unauthenticated:
		return 401
	default:
		return 500
	}
}

// CodeFromHTTPStatus maps an HTTP status code to the nearest canonical gRPC Code.
func CodeFromHTTPStatus(status int) Code {
	switch status {
	case 200:
		return OK
	case 400:
		return InvalidArgument
	case 401:
		return Unauthenticated
	case 403:
		return PermissionDenied
	case 404:
		return NotFound
	case 409:
		return Aborted
	case 429:
		return ResourceExhausted
	case 499:
		return Canceled
	case 501:
		return Unimplemented
	case 503:
		return Unavailable
	case 504:
		return DeadlineExceeded
	case 500:
		return Internal
	default:
		return Unknown
	}
}

// Status represents a gRPC completion status with Code, Message, and optional Trailers.
type Status struct {
	Code     Code
	Message  string
	Trailers Metadata
}

// NewStatus constructs a *Status error for code and message.
func NewStatus(code Code, message string) *Status {
	return &Status{
		Code:    code,
		Message: message,
	}
}

// NewStatusWithTrailers constructs a *Status error carrying response trailers.
func NewStatusWithTrailers(code Code, message string, trailers Metadata) *Status {
	return &Status{
		Code:     code,
		Message:  message,
		Trailers: trailers.Clone(),
	}
}

// Error implements the error interface.
func (s *Status) Error() string {
	if s == nil {
		return ""
	}
	if s.Message == "" {
		return "rpc error: code = " + s.Code.String()
	}
	return "rpc error: code = " + s.Code.String() + " desc = " + s.Message
}

// HTTPStatus returns the HTTP status code corresponding to s.Code.
func (s *Status) HTTPStatus() int {
	if s == nil {
		return 200
	}
	return s.Code.HTTPStatus()
}

// FromError converts err into a *Status. The boolean reports whether err was nil
// or already a *Status.
func FromError(err error) (*Status, bool) {
	if err == nil {
		return &Status{Code: OK}, true
	}
	var st *Status
	if errors.As(err, &st) && st != nil {
		return st, true
	}
	if errors.Is(err, context.Canceled) {
		return &Status{Code: Canceled, Message: err.Error()}, false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Status{Code: DeadlineExceeded, Message: err.Error()}, false
	}
	var fwErr *errcode.Error
	if errors.As(err, &fwErr) && fwErr != nil {
		switch fwErr.Code {
		case errcode.RPCTooLarge:
			return &Status{Code: ResourceExhausted, Message: fwErr.Error()}, false
		case errcode.RPCTimeout:
			return &Status{Code: DeadlineExceeded, Message: fwErr.Error()}, false
		case errcode.RPCBadRequest:
			return &Status{Code: InvalidArgument, Message: fwErr.Error()}, false
		case errcode.RPCCSRF:
			return &Status{Code: PermissionDenied, Message: fwErr.Error()}, false
		case errcode.RPCUnregistered:
			return &Status{Code: Unimplemented, Message: fwErr.Error()}, false
		case errcode.RPCInternal:
			return &Status{Code: Internal, Message: fwErr.Error()}, false
		}
	}
	return &Status{Code: Unknown, Message: err.Error()}, false
}

// Metadata stores case-normalized gRPC header and trailer key-value pairs.
type Metadata map[string][]string

// MD creates a normalized clone of m with lowercase ASCII keys.
func MD(m map[string][]string) Metadata {
	if len(m) == 0 {
		return nil
	}
	out := make(Metadata, len(m))
	for k, vals := range m {
		lk := toLowerASCII(k)
		if lk == "" {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[lk] = append(out[lk], cp...)
	}
	return out
}

// Pairs constructs Metadata from alternating key/value string pairs.
// It panics with errcode.RPCBadRequest if len(kv) is odd.
func Pairs(kv ...string) Metadata {
	if len(kv)%2 != 0 {
		panic(errcode.New(errcode.RPCBadRequest, "grpcws: Pairs requires an even number of arguments", nil))
	}
	if len(kv) == 0 {
		return nil
	}
	out := make(Metadata, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		out.Append(kv[i], kv[i+1])
	}
	return out
}

// Get returns the slice of values associated with key k (case-insensitive).
func (md Metadata) Get(k string) []string {
	if len(md) == 0 {
		return nil
	}
	return md[toLowerASCII(k)]
}

// Append appends values to key k (normalized to lowercase ASCII).
func (md Metadata) Append(k string, vals ...string) {
	if md == nil || len(vals) == 0 {
		return
	}
	lk := toLowerASCII(k)
	if lk == "" {
		return
	}
	md[lk] = append(md[lk], vals...)
}

// Set replaces all values for key k (normalized to lowercase ASCII).
func (md Metadata) Set(k string, vals ...string) {
	if md == nil {
		return
	}
	lk := toLowerASCII(k)
	if lk == "" {
		return
	}
	cp := make([]string, len(vals))
	copy(cp, vals)
	md[lk] = cp
}

// Clone returns a deep copy of md.
func (md Metadata) Clone() Metadata {
	if len(md) == 0 {
		return nil
	}
	out := make(Metadata, len(md))
	for k, vals := range md {
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

type outgoingMDKey struct{}
type incomingMDKey struct{}
type trailerHolderKey struct{}

// WithOutgoingMetadata returns a context carrying a merged copy of md for
// outbound client RPCs.
func WithOutgoingMetadata(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(md) == 0 {
		return ctx
	}
	existing, _ := OutgoingMetadata(ctx)
	merged := existing.Clone()
	if merged == nil {
		merged = make(Metadata, len(md))
	}
	for k, vals := range md {
		merged.Append(k, vals...)
	}
	return context.WithValue(ctx, outgoingMDKey{}, merged)
}

// OutgoingMetadata extracts outbound Metadata from ctx, if present.
func OutgoingMetadata(ctx context.Context) (Metadata, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(outgoingMDKey{}).(Metadata)
	if !ok || len(md) == 0 {
		return nil, false
	}
	return md, true
}

// WithIncomingMetadata returns a context carrying incoming Metadata for server handlers.
func WithIncomingMetadata(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(md) == 0 {
		return ctx
	}
	return context.WithValue(ctx, incomingMDKey{}, md.Clone())
}

// IncomingMetadata extracts incoming Metadata from ctx, if present.
func IncomingMetadata(ctx context.Context) (Metadata, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(incomingMDKey{}).(Metadata)
	if !ok || len(md) == 0 {
		return nil, false
	}
	return md, true
}

type trailerHolder struct {
	mu sync.Mutex
	md Metadata
}

func (h *trailerHolder) add(md Metadata) {
	if h == nil || len(md) == 0 {
		return
	}
	h.mu.Lock()
	if h.md == nil {
		h.md = make(Metadata, len(md))
	}
	for k, vals := range md {
		h.md.Append(k, vals...)
	}
	h.mu.Unlock()
}

func (h *trailerHolder) snapshot() Metadata {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	out := h.md.Clone()
	h.mu.Unlock()
	return out
}

func withTrailerHolder(ctx context.Context) (context.Context, *trailerHolder) {
	h := &trailerHolder{}
	return context.WithValue(ctx, trailerHolderKey{}, h), h
}

// SetTrailer attaches trailing Metadata to the active server RPC context.
func SetTrailer(ctx context.Context, md Metadata) {
	if ctx == nil || len(md) == 0 {
		return
	}
	if h, ok := ctx.Value(trailerHolderKey{}).(*trailerHolder); ok && h != nil {
		h.add(md)
	}
}

// EncodeLPM encodes msg into a standard 5-byte gRPC Length-Prefixed Message
// ([compressed: 1B][length: 4B BE][payload]).
func EncodeLPM(msg []byte, compress bool) ([]byte, error) {
	payload := msg
	flag := byte(lpmFlagUncompressed)
	if compress {
		var err error
		payload, err = gzipCompress(msg)
		if err != nil {
			return nil, errcode.New(errcode.RPCInternal, "grpcws: gzip compress failed", err)
		}
		flag = lpmFlagCompressed
	}
	if uint64(len(payload)) > 0xffffffff {
		return nil, errcode.New(errcode.RPCTooLarge, "grpcws: LPM payload exceeds uint32 max", nil)
	}
	out := make([]byte, lpmHeaderSize+len(payload))
	out[0] = flag
	putUint32BE(out[1:5], uint32(len(payload)))
	copy(out[5:], payload)
	return out, nil
}

// DecodeLPM decodes one standard 5-byte gRPC Length-Prefixed Message from buf,
// enforcing maxBytes (defaulting to DefaultMaxMessageBytes when <= 0).
func DecodeLPM(buf []byte, maxBytes int) (payload []byte, compressed bool, consumed int, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxMessageBytes
	}
	if len(buf) < lpmHeaderSize {
		return nil, false, 0, io.ErrUnexpectedEOF
	}
	switch buf[0] {
	case lpmFlagUncompressed:
		compressed = false
	case lpmFlagCompressed:
		compressed = true
	default:
		return nil, false, 0, errcode.New(errcode.RPCBadRequest, "grpcws: invalid LPM compression flag", nil)
	}
	msgLen := uint32BE(buf[1:5])
	if uint64(msgLen) > uint64(maxBytes) {
		return nil, false, 0, errcode.New(errcode.RPCTooLarge, "grpcws: LPM frame exceeds max message bytes", nil)
	}
	total := lpmHeaderSize + int(msgLen)
	if len(buf) < total {
		return nil, false, 0, io.ErrUnexpectedEOF
	}
	raw := buf[lpmHeaderSize:total]
	if !compressed {
		out := make([]byte, len(raw))
		copy(out, raw)
		return out, false, total, nil
	}
	decompressed, err := gzipDecompress(raw, maxBytes)
	if err != nil {
		return nil, true, 0, err
	}
	return decompressed, true, total, nil
}

// FrameType identifies the multiplexed tunnel frame type.
type FrameType uint8

const (
	// FrameOpen opens a new RPC stream with method, deadline, and metadata.
	FrameOpen FrameType = 1
	// FrameData carries a 5-byte gRPC LPM message payload.
	FrameData FrameType = 2
	// FrameHalfClose indicates the client finished sending request messages.
	FrameHalfClose FrameType = 3
	// FrameTrailers carries terminal gRPC status code, message, and trailers.
	FrameTrailers FrameType = 4
	// FrameReset cancels an active stream immediately.
	FrameReset FrameType = 5
	// FramePing is a tunnel keepalive ping.
	FramePing FrameType = 6
	// FramePong is a tunnel keepalive pong.
	FramePong FrameType = 7
)

// String returns the human-readable name of t.
func (t FrameType) String() string {
	switch t {
	case FrameOpen:
		return "FrameOpen"
	case FrameData:
		return "FrameData"
	case FrameHalfClose:
		return "FrameHalfClose"
	case FrameTrailers:
		return "FrameTrailers"
	case FrameReset:
		return "FrameReset"
	case FramePing:
		return "FramePing"
	case FramePong:
		return "FramePong"
	default:
		return "FrameType(" + strconv.FormatUint(uint64(t), 10) + ")"
	}
}

// Frame represents one multiplexed binary tunnel frame.
type Frame struct {
	StreamID uint32
	Type     FrameType
	Flags    uint8
	Payload  []byte
}

// EncodeFrame serializes f into a 10-byte header followed by f.Payload.
func EncodeFrame(f Frame) ([]byte, error) {
	if uint64(len(f.Payload)) > 0xffffffff {
		return nil, errcode.New(errcode.RPCTooLarge, "grpcws: tunnel frame payload too large", nil)
	}
	out := make([]byte, FrameHeaderSize+len(f.Payload))
	putUint32BE(out[0:4], f.StreamID)
	out[4] = byte(f.Type)
	out[5] = f.Flags
	putUint32BE(out[6:10], uint32(len(f.Payload)))
	copy(out[FrameHeaderSize:], f.Payload)
	return out, nil
}

// DecodeFrame parses a single binary tunnel frame from b, enforcing maxPayload.
func DecodeFrame(b []byte, maxPayload int) (Frame, error) {
	if maxPayload <= 0 {
		maxPayload = DefaultMaxMessageBytes + 64*1024
	}
	if len(b) < FrameHeaderSize {
		return Frame{}, errcode.New(errcode.RPCBadRequest, "grpcws: truncated tunnel frame header", nil)
	}
	streamID := uint32BE(b[0:4])
	ftype := FrameType(b[4])
	flags := b[5]
	plen := uint32BE(b[6:10])
	if uint64(plen) > uint64(maxPayload) {
		return Frame{}, errcode.New(errcode.RPCTooLarge, "grpcws: tunnel frame exceeds max payload", nil)
	}
	if len(b) != FrameHeaderSize+int(plen) {
		return Frame{}, errcode.New(errcode.RPCBadRequest, "grpcws: tunnel frame length mismatch", nil)
	}
	var payload []byte
	if plen > 0 {
		payload = make([]byte, plen)
		copy(payload, b[FrameHeaderSize:])
	}
	return Frame{
		StreamID: streamID,
		Type:     ftype,
		Flags:    flags,
		Payload:  payload,
	}, nil
}

// OpenPayload carries the stream initialization metadata for FrameOpen.
type OpenPayload struct {
	Method     string
	DeadlineMs int64
	Metadata   Metadata
}

// EncodeOpenPayload encodes p into binary FrameOpen payload bytes.
func EncodeOpenPayload(p OpenPayload) ([]byte, error) {
	if len(p.Method) > 0xffff {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: method name too long", nil)
	}
	mdBytes := encodeMetadataBytes(p.Metadata)
	out := make([]byte, 0, 2+len(p.Method)+8+len(mdBytes))
	out = appendUint16BE(out, uint16(len(p.Method)))
	out = append(out, p.Method...)
	out = appendUint64BE(out, uint64(p.DeadlineMs))
	out = append(out, mdBytes...)
	return out, nil
}

// DecodeOpenPayload parses binary FrameOpen payload bytes.
func DecodeOpenPayload(b []byte) (OpenPayload, error) {
	if len(b) < 2 {
		return OpenPayload{}, errcode.New(errcode.RPCBadRequest, "grpcws: truncated open payload", nil)
	}
	mLen := int(uint16BE(b[0:2]))
	off := 2
	if len(b) < off+mLen+8 {
		return OpenPayload{}, errcode.New(errcode.RPCBadRequest, "grpcws: truncated open method or deadline", nil)
	}
	method := string(b[off : off+mLen])
	off += mLen
	deadlineMs := int64(uint64BE(b[off : off+8]))
	off += 8
	md, err := decodeMetadataBytes(b[off:])
	if err != nil {
		return OpenPayload{}, err
	}
	return OpenPayload{
		Method:     method,
		DeadlineMs: deadlineMs,
		Metadata:   md,
	}, nil
}

// TrailersPayload carries the terminal gRPC status and trailers for FrameTrailers.
type TrailersPayload struct {
	Code     Code
	Message  string
	Trailers Metadata
}

// EncodeTrailersPayload encodes p into binary FrameTrailers payload bytes.
func EncodeTrailersPayload(p TrailersPayload) ([]byte, error) {
	msg := p.Message
	if len(msg) > 0xffff {
		msg = msg[:0xffff]
	}
	mdBytes := encodeMetadataBytes(p.Trailers)
	out := make([]byte, 0, 4+2+len(msg)+len(mdBytes))
	out = appendUint32BE(out, uint32(p.Code))
	out = appendUint16BE(out, uint16(len(msg)))
	out = append(out, msg...)
	out = append(out, mdBytes...)
	return out, nil
}

// DecodeTrailersPayload parses binary FrameTrailers payload bytes.
func DecodeTrailersPayload(b []byte) (TrailersPayload, error) {
	if len(b) < 6 {
		return TrailersPayload{}, errcode.New(errcode.RPCBadRequest, "grpcws: truncated trailers payload", nil)
	}
	code := Code(uint32BE(b[0:4]))
	msgLen := int(uint16BE(b[4:6]))
	off := 6
	if len(b) < off+msgLen {
		return TrailersPayload{}, errcode.New(errcode.RPCBadRequest, "grpcws: truncated trailers message", nil)
	}
	msg := string(b[off : off+msgLen])
	off += msgLen
	md, err := decodeMetadataBytes(b[off:])
	if err != nil {
		return TrailersPayload{}, err
	}
	return TrailersPayload{
		Code:     code,
		Message:  msg,
		Trailers: md,
	}, nil
}

// EncodeResetPayload encodes a cancellation status code for FrameReset.
func EncodeResetPayload(code Code) []byte {
	var b [4]byte
	putUint32BE(b[:], uint32(code))
	return b[:]
}

// DecodeResetPayload extracts the status code from FrameReset payload bytes.
func DecodeResetPayload(b []byte) Code {
	if len(b) < 4 {
		return Canceled
	}
	return Code(uint32BE(b[:4]))
}

func encodeMetadataBytes(md Metadata) []byte {
	if len(md) == 0 {
		return []byte{0, 0}
	}
	count := len(md)
	if count > 0xffff {
		count = 0xffff
	}
	out := make([]byte, 0, 64)
	out = appendUint16BE(out, uint16(count))
	written := 0
	for k, vals := range md {
		if written >= count {
			break
		}
		written++
		lk := toLowerASCII(k)
		if len(lk) > 0xffff {
			lk = lk[:0xffff]
		}
		out = appendUint16BE(out, uint16(len(lk)))
		out = append(out, lk...)
		vc := len(vals)
		if vc > 0xffff {
			vc = 0xffff
		}
		out = appendUint16BE(out, uint16(vc))
		for i := 0; i < vc; i++ {
			v := vals[i]
			if len(v) > 0xffff {
				v = v[:0xffff]
			}
			out = appendUint16BE(out, uint16(len(v)))
			out = append(out, v...)
		}
	}
	return out
}

func decodeMetadataBytes(b []byte) (Metadata, error) {
	if len(b) == 0 {
		return nil, nil
	}
	if len(b) < 2 {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata count", nil)
	}
	count := int(uint16BE(b[0:2]))
	off := 2
	if count == 0 {
		return nil, nil
	}
	md := make(Metadata, count)
	for i := 0; i < count; i++ {
		if len(b) < off+2 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata key length", nil)
		}
		kLen := int(uint16BE(b[off : off+2]))
		off += 2
		if len(b) < off+kLen+2 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata key", nil)
		}
		k := toLowerASCII(string(b[off : off+kLen]))
		off += kLen
		vCount := int(uint16BE(b[off : off+2]))
		off += 2
		vals := make([]string, 0, vCount)
		for j := 0; j < vCount; j++ {
			if len(b) < off+2 {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata value length", nil)
			}
			vLen := int(uint16BE(b[off : off+2]))
			off += 2
			if len(b) < off+vLen {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: truncated metadata value", nil)
			}
			vals = append(vals, string(b[off:off+vLen]))
			off += vLen
		}
		if k != "" {
			md[k] = append(md[k], vals...)
		}
	}
	return md, nil
}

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

func toLowerASCII(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func mergeMetadata(dst, src Metadata) Metadata {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(Metadata, len(src))
	}
	for k, vals := range src {
		dst.Append(k, vals...)
	}
	return dst
}

func validateWSURL(raw string) error {
	if raw == "" {
		return errcode.New(errcode.RPCBadRequest, "grpcws: empty WebSocket URL", nil)
	}
	lower := toLowerASCII(raw)
	if strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://") {
		return nil
	}
	// Allow relative paths in browser environments (e.g. "/_fw/grpc-ws") if they
	// do not contain a dangerous scheme.
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return nil
	}
	return errcode.New(errcode.RPCBadRequest, "grpcws: invalid WebSocket URL scheme", nil)
}

func isValidFullMethod(method string) bool {
	if len(method) == 0 || method[0] != '/' {
		return false
	}
	rest := method[1:]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 || slash >= len(rest)-1 {
		return false
	}
	svc := rest[:slash]
	rpc := rest[slash+1:]
	if strings.IndexByte(rpc, '/') >= 0 {
		return false
	}
	if strings.Contains(method, "..") {
		return false
	}
	return isSafeMethodSegment(svc) && isSafeMethodSegment(rpc)
}

func isSafeMethodSegment(seg string) bool {
	if len(seg) == 0 {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func putUint32BE(b []byte, v uint32) {
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

func uint32BE(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func uint16BE(b []byte) uint16 {
	return uint16(b[0])<<8 | uint16(b[1])
}

func uint64BE(b []byte) uint64 {
	return uint64(b[0])<<56 | uint64(b[1])<<48 | uint64(b[2])<<40 | uint64(b[3])<<32 |
		uint64(b[4])<<24 | uint64(b[5])<<16 | uint64(b[6])<<8 | uint64(b[7])
}

func appendUint16BE(dst []byte, v uint16) []byte {
	return append(dst, byte(v>>8), byte(v))
}

func appendUint32BE(dst []byte, v uint32) []byte {
	return append(dst, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

func appendUint64BE(dst []byte, v uint64) []byte {
	return append(dst,
		byte(v>>56), byte(v>>48), byte(v>>40), byte(v>>32),
		byte(v>>24), byte(v>>16), byte(v>>8), byte(v),
	)
}
