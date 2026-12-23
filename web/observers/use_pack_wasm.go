//go:build js && wasm

package observers

import (
	"context"
	"syscall/js"
	"time"
)

var idleEvents = [...]string{
	"mousemove",
	"keydown",
	"pointerdown",
	"scroll",
	"touchstart",
}

// Idle returns a reactive IdleState that listens passively to mousemove, keydown,
// pointerdown, scroll, and touchstart events on window/document (throttled so
// continuous input does not churn timers) and cleans up all listeners and timers
// on owner disposal or context cancellation.
func Idle(ctx context.Context, timeout time.Duration) *IdleState {
	s := newIdleState(ctx, timeout)
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return s
	}

	target := win
	if target.Get("addEventListener").Type() != js.TypeFunction {
		doc := win.Get("document")
		if doc.IsUndefined() || doc.IsNull() || doc.Get("addEventListener").Type() != js.TypeFunction {
			return s
		}
		target = doc
	}

	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		s.onActivity()
		return nil
	})

	var opts js.Value
	hasOpts := false
	if obj := win.Get("Object"); obj.Type() == js.TypeFunction {
		opts = obj.New()
		opts.Set("passive", true)
		hasOpts = true
	}

	for _, ev := range idleEvents {
		if hasOpts {
			target.Call("addEventListener", ev, cb, opts)
		} else {
			target.Call("addEventListener", ev, cb)
		}
	}

	registerCleanup(ctx, func() {
		if target.Get("removeEventListener").Type() == js.TypeFunction {
			for _, ev := range idleEvents {
				target.Call("removeEventListener", ev, cb)
			}
		}
		cb.Release()
	})
	return s
}
