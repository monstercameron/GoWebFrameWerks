package h

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Attach registers a Svelte 5-style reactive element attachment that runs once
// the element mounts with a bound *ElRef. Every signal read via t inside fn is
// tracked automatically: whenever a tracked signal changes, the previous
// cleanup function (if non-nil) is invoked first, then fn re-runs. On unmount
// or owning rx.Owner disposal, the final cleanup function is invoked once
// while el is still bound.
//
// Attach is a no-op during SSR because OnMount hooks do not execute on the
// server, and works identically in js/wasm and native testkit environments.
// Returns nil if fn is nil.
func Attach(fn func(t *rx.Track, el *ElRef) (cleanup func())) Item {
	if fn == nil {
		return nil
	}
	return AttachContext(func(_ context.Context, t *rx.Track, el *ElRef) func() {
		return fn(t, el)
	})
}

// AttachContext is like Attach but also passes the post-mount owning scope
// context to fn. Returns nil if fn is nil.
func AttachContext(fn func(ctx context.Context, t *rx.Track, el *ElRef) (cleanup func())) Item {
	if fn == nil {
		return nil
	}
	return OnMount(func(ctx context.Context, el *ElRef) {
		if ctx == nil {
			ctx = context.Background()
		}
		if _, ok := rx.OwnerFromContext(ctx); !ok {
			fn(ctx, rx.Untracked(), el)
			return
		}
		rx.WatchSync(ctx, func(t *rx.Track) {
			if cleanup := fn(ctx, t, el); cleanup != nil {
				t.OnCleanup(cleanup)
			}
		})
	})
}
