//go:build !js || !wasm

package observers

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Idle returns a reactive IdleState that transitions IsIdle to true after timeout
// without a Reset call. The timer is stopped automatically on owner disposal or
// context cancellation. On js/wasm, passive DOM activity listeners reset it automatically.
func Idle(ctx context.Context, timeout time.Duration) *IdleState {
	return newIdleState(ctx, timeout)
}

// ElementSize returns a reactive rx.Read[SizeEntry] tracking an element's content-box
// dimensions. Matches ObserveResize's element ref parameter (any / *h.ElRef / js.Value)
// to keep web/observers free of DOM builder imports.
func ElementSize(ctx context.Context, el any) rx.Read[SizeEntry] {
	return ObserveResize(ctx, el)
}
