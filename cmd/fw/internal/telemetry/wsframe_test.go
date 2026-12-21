package telemetry

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

// tunnel builds a grpc-ws.v1 frame: stream ID, type, flags, length, payload.
func tunnel(stream uint32, typ byte, payload []byte) string {
	b := binary.BigEndian.AppendUint32(nil, stream)
	b = append(b, typ, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(payload)))
	return base64.StdEncoding.EncodeToString(append(b, payload...))
}

func TestDecodeGRPCFrames(t *testing.T) {
	open := binary.BigEndian.AppendUint16(nil, 4)
	open = append(open, "/s/M"...)
	open = append(open, make([]byte, 8)...)
	open = append(open, "authorization SECRETMETA"...)
	message := []byte(`{"token":"SECRETBODY","q":"hi"}`)
	data := binary.BigEndian.AppendUint32([]byte{0}, uint32(len(message)))
	data = append(data, message...)
	trailers := binary.BigEndian.AppendUint32(nil, 7)
	trailers = binary.BigEndian.AppendUint16(trailers, 6)
	trailers = append(trailers, "denied"...)

	methods := map[uint32]string{}
	for _, tc := range []struct {
		name, data, kind, method, payload string
	}{
		{"open", tunnel(3, 1, open), "open", "/s/M", ""},
		{"data", tunnel(3, 2, data), "data", "/s/M", "[REDACTED]"},
		{"compressed data", tunnel(3, 2, append([]byte{1, 0, 0, 0, 1}, 'x')), "data", "/s/M", ""},
		{"trailers", tunnel(3, 4, trailers), "trailers", "/s/M", "denied"},
		{"after the stream ended", tunnel(3, 3, nil), "halfClose", "", ""},
		{"unknown type", tunnel(3, 99, nil), "", "", ""},
		{"not a tunnel frame", base64.StdEncoding.EncodeToString([]byte("abc")), "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decodeFrame(2, tc.data, true, methods)
			if f.Type != tc.kind || f.Method != tc.method || f.Size == 0 {
				t.Fatalf("frame = %+v, want type %q method %q and a size", f, tc.kind, tc.method)
			}
			if tc.payload == "" && f.Payload != "" || !strings.Contains(f.Payload, tc.payload) {
				t.Errorf("payload = %q, want %q", f.Payload, tc.payload)
			}
			if strings.Contains(f.Payload, "SECRET") {
				t.Errorf("payload %q holds a secret", f.Payload)
			}
		})
	}
}

func TestDecodePlainFrames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opcode  int
		data    string
		want    string
		payload bool
	}{
		{"text", 1, `{"password":"SECRET"}`, "text", true},
		{"binary json", 2, base64.StdEncoding.EncodeToString([]byte(`{"a":1}`)), "binary", true},
		{"opaque binary", 2, base64.StdEncoding.EncodeToString([]byte{0, 1, 2}), "binary", false},
		{"close", 8, "x", "close", false},
		{"ping", 9, "", "control", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := decodeFrame(tc.opcode, tc.data, false, map[uint32]string{})
			if f.Opcode != tc.want || (f.Payload != "") != tc.payload || strings.Contains(f.Payload, "SECRET") {
				t.Errorf("frame = %+v, want opcode %s, payload %v and no secret", f, tc.want, tc.payload)
			}
		})
	}
}

func TestStoreFramesRingAndShape(t *testing.T) {
	s := NewStore()
	s.BeginRequest("ws", NetworkEntry{Method: "WS", URL: "ws://h/x", Type: "WebSocket"}, 0, true)
	s.AddFrame("unknown", DirSent, 1, "ignored")
	for range FrameCap + 5 {
		s.AddFrame("ws", DirSent, 1, "hello")
	}
	res := s.Network(NetworkQuery{})
	e := res.Entries[0]
	if len(e.Frames) != FrameCap || e.FramesDropped != 5 || res.LastFrameSeq != FrameCap+5 || e.Frames[0].Payload != "" {
		t.Fatalf("got %d frames, %d dropped, last %d, want %d, 5, %d and no payload", len(e.Frames), e.FramesDropped, res.LastFrameSeq, FrameCap, FrameCap+5)
	}
	// A socket older than since is still returned when it has newer frames.
	res = s.Network(NetworkQuery{Since: res.LastSeq, SinceFrame: res.LastFrameSeq - 1, IncludeBodies: true})
	if len(res.Entries) != 1 || len(res.Entries[0].Frames) != 1 || res.Entries[0].Frames[0].Payload != "hello" {
		t.Fatalf("got %+v, want the socket with its one new frame", res.Entries)
	}
	if res = s.Network(NetworkQuery{Since: res.LastSeq, SinceFrame: res.LastFrameSeq}); len(res.Entries) != 0 {
		t.Errorf("got %+v, want nothing new", res.Entries)
	}
}

func TestSanitizeNetworkDropsPageFrames(t *testing.T) {
	res := NetworkResult{Entries: []NetworkEntry{{URL: "http://h/x", Frames: []WSFrame{{Payload: "SECRET"}}}}}
	SanitizeNetwork(&res)
	if res.Entries[0].Frames != nil {
		t.Errorf("frames = %v, want none from a page", res.Entries[0].Frames)
	}
}
