package grpcws

import (
	"io"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
