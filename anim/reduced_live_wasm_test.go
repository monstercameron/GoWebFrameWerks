//go:build js && wasm

package anim

import "testing"

func TestPresenceWasmReduceWhileEntering(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, false)
	st.startEnter()
	run := el.runs[0]

	st.setReduced(true)
	if run.cancelled != 1 {
		t.Errorf("cancel calls: got %d, want 1", run.cancelled)
	}
	if got := st.phaseSig.Peek(); got != PhaseEntered {
		t.Errorf("phase: got %v, want %v", got, PhaseEntered)
	}
	st.setReduced(false)
	if len(el.runs) != 1 {
		t.Errorf("animate calls after restoring motion: got %d, want 1", len(el.runs))
	}
}

func TestPresenceWasmReduceWhileExitingUnmountsOnce(t *testing.T) {
	el := newReleaseFakeEl(t)
	st := newReleaseWasmState(el, false)
	st.phaseSig.Set(PhaseEntered)
	if !st.startExit() {
		t.Fatalf("startExit: got false, want true")
	}
	run := el.runs[0]

	st.setReduced(true)
	if run.cancelled != 1 {
		t.Errorf("cancel calls: got %d, want 1", run.cancelled)
	}
	if got := st.phaseSig.Peek(); got != PhaseExited {
		t.Errorf("phase: got %v, want %v", got, PhaseExited)
	}
	if st.mountedSig.Peek() {
		t.Errorf("exiting content: got mounted, want unmounted")
	}
}
