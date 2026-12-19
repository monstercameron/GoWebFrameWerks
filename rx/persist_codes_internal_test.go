package rx

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Each persist sentinel carries a canonical FW-RX-PERSIST-* code, so callers can
// match it with errors.As and errors.Is stays true for the same sentinel.
func TestPersistSentinelsCarryCanonicalCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want errcode.Code
	}{
		{name: "nil codec", err: errPersistNilCodec, want: errcode.RXPersistNilCodec},
		{name: "nil loader", err: errPersistNilLoader, want: errcode.RXPersistNilLoader},
		{name: "nil bag", err: errPersistNilBag, want: errcode.RXPersistNilBag},
		{name: "wire format", err: errPersistWireFormat, want: errcode.RXPersistWire},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ce *errcode.Error
			if !errors.As(tc.err, &ce) {
				t.Fatalf("got error %T without a coded *errcode.Error, want code %s", tc.err, tc.want)
			}
			if ce.Code != tc.want {
				t.Fatalf("got code %s, want %s", ce.Code, tc.want)
			}
			if !errors.Is(tc.err, tc.err) {
				t.Fatalf("errors.Is lost the sentinel identity for %s", tc.want)
			}
		})
	}
}
