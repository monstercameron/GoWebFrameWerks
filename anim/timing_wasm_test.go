//go:build js && wasm

package anim

import (
	"context"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// recordAnimateDOM installs a document whose elements record the timing
// options passed to animate. The returned slice holds {duration, easing} pairs.
func recordAnimateDOM(t *testing.T) *[][2]any {
	t.Helper()
	g := js.Global()
	prev := g.Get("document")
	var got [][2]any
	doc := g.Get("Object").New()
	doc.Set("createElement", js.FuncOf(func(js.Value, []js.Value) any {
		div := g.Get("Object").New()
		div.Set("animate", js.FuncOf(func(_ js.Value, args []js.Value) any {
			got = append(got, [2]any{args[1].Get("duration").Float(), args[1].Get("easing").String()})
			return g.Get("Object").New()
		}))
		return div
	}))
	g.Set("document", doc)
	t.Cleanup(func() { g.Set("document", prev) })
	return &got
}

func TestPresenceEnterExitTimingWasm(t *testing.T) {
	got := recordAnimateDOM(t)
	tr := combineInOut(
		Fade(WithDuration(240*time.Millisecond), WithEasing("ease-out")),
		Fade(WithDuration(120*time.Millisecond), WithEasing("ease-in")),
	)
	st := &presenceState{
		tr:         tr,
		phaseSig:   rx.New(PhaseEntered),
		mountedSig: rx.New(true),
		el:         newMockElHandle(view.Rect{}),
	}
	_, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	st.startEnter()
	st.startExit()
	st.startEnter() // rapid reversal keeps the enter timing
	want := [][2]any{{240.0, "ease-out"}, {120.0, "ease-in"}, {240.0, "ease-out"}}
	if len(*got) != len(want) {
		t.Fatalf("animate calls = %v, want %v", *got, want)
	}
	for i := range want {
		if (*got)[i] != want[i] {
			t.Errorf("animate call %d = %v, want %v", i, (*got)[i], want[i])
		}
	}
}
