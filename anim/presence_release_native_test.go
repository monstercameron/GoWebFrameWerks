//go:build !js || !wasm

package anim

import (
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func newReleaseState(reduced bool) *presenceState {
	return &presenceState{
		tr:         Scale(WithDuration(100 * time.Millisecond)),
		phaseSig:   rx.New(PhaseEntering),
		mountedSig: rx.New(true),
		el:         newMockElHandle(view.Rect{}),
		reduced:    reduced,
	}
}

func TestPresenceReleasesFinishedEnter(t *testing.T) {
	st := newReleaseState(false)
	st.startEnter()
	anim := st.anim
	if anim == nil {
		t.Fatalf("enter animation: got nil, want a running animation")
	}
	if anim.Canceled() {
		t.Fatalf("enter animation cancelled before finishing")
	}
	anim.Finish()
	if !anim.Canceled() {
		t.Errorf("finished enter animation: got retained, want cancelled")
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase after enter: got %v, want %v", got, PhaseEntered)
	}
	if st.anim != nil {
		t.Errorf("presence keeps a handle after the enter finished")
	}
}

func TestPresenceExitHoldsUntilRemoval(t *testing.T) {
	st := newReleaseState(false)
	st.phaseSig.Set(PhaseEntered)
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true")
	}
	anim := st.anim
	if anim.Canceled() {
		t.Fatalf("exit animation cancelled before it finished: end state would flash")
	}
	if got := st.phaseSig.Peek(); got != PhaseExiting {
		t.Errorf("phase during exit: got %v, want %v", got, PhaseExiting)
	}
	anim.Finish()
	if anim.Canceled() {
		t.Errorf("finished exit animation was cancelled: it must hold its end state until removal")
	}
	if st.mountedSig.Peek() {
		t.Errorf("element still mounted after exit finished")
	}
}

func TestPresenceRapidExitThenReopen(t *testing.T) {
	st := newReleaseState(false)
	st.phaseSig.Set(PhaseEntered)
	st.startExit()
	exit := st.anim
	st.reverseToEnter()
	if got := st.phaseSig.Peek(); got != PhaseEntering {
		t.Fatalf("phase after reopen: got %v, want %v", got, PhaseEntering)
	}
	if !st.mountedSig.Peek() {
		t.Fatalf("reopen unmounted the element")
	}
	exit.Finish()
	if !exit.Canceled() {
		t.Errorf("reversed exit animation: got retained after finishing, want released")
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase after reversal finished: got %v, want %v", got, PhaseEntered)
	}
	if !st.mountedSig.Peek() {
		t.Errorf("element unmounted after reversal")
	}
}

func TestPresenceReducedMotionStartsNothing(t *testing.T) {
	st := newReleaseState(true)
	st.startEnter()
	if st.anim != nil {
		t.Errorf("enter under reduced motion started an animation")
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
	if st.startExit() {
		t.Errorf("exit under reduced motion: got true, want false (immediate unmount)")
	}
}
