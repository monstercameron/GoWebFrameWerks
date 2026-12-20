//go:build js && wasm

package anim

import (
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// releaseFakeEl records every animate call: its options, whether it was
// cancelled, and its finish handler.
type releaseFakeEl struct {
	mockElHandle
	obj  js.Value
	runs []*releaseRun
	fns  []js.Func
}

type releaseRun struct {
	anim      js.Value
	fill      string
	composite string
	keys      []string
	cancelled int
}

func (e *releaseFakeEl) RawJS() (any, bool) { return e.obj, true }

func newReleaseFakeEl(t *testing.T) *releaseFakeEl {
	t.Helper()
	e := &releaseFakeEl{mockElHandle: *newMockElHandle(view.Rect{})}
	g := js.Global()
	e.obj = g.Get("Object").New()
	animate := js.FuncOf(func(_ js.Value, args []js.Value) any {
		run := &releaseRun{anim: g.Get("Object").New()}
		if o := args[1]; o.Get("fill").Type() == js.TypeString {
			run.fill = o.Get("fill").String()
		}
		if o := args[1]; o.Get("composite").Type() == js.TypeString {
			run.composite = o.Get("composite").String()
		}
		keys := g.Get("Object").Call("keys", args[0].Index(0))
		for i := 0; i < keys.Length(); i++ {
			run.keys = append(run.keys, keys.Index(i).String())
		}
		cancel := js.FuncOf(func(js.Value, []js.Value) any { run.cancelled++; return nil })
		reverse := js.FuncOf(func(js.Value, []js.Value) any { return nil })
		e.fns = append(e.fns, cancel, reverse)
		run.anim.Set("cancel", cancel)
		run.anim.Set("reverse", reverse)
		e.runs = append(e.runs, run)
		return run.anim
	})
	e.fns = append(e.fns, animate)
	e.obj.Set("animate", animate)
	t.Cleanup(func() {
		for _, f := range e.fns {
			f.Release()
		}
	})
	return e
}

func (r *releaseRun) finish() { r.anim.Get("onfinish").Invoke(js.Undefined()) }

func newReleaseWasmState(el *releaseFakeEl, reduced bool) *presenceState {
	return &presenceState{
		tr:         Slide(SlideUp, WithDuration(100*time.Millisecond)),
		phaseSig:   rx.New(PhaseEntering),
		mountedSig: rx.New(true),
		el:         el,
		reduced:    reduced,
	}
}

func TestPresenceWasmEnterComposesAndIsReleased(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, false)
	st.startEnter()
	if len(el.runs) != 1 {
		t.Fatalf("animate calls: got %d, want 1", len(el.runs))
	}
	run := el.runs[0]
	for _, k := range run.keys {
		if k == "transform" {
			t.Errorf("enter keyframe sets transform: it would replace the caller's placement")
		}
	}
	if run.fill != "none" {
		t.Errorf("enter fill: got %q, want %q", run.fill, "none")
	}
	if run.cancelled != 0 {
		t.Fatalf("enter cancelled before finishing")
	}
	run.finish()
	if run.cancelled != 1 {
		t.Errorf("finished enter: got %d JS cancels, want 1", run.cancelled)
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
}

func TestPresenceWasmExitHoldsThenReopenReleases(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, false)
	st.phaseSig.Set(PhaseEntered)
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true")
	}
	exit := el.runs[0]
	if exit.fill != "forwards" {
		t.Errorf("exit fill: got %q, want %q", exit.fill, "forwards")
	}
	st.reverseToEnter()
	exit.finish()
	if exit.cancelled != 1 {
		t.Errorf("reversed exit after finish: got %d JS cancels, want 1", exit.cancelled)
	}
	if !st.mountedSig.Peek() {
		t.Errorf("reopen unmounted the element")
	}
}

func TestPresenceWasmExitNotCancelledOnFinish(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, false)
	st.phaseSig.Set(PhaseEntered)
	st.startExit()
	exit := el.runs[0]
	exit.finish()
	if exit.cancelled != 0 {
		t.Errorf("finished exit was cancelled: it must hold its end state until removal")
	}
	if st.mountedSig.Peek() {
		t.Errorf("element still mounted after exit finished")
	}
}

func TestPresenceWasmReducedMotionStartsNothing(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, true)
	st.startEnter()
	if len(el.runs) != 0 {
		t.Errorf("reduced motion started %d animations, want 0", len(el.runs))
	}
}
