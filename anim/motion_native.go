//go:build !js || !wasm

package anim

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MotionPreference returns a reactive reader reporting true when the user
// prefers reduced motion. On non-Wasm targets it returns any signal bound via
// WithReducedMotion, or rx.Const(false) otherwise.
func MotionPreference(ctx context.Context) rx.Read[bool] {
	if sig, ok := reducedMotionOverride(ctx); ok {
		return sig
	}
	return rx.Const(false)
}
