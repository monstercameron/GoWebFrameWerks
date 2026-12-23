//go:build !js || !wasm

package observers

import (
	"context"
	"time"
)

// Idle returns a reactive IdleState that transitions IsIdle to true after timeout
// without a Reset call. The timer is stopped automatically on owner disposal or
// context cancellation. On js/wasm, passive DOM activity listeners reset it automatically.
func Idle(ctx context.Context, timeout time.Duration) *IdleState {
	return newIdleState(ctx, timeout)
}
