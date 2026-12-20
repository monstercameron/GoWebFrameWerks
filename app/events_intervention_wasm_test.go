//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// listenersOf returns the listeners of type event registered on node, as
// (passive, found) pairs in registration order.
func listenersOf(node js.Value, event string) []bool {
	var out []bool
	ls := node.Get("_listeners")
	for i := 0; i < ls.Length(); i++ {
		l := ls.Index(i)
		if l.Get("type").String() == event {
			out = append(out, l.Get("passive").Bool())
		}
	}
	return out
}

func TestInterventionEventPreventIsNonPassive(t *testing.T) {
	tests := []struct {
		name        string
		event       string
		prevent     bool
		wantDoc     int
		wantElement []bool
	}{
		{"wheel with Prevent", "wheel", true, 0, []bool{false}},
		{"touchstart with Prevent", "touchstart", true, 0, []bool{false}},
		{"touchmove with Prevent", "touchmove", true, 0, []bool{false}},
		{"wheel without Prevent stays delegated", "wheel", false, 1, nil},
		{"touchmove without Prevent stays delegated", "touchmove", false, 1, nil},
		{"click with Prevent stays delegated", "click", true, 1, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			ctx, owner := rx.NewRootContext(jsutil.WithDispatchScope(context.Background()))
			t.Cleanup(owner.Dispose)
			rt := newWasmRuntime(&App{}, owner)
			rt.events.install()
			el := d.doc.Call("createElement", "div")
			d.body.Call("appendChild", el)
			rt.events.attachHandler(ctx, el, view.EventHandler{
				Event: tc.event, Fn: func(view.EventData) {}, Prevent: tc.prevent,
			})
			if got := len(listenersOf(d.doc, tc.event)); got != tc.wantDoc {
				t.Errorf("document listeners for %s = %d, want %d", tc.event, got, tc.wantDoc)
			}
			got := listenersOf(el, tc.event)
			if len(got) != len(tc.wantElement) {
				t.Fatalf("element listeners for %s = %v, want %v", tc.event, got, tc.wantElement)
			}
			for i := range got {
				if got[i] != tc.wantElement[i] {
					t.Errorf("element listener %d passive = %v, want %v", i, got[i], tc.wantElement[i])
				}
			}
		})
	}
}
