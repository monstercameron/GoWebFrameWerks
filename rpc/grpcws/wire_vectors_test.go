package grpcws

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestFrameGoldenVectors(t *testing.T) {
	tests := []struct {
		name  string
		frame Frame
		wire  string
	}{
		{"open empty", Frame{StreamID: 1, Type: FrameOpen}, "00000001010000000000"},
		{"data payload", Frame{StreamID: 0x01020304, Type: FrameData, Flags: 2, Payload: []byte{0, 0xff}}, "0102030402020000000200ff"},
		{"half close", Frame{StreamID: 7, Type: FrameHalfClose}, "00000007030000000000"},
		{"trailers", Frame{StreamID: 9, Type: FrameTrailers, Payload: []byte{0, 0, 0, 0}}, "0000000904000000000400000000"},
		{"reset", Frame{StreamID: 11, Type: FrameReset, Payload: []byte{0, 0, 0, 1}}, "0000000b05000000000400000001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := hex.DecodeString(tt.wire)
			if err != nil {
				t.Fatal(err)
			}
			got, err := EncodeFrame(tt.frame)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("got %x, want %x", got, want)
			}
			decoded, err := DecodeFrame(want, 1024)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.StreamID != tt.frame.StreamID || decoded.Type != tt.frame.Type || decoded.Flags != tt.frame.Flags || !bytes.Equal(decoded.Payload, tt.frame.Payload) {
				t.Fatalf("got %#v, want %#v", decoded, tt.frame)
			}
		})
	}
}
