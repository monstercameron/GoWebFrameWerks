//go:build js && wasm

package anim

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// replayFakeEl is a JS element whose animate records each run and whether it
// was cancelled; focus and value writes are counted as touches.
type replayFakeEl struct {
	mockElHandle
	obj       js.Value
	runs      int
	cancelled int
	touched   int
	fns       []js.Func
}

func (e *replayFakeEl) RawJS() (any, bool) { return e.obj, true }

func newReplayFakeEl(t *testing.T) *replayFakeEl {
	t.Helper()
	e := &replayFakeEl{mockElHandle: *newMockElHandle(view.Rect{})}
	g := js.Global()
	e.obj = g.Get("Object").New()
	animate := js.FuncOf(func(js.Value, []js.Value) any {
		e.runs++
		a := g.Get("Object").New()
		cancel := js.FuncOf(func(js.Value, []js.Value) any { e.cancelled++; return nil })
		e.fns = append(e.fns, cancel)
		a.Set("cancel", cancel)
		return a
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

func TestReplayWasmRunsCancelsAndCleansUp(t *testing.T) {
	el := newReplayFakeEl(t)
	trigger := rx.New(0)
	reduced := rx.New(false)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx = WithReducedMotion(ctx, reduced)

	item := Replay(trigger.Get, Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}}, ReplayOnMount())
	item.(view.MountHook).Fn(ctx, el)
	if el.runs != 1 {
		t.Fatalf("mount runs: got %d, want 1", el.runs)
	}
	trigger.Set(1)
	trigger.Set(2)
	if el.runs != 3 || el.cancelled != 2 {
		t.Fatalf("after two changes: got runs=%d cancelled=%d, want 3 and 2", el.runs, el.cancelled)
	}
	reduced.Set(true)
	if el.cancelled != 3 {
		t.Fatalf("live switch to reduced: got cancelled=%d, want 3", el.cancelled)
	}
	trigger.Set(3)
	reduced.Set(false)
	if el.runs != 3 {
		t.Fatalf("runs while reduced or on return: got %d, want 3", el.runs)
	}
	trigger.Set(4)
	if el.runs != 4 {
		t.Fatalf("runs after full motion: got %d, want 4", el.runs)
	}
	owner.Dispose()
	if el.cancelled != 4 {
		t.Fatalf("owner disposal: got cancelled=%d, want 4", el.cancelled)
	}
	trigger.Set(5)
	if el.runs != 4 || el.touched != 0 {
		t.Fatalf("after dispose: got runs=%d touched=%d, want 4 and 0", el.runs, el.touched)
	}
}
