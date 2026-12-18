// Package anim provides stateful, interruptible, zero-reflection animations for
// GoWebFrameWerks: physics-based SpringSignal, reversible Presence transitions,
// 4-phase batched WAAPI ForFLIP list animations, and MotionPreference.
package anim

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var reducedMotionKey = rx.NewContextKey[*rx.Signal[bool]]("anim.reducedMotion")

// WithReducedMotion binds a reactive reduced-motion override signal into ctx
// for deterministic testing and testkit simulation.
func WithReducedMotion(ctx context.Context, sig *rx.Signal[bool]) context.Context {
	if sig == nil {
		return ctx
	}
	return rx.Provide(ctx, reducedMotionKey, sig)
}

func reducedMotionOverride(ctx context.Context) (rx.Read[bool], bool) {
	sig, ok := rx.Use(ctx, reducedMotionKey)
	if !ok || sig == nil {
		return nil, false
	}
	return sig, true
}
