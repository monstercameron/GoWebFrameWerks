package telemetry

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"unicode/utf8"
)

// FrameCap is how many of its newest frames a WebSocket entry keeps.
const FrameCap = 200

// Subprotocol and tunnel header size of the gRPC-WS v1 framing. rpc/grpcws is
// in the framework module, which the CLI module does not require, so the few
// bytes needed to name a frame are decoded here; the tests pin the layout.
const (
	grpcwsSubprotocol = "grpc-ws.v1"
	grpcwsHeaderSize  = 10
	grpcwsLPMSize     = 5
)

// WebSocket frame directions.
const (
	// DirSent is a frame the page sent.
	DirSent = "sent"
	// DirReceived is a frame the page received.
	DirReceived = "received"
)

// WSFrame is one WebSocket message. Payload is kept redacted and returned only
// when the caller asks for bodies.
type WSFrame struct {
	// Seq numbers frames across a session; pass the newest as sinceFrame.
	Seq  uint64 `json:"seq"`
	Time string `json:"time"`
	Dir  string `json:"dir"`
	// Opcode is text, binary, close or control.
	Opcode string `json:"opcode"`
	// Size is the frame's payload size in bytes.
	Size int `json:"size"`
	// Type is the gRPC-WS frame type: open, data, halfClose, trailers, reset, ping or pong.
	Type     string `json:"type,omitempty"`
	StreamID uint32 `json:"streamId,omitempty"`
	// Method is the gRPC method of the stream the frame belongs to.
	Method string `json:"method,omitempty"`
	// Status is the gRPC status code of a trailers or reset frame.
	Status  *int   `json:"status,omitempty"`
	Payload string `json:"payload,omitempty"`
}

var grpcwsTypes = [...]string{1: "open", 2: "data", 3: "halfClose", 4: "trailers", 5: "reset", 6: "ping", 7: "pong"}

// decodeFrame describes one protocol frame. opcode and data come from
// Network.webSocketFrameSent or Received: text for opcode 1, base64 otherwise.
// grpc selects gRPC-WS decoding, and methods remembers each stream's method.
func decodeFrame(opcode int, data string, grpc bool, methods map[uint32]string) WSFrame {
	switch opcode {
	case 1:
		return WSFrame{Opcode: "text", Size: len(data), Payload: RedactBody(data)}
	case 2:
	case 8:
		return WSFrame{Opcode: "close", Size: len(data)}
	default:
		return WSFrame{Opcode: "control", Size: len(data)}
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return WSFrame{Opcode: "binary", Size: base64.StdEncoding.DecodedLen(len(data))}
	}
	f := WSFrame{Opcode: "binary", Size: len(raw)}
	if !grpc {
		f.Payload = jsonPayload(raw)
		return f
	}
	if len(raw) < grpcwsHeaderSize || int(binary.BigEndian.Uint32(raw[6:10])) != len(raw)-grpcwsHeaderSize {
		return f
	}
	typ := int(raw[4])
	if typ <= 0 || typ >= len(grpcwsTypes) {
		return f
	}
	f.Type, f.StreamID = grpcwsTypes[typ], binary.BigEndian.Uint32(raw[:4])
	body := raw[grpcwsHeaderSize:]
	switch f.Type {
	case "open":
		// [method length 2][method][deadline 8][metadata]. The metadata can
		// carry credentials and is never reported.
		if len(body) >= 2 {
			if n := int(binary.BigEndian.Uint16(body)); len(body) >= 2+n {
				methods[f.StreamID] = Truncate(string(body[2:2+n]), maxURLBytes)
			}
		}
	case "data":
		// One length-prefixed message; a compressed one is only sized.
		if len(body) >= grpcwsLPMSize && body[0] == 0 {
			f.Payload = jsonPayload(body[grpcwsLPMSize:])
		}
	case "trailers":
		// [status 4][message length 2][message][metadata]
		if len(body) >= 6 {
			code := int(binary.BigEndian.Uint32(body))
			f.Status = &code
			if n := int(binary.BigEndian.Uint16(body[4:])); len(body) >= 6+n {
				f.Payload = Truncate(RedactText(string(body[6:6+n])), maxTextBytes)
			}
		}
	case "reset":
		if len(body) >= 4 {
			code := int(binary.BigEndian.Uint32(body))
			f.Status = &code
		}
	}
	f.Method = methods[f.StreamID]
	if f.Type == "trailers" || f.Type == "reset" {
		delete(methods, f.StreamID)
	}
	return f
}

// jsonPayload returns a binary payload only when it is JSON, which can be
// redacted by key. Other binary formats are not reported: a secret inside them
// could not be found.
func jsonPayload(b []byte) string {
	if len(b) == 0 || !utf8.Valid(b) || !json.Valid(b) {
		return ""
	}
	return RedactBody(string(b))
}
