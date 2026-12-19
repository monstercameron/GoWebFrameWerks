//go:build js && wasm

package h

import (
	"context"
	"sync"
	"syscall/js"
)

func observeDeferViewport(_ context.Context, el *ElRef, onVisible func()) (stop func()) {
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
		onVisible()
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
		defer func() { _ = recover() }()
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

	defer func() {
		if recover() != nil {
			cleanup()
			stop = cleanup
		}
	}()
	obs = ctor.New(cb)
	obs.Call("observe", jsEl)
	return cleanup
}

func scheduleDeferIdle(_ context.Context, onIdle func()) (stop func()) {
	if onIdle == nil {
		return func() {}
	}
	g := js.Global()
	if ric := g.Get("requestIdleCallback"); ric.Type() == js.TypeFunction {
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
					if cancel := g.Get("cancelIdleCallback"); cancel.Type() == js.TypeFunction {
						cancel.Invoke(id)
					}
				}
				cb.Release()
			})
		}
		cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			defer func() { _ = recover() }()
			fired = true
			cleanup()
			onIdle()
			return nil
		})
		defer func() {
			if recover() != nil {
				cleanup()
				stop = cleanup
			}
		}()
		id = ric.Invoke(cb)
		return cleanup
	}

	if setTO := g.Get("setTimeout"); setTO.Type() == js.TypeFunction {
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
					if clearTO := g.Get("clearTimeout"); clearTO.Type() == js.TypeFunction {
						clearTO.Invoke(id)
					}
				}
				cb.Release()
			})
		}
		cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			defer func() { _ = recover() }()
			fired = true
			cleanup()
			onIdle()
			return nil
		})
		defer func() {
			if recover() != nil {
				cleanup()
				stop = cleanup
			}
		}()
		id = setTO.Invoke(cb, 0)
		return cleanup
	}

	return func() {}
}
