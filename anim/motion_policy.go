package anim

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ReducedMotionPolicy is the app-wide choice for reduced motion that MotionPreference
// reads. The zero value, ReducedMotionFollowOS, follows the system setting.
type ReducedMotionPolicy uint8

const (
	// ReducedMotionFollowOS reports the system or browser prefers-reduced-motion setting.
	// It is the default, and it is the behaviour of earlier releases.
	ReducedMotionFollowOS ReducedMotionPolicy = iota
	// ReducedMotionAlways reports reduced motion whatever the system setting says.
	ReducedMotionAlways
	// ReducedMotionNever reports full motion whatever the system setting says.
	ReducedMotionNever
)

var reducedMotionPolicyKey = rx.NewKey[ReducedMotionPolicy]()

// WithReducedMotionPolicy binds p into ctx. ReducedMotionAlways and ReducedMotionNever
// override the system setting for every animation built from ctx. ReducedMotionFollowOS
// leaves the existing behaviour in place, including any signal bound via WithReducedMotion.
func WithReducedMotionPolicy(ctx context.Context, p ReducedMotionPolicy) context.Context {
	return rx.Provide(ctx, reducedMotionPolicyKey, p)
}

// reducedMotionFixed returns the constant preference that p forces, and false when p
// follows the system setting.
func reducedMotionFixed(ctx context.Context) (rx.Getter[bool], bool) {
	p, ok := rx.Use(ctx, reducedMotionPolicyKey)
	if !ok {
		return nil, false
	}
	switch p {
	case ReducedMotionAlways:
		return rx.Const(true), true
	case ReducedMotionNever:
		return rx.Const(false), true
	default:
		return nil, false
	}
}
