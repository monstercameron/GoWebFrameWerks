//go:build js && wasm

package graphics

import (
	"syscall/js"
	"testing"
	"time"
)

// bugfixFakeAnimDOM installs a minimal document whose elements support animate,
// and returns a function that fires onfinish on the most recent animation. It
// restores the previous global document when the test ends.
func bugfixFakeAnimDOM(t *testing.T) (fire func()) {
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
			t.Fatalf("no animation was started")
		}
		last.Get("onfinish").Invoke(js.Undefined())
	}
}

// TestBugfixUnstartedAnimationFinishes covers an animation whose element cannot
// animate: it runs on a detached element, so OnFinish fires when that animation
// finishes instead of never.
func TestBugfixUnstartedAnimationFinishes(t *testing.T) {
	cases := []struct {
		name string
		el   any
	}{
		{name: "undefined", el: js.Undefined()},
		{name: "null", el: js.Null()},
		{name: "no animate method", el: js.Global().Get("Object").New()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fire := bugfixFakeAnimDOM(t)
			h := Animate(tc.el, []Keyframe{{"opacity": "0"}}, AnimOptions{Duration: 10 * time.Millisecond})
			ran := 0
			h.OnFinish(func() { ran++ })
			if ran != 0 {
				t.Fatalf("OnFinish ran before the animation finished: got %d, want 0", ran)
			}
			fire()
			if ran != 1 {
				t.Fatalf("OnFinish callback runs after finish: got %d, want 1", ran)
			}
		})
	}
}

// TestBugfixUnstartedAnimationNoDOM checks that without any document the handle
// stays closed and never invokes OnFinish, as before.
func TestBugfixUnstartedAnimationNoDOM(t *testing.T) {
	g := js.Global()
	prev := g.Get("document")
	g.Set("document", js.Undefined())
	t.Cleanup(func() { g.Set("document", prev) })
	h := Animate(js.Undefined(), nil, AnimOptions{})
	h.OnFinish(func() { t.Fatalf("OnFinish ran without a DOM") })
}
