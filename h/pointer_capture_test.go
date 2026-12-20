package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// captureFake is a mounted element handle that records pointer capture per pointer ID.
type captureFake struct {
	*fakeDOMNode
	connected bool
	captured  map[int]bool
}

func (c *captureFake) IsConnected() bool { return c.connected }

func (c *captureFake) SetPointerCapture(id int) bool {
	if !c.connected {
		return false
	}
	c.captured[id] = true
	return true
}

func (c *captureFake) ReleasePointerCapture(id int) { delete(c.captured, id) }

func (c *captureFake) HasPointerCapture(id int) bool { return c.captured[id] }

var _ view.PointerCaptureHandle = (*captureFake)(nil)

func TestElRefPointerCapture(t *testing.T) {
	type step func(ref *ElRef) bool
	tests := []struct {
		name      string
		connected bool
		unbind    bool
		set       step
		want      bool
	}{
		{"set on mounted element", true, false, func(r *ElRef) bool { return r.SetPointerCapture(1) }, true},
		{"set on detached element", false, false, func(r *ElRef) bool { return r.SetPointerCapture(1) }, false},
		{"set after unmount", true, true, func(r *ElRef) bool { return r.SetPointerCapture(1) }, false},
		{"has after set", true, false, func(r *ElRef) bool {
			r.SetPointerCapture(7)
			return r.HasPointerCapture(7)
		}, true},
		{"has other pointer is false", true, false, func(r *ElRef) bool {
			r.SetPointerCapture(7)
			return r.HasPointerCapture(8)
		}, false},
		{"has after release is false", true, false, func(r *ElRef) bool {
			r.SetPointerCapture(7)
			r.ReleasePointerCapture(7)
			return r.HasPointerCapture(7)
		}, false},
		{"release unheld pointer is no-op", true, false, func(r *ElRef) bool {
			r.ReleasePointerCapture(9)
			return r.HasPointerCapture(9)
		}, false},
		{"has detached element is false", false, false, func(r *ElRef) bool { return r.HasPointerCapture(1) }, false},
		{"nil ref is safe", true, false, func(r *ElRef) bool {
			var nilRef *ElRef
			nilRef.ReleasePointerCapture(1)
			return nilRef.SetPointerCapture(1) || nilRef.HasPointerCapture(1)
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &captureFake{fakeDOMNode: newFakeDOMNode("div", nil), connected: tc.connected, captured: map[int]bool{}}
			ref := &ElRef{}
			ref.Bind(fake)
			if tc.unbind {
				ref.Bind(nil)
			}
			if got := tc.set(ref); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestElRefPointerCaptureWithoutPlatformSupport(t *testing.T) {
	ref := &ElRef{}
	ref.Bind(newFakeDOMNode("div", nil))
	if ref.SetPointerCapture(1) {
		t.Fatal("got capture granted, want false without PointerCaptureHandle")
	}
	if ref.HasPointerCapture(1) {
		t.Fatal("got capture held, want false without PointerCaptureHandle")
	}
	ref.ReleasePointerCapture(1)
}
