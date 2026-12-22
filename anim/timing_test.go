package anim

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"testing"
	"time"
)

func TestTransitionTiming(t *testing.T) {
	ms := time.Millisecond
	tests := []struct {
		name    string
		tr      Transition
		wantIn  timing
		wantOut timing
	}{
		{"single timing applies to both", Transition{Duration: 200 * ms, Easing: "linear"}, timing{200 * ms, "linear", 0}, timing{200 * ms, "linear", 0}},
		{"exit overrides", Transition{Duration: 240 * ms, Easing: "ease-out", ExitDuration: 120 * ms, ExitEasing: "ease-in"}, timing{240 * ms, "ease-out", 0}, timing{120 * ms, "ease-in", 0}},
		{"exit duration only", Transition{Duration: 240 * ms, Easing: "ease-out", ExitDuration: 120 * ms}, timing{240 * ms, "ease-out", 0}, timing{120 * ms, "ease-out", 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.tr.enterTiming(); got != tc.wantIn {
				t.Errorf("enterTiming = %v, want %v", got, tc.wantIn)
			}
			if got := tc.tr.exitTiming(); got != tc.wantOut {
				t.Errorf("exitTiming = %v, want %v", got, tc.wantOut)
			}
		})
	}
}

func TestPresetExitOptions(t *testing.T) {
	tr := Fade(WithDuration(240*time.Millisecond), WithEasing("ease-out"), WithExitDuration(120*time.Millisecond), WithExitEasing("ease-in"))
	if tr.exitTiming() != (timing{120 * time.Millisecond, "ease-in", 0}) || tr.enterTiming() != (timing{240 * time.Millisecond, "ease-out", 0}) {
		t.Fatalf("Fade exit options: got %+v", tr)
	}
	ignored := Scale(WithExitDuration(0), WithExitEasing(""))
	if ignored.ExitDuration != 0 || ignored.ExitEasing != "" {
		t.Fatalf("invalid exit options should be ignored: %+v", ignored)
	}
}

func TestCombineInOut(t *testing.T) {
	ms := time.Millisecond
	fadeIn := Fade(WithDuration(240*ms), WithEasing("ease-out"))
	fadeOut := Fade(WithDuration(120*ms), WithEasing("ease-in"))
	tests := []struct {
		name        string
		enter, exit Transition
		wantIn      timing
		wantOut     timing
	}{
		{"independent", fadeIn, fadeOut, timing{240 * ms, "ease-out", 0}, timing{120 * ms, "ease-in", 0}},
		{"enter unset uses exit for both", Transition{Enter: fadeIn.Enter}, fadeOut, timing{120 * ms, "ease-in", 0}, timing{120 * ms, "ease-in", 0}},
		{"exit unset uses enter for both", fadeIn, Transition{Exit: fadeOut.Exit}, timing{240 * ms, "ease-out", 0}, timing{240 * ms, "ease-out", 0}},
		{"exit option timing", Fade(WithDuration(240*ms), WithExitDuration(100*ms)), Transition{Exit: fadeOut.Exit}, timing{240 * ms, defaultPresetEasing, 0}, timing{100 * ms, defaultPresetEasing, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := combineInOut(tc.enter, tc.exit)
			if got.enterTiming() != tc.wantIn {
				t.Errorf("enter timing = %v, want %v", got.enterTiming(), tc.wantIn)
			}
			if got.exitTiming() != tc.wantOut {
				t.Errorf("exit timing = %v, want %v", got.exitTiming(), tc.wantOut)
			}
		})
	}
}

func TestExitTimingReducedMotion(t *testing.T) {
	st := &presenceState{
		tr:      Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}, ExitDuration: 120 * time.Millisecond},
		reduced: true,
		el:      newMockElHandle(view.Rect{}),
	}
	if st.startExit() {
		t.Fatal("startExit under reduced motion: got true, want false")
	}
}
