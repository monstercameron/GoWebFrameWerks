//go:build js && wasm

package h

import (
	"context"
	"sync"
	"syscall/js"
)

// observeDeferViewport calls onVisible once when el first intersects the
// viewport. When IntersectionObserver is missing or throws, onVisible runs
// immediately so the deferred content is never stuck behind its placeholder.
// The returned cleanup is always non-nil and idempotent.
func observeDeferViewport(ctx context.Context, el *ElRef, onVisible func()) (stop func()) {
	if el == nil || onVisible == nil {
		return func() {}
	}
	jsEl, ok := el.JS()
	if !ok || jsEl.IsUndefined() || jsEl.IsNull() {
		return func() {}
	}
	ctor := js.Global().Get("IntersectionObserver")
	if ctor.Type() != js.TypeFunction {
		// Graceful fallback when IntersectionObserver is unavailable.
		runDeferLoad(ctx, true, func(context.Context) error {
			onVisible()
			return nil
		})
		return func() {}
	}

	var (
		once sync.Once
		obs  js.Value
		cb   js.Func
	)
	cleanup := func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			if !obs.IsUndefined() && !obs.IsNull() {
				obs.Call("disconnect")
			}
			cb.Release()
		})
	}

	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		runDeferLoad(ctx, true, func(context.Context) error {
			if len(args) == 0 {
				return nil
			}
			entries := args[0]
			n := entries.Length()
			for i := 0; i < n; i++ {
				entry := entries.Index(i)
				if entry.Get("isIntersecting").Bool() || entry.Get("intersectionRatio").Float() > 0 {
					cleanup()
					onVisible()
					return nil
				}
			}
			return nil
		})
		return nil
	})

	defer func() {
		if recover() != nil {
			// The observer threw before it could report anything, so nothing
			// else will trigger the block. Release what was created, then mount.
			cleanup()
			stop = func() {}
			runDeferLoad(ctx, true, func(context.Context) error {
				onVisible()
				return nil
			})
		}
	}()
	obs = ctor.New(cb)
	obs.Call("observe", jsEl)
	return cleanup
}

// scheduleDeferIdle calls onIdle once when the browser is idle, preferring
// requestIdleCallback and falling back to setTimeout(0). When no scheduler is
// usable it returns a no-op cleanup and never calls onIdle, the same contract
// as a missing scheduler. The returned cleanup is always non-nil and idempotent.
func scheduleDeferIdle(ctx context.Context, onIdle func()) (stop func()) {
	if onIdle == nil {
		return func() {}
	}
	g := js.Global()
	if g.Get("requestIdleCallback").Type() == js.TypeFunction {
		if stop, ok := armDeferIdle(ctx, g, onIdle, true); ok {
			return stop
		}
	}
	if g.Get("setTimeout").Type() == js.TypeFunction {
		if stop, ok := armDeferIdle(ctx, g, onIdle, false); ok {
			return stop
		}
	}
	return func() {}
}

// armDeferIdle schedules onIdle through requestIdleCallback when idle is true
// and through setTimeout(0) otherwise. ok is false when the scheduler throws,
// so the caller can fall back without leaking the js.Func it created.
func armDeferIdle(ctx context.Context, g js.Value, onIdle func(), idle bool) (stop func(), ok bool) {
	schedName, cancelName := "setTimeout", "clearTimeout"
	if idle {
		schedName, cancelName = "requestIdleCallback", "cancelIdleCallback"
	}
	var (
		once  sync.Once
		fired bool
		id    js.Value
		cb    js.Func
	)
	cleanup := func() {
		once.Do(func() {
			defer func() { _ = recover() }()
			if !fired && !id.IsUndefined() && !id.IsNull() {
				if cancel := g.Get(cancelName); cancel.Type() == js.TypeFunction {
					cancel.Invoke(id)
				}
			}
			cb.Release()
		})
	}
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		runDeferLoad(ctx, true, func(context.Context) error {
			fired = true
			cleanup()
			onIdle()
			return nil
		})
		return nil
	})
	defer func() {
		if recover() != nil {
			cleanup()
			stop, ok = func() {}, false
		}
	}()
	sched := g.Get(schedName)
	if idle {
		id = sched.Invoke(cb)
	} else {
		id = sched.Invoke(cb, 0)
	}
	return cleanup, true
}
