//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// leadingThrottleInterval is the 300 ms window from issue #52.
const leadingThrottleInterval = 300 * time.Millisecond

func TestLeadingThrottleControlledInterval(t *testing.T) {
	start := time.Unix(1, 0)
	tests := []struct {
		name    string
		lastRun time.Time // zero means no accepted activation yet
		at      time.Duration
		want    bool
	}{
		{"first activation", time.Time{}, 0, true},
		{"50ms", start, 50 * time.Millisecond, false},
		{"299ms", start, 299 * time.Millisecond, false},
		{"300ms boundary", start, 300 * time.Millisecond, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := leadingThrottleAllows(tc.lastRun, start.Add(tc.at), leadingThrottleInterval)
			if got != tc.want {
				t.Fatalf("leadingThrottleAllows at %v = %v, want %v", tc.at, got, tc.want)
			}
		})
	}
}

// leadingFixture wires buttons to a fresh event manager whose clock the test
// controls. The owner is returned so tests can dispose it mid-window.
type leadingFixture struct {
	d     *fakeDOM
	ctx   context.Context
	owner *rx.Owner
	em    *eventManager
	now   time.Time
}

func newLeadingFixture(t *testing.T) *leadingFixture {
	t.Helper()
	d := newFakeDOM(t)
	ctx, owner := rx.NewRootContext(jsutil.WithDispatchScope(context.Background()))
	t.Cleanup(owner.Dispose)
	rt := newWasmRuntime(&App{}, owner)
	rt.events.install()
	f := &leadingFixture{d: d, ctx: ctx, owner: owner, em: rt.events, now: time.Unix(1, 0)}
	rt.events.clock = func() time.Time { return f.now }
	return f
}

func (f *leadingFixture) button(t *testing.T, fn func(view.EventData)) js.Value {
	t.Helper()
	btn := f.d.doc.Call("createElement", "button")
	f.d.body.Call("appendChild", btn)
	f.em.attachHandler(f.ctx, btn, view.EventHandler{
		Event:       "click",
		Fn:          fn,
		Throttle:    leadingThrottleInterval,
		LeadingOnly: true,
	})
	return btn
}

// activate dispatches a click at offset from the fixture's start. A keyboard
// activation of a button also produces a click, with detail 0.
func (f *leadingFixture) activate(btn js.Value, offset time.Duration, keyboard bool) {
	f.now = time.Unix(1, 0).Add(offset)
	var props map[string]any
	if keyboard {
		props = map[string]any{"detail": 0}
	}
	f.d.dispatch(btn, "click", true, props)
}

func TestLeadingThrottleDispatchBoundaries(t *testing.T) {
	f := newLeadingFixture(t)
	var calls []time.Duration
	btn := f.button(t, func(view.EventData) { calls = append(calls, f.now.Sub(time.Unix(1, 0))) })

	// Activations at 0, 50, 299 and 300 ms: only 0 and 300 are delivered.
	for _, at := range []time.Duration{0, 50, 299, 300} {
		f.activate(btn, at*time.Millisecond, false)
	}
	// Time advancing with no activation must not replay anything.
	f.now = f.now.Add(time.Second)
	if want := []time.Duration{0, 300 * time.Millisecond}; !equalDurations(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}

	// The window is anchored at the last accepted call (300 ms), so 500 ms is
	// dropped and 600 ms is accepted.
	f.activate(btn, 500*time.Millisecond, false)
	f.activate(btn, 600*time.Millisecond, false)
	if want := []time.Duration{0, 300 * time.Millisecond, 600 * time.Millisecond}; !equalDurations(calls, want) {
		t.Fatalf("after 500/600ms calls = %v, want %v", calls, want)
	}
}

func TestLeadingThrottleKeyboardActivation(t *testing.T) {
	f := newLeadingFixture(t)
	var n int
	btn := f.button(t, func(view.EventData) { n++ })

	f.activate(btn, 0, true)
	f.activate(btn, 50*time.Millisecond, true)
	f.activate(btn, 300*time.Millisecond, false)
	if n != 2 {
		t.Fatalf("keyboard and pointer activations delivered %d calls, want 2", n)
	}
}

func TestLeadingThrottleIndependentButtons(t *testing.T) {
	f := newLeadingFixture(t)
	var a, b int
	first := f.button(t, func(view.EventData) { a++ })
	second := f.button(t, func(view.EventData) { b++ })

	f.activate(first, 0, false)
	f.activate(second, 50*time.Millisecond, false)
	f.activate(first, 100*time.Millisecond, false)
	f.activate(second, 60*time.Millisecond, false)
	if a != 1 || b != 1 {
		t.Fatalf("calls = (a=%d, b=%d), want (a=1, b=1)", a, b)
	}
}

func TestLeadingThrottleDisposalInWindow(t *testing.T) {
	f := newLeadingFixture(t)
	var n int
	btn := f.button(t, func(view.EventData) { n++ })

	f.activate(btn, 0, false)
	f.owner.Dispose()
	f.activate(btn, 300*time.Millisecond, false)
	if n != 1 {
		t.Fatalf("calls after disposal = %d, want 1 (the call before disposal only)", n)
	}
}

func equalDurations(got, want []time.Duration) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
