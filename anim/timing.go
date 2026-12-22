package anim

import "time"

// timing is the resolved WAAPI duration, easing and delay of one direction.
type timing struct {
	duration time.Duration
	easing   string
	delay    time.Duration
}

// enterFill returns the fill mode of an enter animation. A delayed one shows
// its first keyframe while it waits, so the element does not appear early.
func (t timing) enterFill(fill string) string {
	if t.delay <= 0 {
		return fill
	}
	if fill == "forwards" {
		return "both"
	}
	return "backwards"
}

// enterTiming returns the timing of the enter animation.
func (tr Transition) enterTiming() timing {
	return timing{duration: tr.Duration, easing: tr.Easing, delay: tr.Delay}
}

// exitTiming returns the timing of the exit animation: ExitDuration and
// ExitEasing when set, else Duration and Easing, and ExitDelay.
func (tr Transition) exitTiming() timing {
	t := timing{duration: tr.ExitDuration, easing: tr.ExitEasing, delay: tr.ExitDelay}
	if t.duration <= 0 {
		t.duration = tr.Duration
	}
	if t.easing == "" {
		t.easing = tr.Easing
	}
	return t
}
