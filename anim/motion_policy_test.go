package anim

import (
	"context"
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSpringSmoothIsCriticallyDamped checks #36: SpringSmooth has damping ratio 1, so it
// approaches its target without overshoot.
func TestSpringSmoothIsCriticallyDamped(t *testing.T) {
	c := SpringSmooth
	ratio := c.Damping / (2 * math.Sqrt(c.Stiffness*c.Mass))
	if ratio < 0.999 || ratio > 1.001 {
		t.Fatalf("SpringSmooth damping ratio = %v, want 1", ratio)
	}
}

// TestMotionPreferencePolicy checks the three-state reduced-motion policy: follow the system
// (the default and the old behaviour), always reduce, and never reduce.
func TestMotionPreferencePolicy(t *testing.T) {
	override := rx.New(true)
	tests := []struct {
		name string
		ctx  func() context.Context
		want bool
	}{
		{name: "default follows the system, which is the override signal here", ctx: func() context.Context {
			return WithReducedMotion(context.Background(), override)
		}, want: true},
		{name: "explicit follow-OS keeps existing behaviour", ctx: func() context.Context {
			return WithReducedMotionPolicy(WithReducedMotion(context.Background(), override), ReducedMotionFollowOS)
		}, want: true},
		{name: "always reduces even when the system does not", ctx: func() context.Context {
			return WithReducedMotionPolicy(WithReducedMotion(context.Background(), rx.New(false)), ReducedMotionAlways)
		}, want: true},
		{name: "never reduces even when the system does", ctx: func() context.Context {
			return WithReducedMotionPolicy(WithReducedMotion(context.Background(), override), ReducedMotionNever)
		}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MotionPreference(tc.ctx())(rx.Untracked())
			if got != tc.want {
				t.Fatalf("MotionPreference = %v, want %v", got, tc.want)
			}
		})
	}
}
