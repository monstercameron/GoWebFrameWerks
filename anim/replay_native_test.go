//go:build !js || !wasm

package anim

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

// replayEl records any call that could move focus or touch the value.
type replayEl struct {
	mockElHandle
	touched int
}

func (e *replayEl) Focus()  { e.touched++ }
func (e *replayEl) Blur()   { e.touched++ }
func (e *replayEl) Select() { e.touched++ }

type replayRig struct {
	t       *testing.T
	ctx     context.Context
	owner   *rx.Owner
	trigger *rx.Signal[int]
	reduced *rx.Signal[bool]
	el      *replayEl
	runs    []*graphics.AnimationHandle
}

func newReplayRig(t *testing.T, opts ...ReplayOption) *replayRig {
	t.Helper()
	r := &replayRig{t: t, trigger: rx.New(0), reduced: rx.New(false), el: &replayEl{mockElHandle: *newMockElHandle(view.Rect{})}}
	ctx, owner := rx.NewRootContext(context.Background())
	r.ctx, r.owner = WithReducedMotion(ctx, r.reduced), owner
	t.Cleanup(owner.Dispose)

	var cfg replayConfig
	for _, o := range opts {
		o(&cfg)
	}
	st := &replayState[int]{
		effect: Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}},
		cfg:    cfg,
		animate: func(any, []Keyframe, graphics.AnimOptions) *graphics.AnimationHandle {
			a := &graphics.AnimationHandle{}
			r.runs = append(r.runs, a)
			return a
		},
	}
	st.item(r.trigger.Get).(view.MountHook).Fn(r.ctx, r.el)
	return r
}

func TestReplayRunsPerTriggerChange(t *testing.T) {
	tests := []struct {
		name    string
		opts    []ReplayOption
		changes int
		want    int
	}{
		{"no mount run", nil, 3, 3},
		{"mount run plus changes", []ReplayOption{ReplayOnMount()}, 3, 4},
		{"mount only", []ReplayOption{ReplayOnMount()}, 0, 1},
		{"nothing", nil, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newReplayRig(t, tc.opts...)
			for i := 1; i <= tc.changes; i++ {
				r.trigger.Set(i)
			}
			if got := len(r.runs); got != tc.want {
				t.Fatalf("runs: got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestReplayCancelsPreviousRun(t *testing.T) {
	r := newReplayRig(t)
	r.trigger.Set(1)
	r.trigger.Set(2)
	if !r.runs[0].Canceled() {
		t.Fatalf("first run canceled: got false, want true")
	}
	if r.runs[1].Canceled() {
		t.Fatalf("second run canceled: got true, want false")
	}
}

func TestReplayFinishedRunIsNotCancelled(t *testing.T) {
	r := newReplayRig(t)
	r.trigger.Set(1)
	r.runs[0].Finish()
	r.trigger.Set(2)
	if r.runs[0].Canceled() {
		t.Fatalf("finished run canceled: got true, want false")
	}
}

func TestReplayOwnerDisposalCancelsAndStops(t *testing.T) {
	r := newReplayRig(t)
	r.trigger.Set(1)
	r.owner.Dispose()
	if !r.runs[0].Canceled() {
		t.Fatalf("run canceled on dispose: got false, want true")
	}
	r.trigger.Set(2)
	if got := len(r.runs); got != 1 {
		t.Fatalf("runs after dispose: got %d, want 1", got)
	}
}

func TestReplayReducedMotion(t *testing.T) {
	r := newReplayRig(t, ReplayOnMount())
	r.trigger.Set(1)
	if got := len(r.runs); got != 2 {
		t.Fatalf("runs before reduced: got %d, want 2", got)
	}
	r.reduced.Set(true)
	if !r.runs[1].Canceled() {
		t.Fatalf("live switch to reduced canceled the run: got false, want true")
	}
	r.trigger.Set(2)
	if got := len(r.runs); got != 2 {
		t.Fatalf("runs while reduced: got %d, want 2", got)
	}
	r.reduced.Set(false)
	if got := len(r.runs); got != 2 {
		t.Fatalf("leaving reduced replayed old events: got %d runs, want 2", got)
	}
	r.trigger.Set(3)
	if got := len(r.runs); got != 3 {
		t.Fatalf("runs after full motion returns: got %d, want 3", got)
	}
}

func TestReplayReducedAtMountSkipsMountRun(t *testing.T) {
	reduced := rx.New(true)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	n := 0
	st := &replayState[int]{
		effect: Transition{Enter: []Keyframe{{"opacity": "0"}}},
		cfg:    replayConfig{onMount: true},
		animate: func(any, []Keyframe, graphics.AnimOptions) *graphics.AnimationHandle {
			n++
			return &graphics.AnimationHandle{}
		},
	}
	st.item(nil).(view.MountHook).Fn(WithReducedMotion(ctx, reduced), newMockElHandle(view.Rect{}))
	if n != 0 {
		t.Fatalf("mount run under reduced motion: got %d, want 0", n)
	}
}

func TestReplayLeavesFocusAndValueAlone(t *testing.T) {
	r := newReplayRig(t, ReplayOnMount())
	r.trigger.Set(1)
	r.trigger.Set(2)
	if r.el.touched != 0 {
		t.Fatalf("focus/blur/select calls: got %d, want 0", r.el.touched)
	}
}

func TestReplayItemIsMountHookOnly(t *testing.T) {
	if _, ok := Replay(rx.New(0).Get, Transition{}).(view.MountHook); !ok {
		t.Fatalf("Replay item: got non-MountHook, want MountHook (renders nothing in SSR)")
	}
}
