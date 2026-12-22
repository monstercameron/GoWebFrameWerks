package anim

import (
	"testing"
	"time"
)

func TestTransitionDelay(t *testing.T) {
	ms := time.Millisecond
	tr := Slide(SlideUp, WithDelay(80*ms), WithExitDelay(30*ms))
	if tr.Delay != 80*ms || tr.ExitDelay != 30*ms {
		t.Fatalf("Slide delays = %v, %v", tr.Delay, tr.ExitDelay)
	}
	if off := Fade(WithDelay(0), WithExitDelay(-1)); off.Delay != 0 || off.ExitDelay != 0 {
		t.Errorf("non-positive delays should be ignored: %+v", off)
	}
	if d := Fade(WithDelay(80 * ms)).exitTiming().delay; d != 0 {
		t.Errorf("the exit waits %v for the enter delay", d)
	}
	if c := combineInOut(Fade(WithDelay(10*ms)), Fade(WithDelay(20*ms))); c.Delay != 10*ms || c.ExitDelay != 20*ms {
		t.Errorf("combined delays = %v, %v", c.Delay, c.ExitDelay)
	}
	if c := combineInOut(Fade(WithDelay(10*ms)), Fade(WithExitDelay(30*ms))); c.ExitDelay != 30*ms {
		t.Errorf("combined exit delay = %v", c.ExitDelay)
	}
	for _, tc := range []struct {
		delay      time.Duration
		fill, want string
	}{{0, "none", "none"}, {0, "forwards", "forwards"}, {ms, "none", "backwards"}, {ms, "forwards", "both"}} {
		if got := (timing{delay: tc.delay}).enterFill(tc.fill); got != tc.want {
			t.Errorf("enterFill(%q) with delay %v = %q, want %q", tc.fill, tc.delay, got, tc.want)
		}
	}
}
