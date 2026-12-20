package anim

import "time"

// timing is the resolved WAAPI duration and easing of one direction.
type timing struct {
	duration time.Duration
	easing   string
}

// enterTiming returns the timing of the enter animation.
func (tr Transition) enterTiming() timing {
	return timing{duration: tr.Duration, easing: tr.Easing}
}

// exitTiming returns the timing of the exit animation: ExitDuration and
// ExitEasing when set, else Duration and Easing.
func (tr Transition) exitTiming() timing {
	t := timing{duration: tr.ExitDuration, easing: tr.ExitEasing}
	if t.duration <= 0 {
		t.duration = tr.Duration
	}
	if t.easing == "" {
		t.easing = tr.Easing
	}
	return t
}
