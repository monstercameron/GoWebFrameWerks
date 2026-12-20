//go:build !js || !wasm

package anim

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MotionPreference returns a getter reporting true when the user
// prefers reduced motion. On non-Wasm targets it reads any signal bound via
// WithReducedMotion and reports false otherwise.
func MotionPreference(ctx context.Context) rx.Getter[bool] {
	if fixed, ok := reducedMotionFixed(ctx); ok {
		return fixed
	}
	if sig, ok := reducedMotionOverride(ctx); ok {
		return sig.Get
	}
	return rx.Const(false)
}
