package sim

import (
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
)

func TestSaveRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		seed    uint64
		rush    bool
		seconds int64
	}{
		{"fresh", 1, false, 0},
		{"early service", 5, false, 900},
		{"busy mid service", 42, true, 3 * 3600},
		{"long evening", 9, false, 6 * 3600},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, s := playService(t, tc.seed, tc.rush, tc.seconds)
			var out wire.Writer
			w.Encode(&out)
			s.Encode(&out)
			text := out.Text()

			in := wire.NewReader(text)
			w2, err := pos.Decode(in)
			if err != nil {
				t.Fatalf("pos.Decode: %v", err)
			}
			s2, err := Decode(in)
			if err != nil {
				t.Fatalf("sim.Decode: %v", err)
			}
			w2.Menu = w.Menu
			// Dirty marks describe a consumer, not the service.
			w.Changes, w2.Changes = pos.Changes{}, pos.Changes{}
			if w.Digest() != w2.Digest() {
				t.Errorf("world digest: got %x, want %x", w2.Digest(), w.Digest())
			}
			if !reflect.DeepEqual(w, w2) {
				t.Error("decoded world differs from the original")
			}
			if !reflect.DeepEqual(s, s2) {
				t.Error("decoded simulation differs from the original")
			}
			// Playing on from the decoded copy must match playing on from the original.
			s.Step(w, 600)
			s2.Step(w2, 600)
			if w.Digest() != w2.Digest() {
				t.Errorf("after 10 more minutes: got %x, want %x", w2.Digest(), w.Digest())
			}
		})
	}
}

func TestDecodeRejectsDamage(t *testing.T) {
	w := pos.NewWorld(menu.Default())
	var out wire.Writer
	w.Encode(&out)
	text := out.Text()
	tests := []struct{ name, text string }{
		{"truncated", text[:len(text)/2]},
		{"not a save", "hello world!"},
		{"empty", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := pos.Decode(wire.NewReader(tc.text)); err == nil {
				t.Error("got nil error, want a decode failure")
			}
		})
	}
}
