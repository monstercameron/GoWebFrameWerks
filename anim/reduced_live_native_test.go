//go:build !js || !wasm

package anim

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

func newLiveState() *presenceState {
	return &presenceState{
		tr:         Slide(SlideUp, WithDuration(240*time.Millisecond)),
		phaseSig:   rx.New(PhaseEntering),
		mountedSig: rx.New(true),
		el:         newMockElHandle(view.Rect{}),
	}
}

func TestPresenceReduceWhileEntering(t *testing.T) {
	st := newLiveState()
	st.startEnter()
	anim := st.anim
	if anim == nil {
		t.Fatalf("enter animation: got nil, want running")
	}
	st.setReduced(true)
	if !anim.Canceled() {
		t.Errorf("running enter: got still playing, want cancelled")
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
	if !st.mountedSig.Peek() {
		t.Errorf("entering content: got unmounted, want visible")
	}
	anim.Finish()
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase after late finish: got %v, want %v", got, PhaseEntered)
	}
}

func TestPresenceReduceWhileExitingUnmountsOnce(t *testing.T) {
	st := newLiveState()
	st.phaseSig.Set(PhaseEntered)
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true")
	}
	anim := st.anim

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	unmounts := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if !st.mountedSig.Get(tr) {
			unmounts++
		}
	})

	st.setReduced(true)
	st.setReduced(true)
	anim.Finish()
	if !anim.Canceled() {
		t.Errorf("running exit: got still playing, want cancelled")
	}
	if got := st.phaseSig.Peek(); got != PhaseExited {
		t.Errorf("phase: got %v, want %v", got, PhaseExited)
	}
	if st.mountedSig.Peek() {
		t.Errorf("exiting content: got mounted, want unmounted")
	}
	if unmounts != 1 {
		t.Errorf("unmounts: got %d, want 1", unmounts)
	}
}

func TestPresenceReversalThenReduce(t *testing.T) {
	st := newLiveState()
	st.phaseSig.Set(PhaseEntered)
	st.startExit()
	exit := st.anim
	st.reverseToEnter()
	st.setReduced(true)
	exit.Finish()
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
	if !st.mountedSig.Peek() {
		t.Errorf("reversed content: got unmounted, want visible")
	}
	if !exit.Canceled() {
		t.Errorf("reversed exit: got still applied, want cancelled")
	}
}

func TestPresenceReduceFollowsSignalAndDisposal(t *testing.T) {
	tests := []struct {
		name        string
		dispose     bool
		wantPhase   Phase
		wantCancels bool
	}{
		{"live signal settles", false, PhaseEntered, true},
		{"disposed owner is left alone", true, PhaseEntering, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sig := rx.New(false)
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)
			ctx = WithReducedMotion(ctx, sig)
			st := newLiveState()
			st.watchMotion(ctx)
			st.startEnter()
			anim := st.anim
			if tc.dispose {
				owner.Dispose()
			}
			sig.Set(true)
			if got := anim.Canceled(); got != tc.wantCancels {
				t.Errorf("cancelled: got %v, want %v", got, tc.wantCancels)
			}
			if got := st.phaseSig.Peek(); got != tc.wantPhase {
				t.Errorf("phase: got %v, want %v", got, tc.wantPhase)
			}
		})
	}
}

func TestPresenceRestoringMotionDoesNotReplay(t *testing.T) {
	st := newLiveState()
	st.startEnter()
	st.setReduced(true)
	st.setReduced(false)
	if st.anim != nil {
		t.Errorf("restored motion: got a new animation, want none")
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
}

func TestFLIPReduceSettlesMovesAndExits(t *testing.T) {
	st := newFLIPState(FLIPOpts{
		Enter: &Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}},
		Exit:  &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}},
	})
	entering := newMockElHandle(view.Rect{})
	leaving := newMockElHandle(view.Rect{})
	st.onRowMount("in", entering)
	st.onRowMount("out", leaving)
	done := 0
	if !st.onRowExit("out", leaving, func() { done++ }) {
		t.Fatalf("onRowExit: got false, want true")
	}
	enter := st.activeAnims["in"]
	exit := st.exiting["out"].anim
	moving := &graphics.AnimationHandle{}
	st.trackActive("mv", moving)

	st.setReduced(true)
	st.setReduced(true)
	exit.Finish()
	if done != 1 {
		t.Errorf("exit done calls: got %d, want 1", done)
	}
	for name, a := range map[string]*graphics.AnimationHandle{"enter": enter, "exit": exit, "move": moving} {
		if !a.Canceled() {
			t.Errorf("%s animation: got still playing, want cancelled", name)
		}
	}
	if len(st.activeAnims) != 0 || len(st.exiting) != 0 {
		t.Errorf("tracked work: got %d active and %d exiting, want none", len(st.activeAnims), len(st.exiting))
	}
	st.setReduced(false)
	if len(st.activeAnims) != 0 || done != 1 {
		t.Errorf("restored motion replayed work: active %d, done %d", len(st.activeAnims), done)
	}
}

func TestFLIPReduceSignalReachesRunningRows(t *testing.T) {
	sig := rx.New(false)
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	st := newFLIPState(FLIPOpts{Enter: &Transition{Enter: []Keyframe{{"opacity": "0"}, {"opacity": "1"}}}})
	st.initMotion(WithReducedMotion(ctx, sig))
	st.onRowMount("a", newMockElHandle(view.Rect{}))
	enter := st.activeAnims["a"]
	sig.Set(true)
	if !enter.Canceled() {
		t.Errorf("row enter: got still playing, want cancelled")
	}
}
