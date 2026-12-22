//go:build js && wasm

package anim

import (
	"slices"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDelayReachesTheBrowser(t *testing.T) {
	g := js.Global()
	prev := g.Get("document")
	defer g.Set("document", prev)
	var got []string
	doc := g.Get("Object").New()
	doc.Set("createElement", js.FuncOf(func(js.Value, []js.Value) any {
		div := g.Get("Object").New()
		div.Set("animate", js.FuncOf(func(_ js.Value, args []js.Value) any {
			d := args[1].Get("delay")
			got = append(got, args[1].Get("fill").String()+" "+g.Call("String", d).String())
			return g.Get("Object").New()
		}))
		return div
	}))
	g.Set("document", doc)

	tr := Fade(WithDelay(80*time.Millisecond), WithExitDelay(1500*time.Microsecond))
	st := &presenceState{tr: tr, phaseSig: rx.New(PhaseEntered), mountedSig: rx.New(true), el: newMockElHandle(view.Rect{})}
	st.startEnter()
	st.startExit()
	plain := Fade()
	st = &presenceState{tr: plain, phaseSig: rx.New(PhaseEntered), mountedSig: rx.New(true), el: newMockElHandle(view.Rect{})}
	st.startEnter()
	fl := newFLIPState(FLIPOpts{Enter: &tr, Exit: &tr})
	fl.onRowMount("a", newMockElHandle(view.Rect{}))
	fl.onRowExit("a", newMockElHandle(view.Rect{}), func() {})
	want := []string{"backwards 80", "forwards 1.5", "none undefined", "both 80", "forwards 1.5"}
	if !slices.Equal(got, want) {
		t.Fatalf("fill and delay = %q, want %q", got, want)
	}
}
