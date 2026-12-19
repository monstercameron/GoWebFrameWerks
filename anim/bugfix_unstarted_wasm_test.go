//go:build js && wasm

package anim

import (
	"context"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixUnstartedFakeDOM installs a document whose elements support animate
// and returns a function that fires onfinish on the most recent animation.
func bugfixUnstartedFakeDOM(t *testing.T) (fire func()) {
	t.Helper()
	g := js.Global()
	prev := g.Get("document")
	var last js.Value
	doc := g.Get("Object").New()
	doc.Set("createElement", js.FuncOf(func(js.Value, []js.Value) any {
		div := g.Get("Object").New()
		div.Set("animate", js.FuncOf(func(js.Value, []js.Value) any {
			last = g.Get("Object").New()
			return last
		}))
		return div
	}))
	g.Set("document", doc)
	t.Cleanup(func() { g.Set("document", prev) })
	return func() {
		if last.IsUndefined() || last.IsNull() {
			t.Fatalf("no exit animation was started")
		}
		last.Get("onfinish").Invoke(js.Undefined())
	}
}

// TestBugfixUnstartedPresenceExitCompletes covers Presence exit when the element
// cannot animate: the exit must still finish and unmount the element.
func TestBugfixUnstartedPresenceExitCompletes(t *testing.T) {
	fire := bugfixUnstartedFakeDOM(t)
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	mounted := rx.New(true)
	st := &presenceState{
		tr:         Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, Duration: 100 * time.Millisecond},
		phaseSig:   rx.New(PhaseEntered),
		mountedSig: mounted,
		el:         newMockElHandle(view.Rect{}),
	}
	unmounted := make(chan struct{}, 1)
	rx.WatchSync(ctx, func(t *rx.Track) {
		if !mounted.Get(t) {
			select {
			case unmounted <- struct{}{}:
			default:
			}
		}
	})
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true (exit animation requested)")
	}
	fire()
	select {
	case <-unmounted:
	default:
		t.Fatalf("presence exit did not unmount after the animation finished")
	}
}

// TestBugfixUnstartedFLIPExitCompletes covers the FLIP row exit when the row
// cannot animate: done must run once the exit finishes.
func TestBugfixUnstartedFLIPExitCompletes(t *testing.T) {
	fire := bugfixUnstartedFakeDOM(t)
	fst := newFLIPState(FLIPOpts{
		Exit: &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}},
	})
	done := 0
	if !fst.onRowExit("r1", newMockElHandle(view.Rect{Width: 10, Height: 10}), func() { done++ }) {
		t.Fatalf("onRowExit: got false, want true")
	}
	fire()
	if done != 1 {
		t.Fatalf("FLIP done calls: got %d, want 1", done)
	}
}
