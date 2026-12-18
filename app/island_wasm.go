//go:build js && wasm

package app

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MountIslands scans document.querySelectorAll("[data-fw-island]") and hydrates
// or mounts only registered island roots according to their data-fw-island-trigger
// mode ("load", "visible", "idle", or "interaction").
//
// Each island runs under its own child rx.Owner. Calling dispose (or cancelling
// ctx / disposing ctx's rx.Owner) tears down all island owners, observers, timers,
// event listeners, and js.Func callbacks.
func MountIslands(ctx context.Context, reg *IslandRegistry) (dispose func()) {
	noop := func() {}
	if reg == nil {
		return noop
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return noop
	}

	parentOwner, hasOwner := rx.OwnerFromContext(ctx)
	var managerOwner *rx.Owner
	if !hasOwner || parentOwner == nil {
		ctx, managerOwner = rx.NewRootContext(ctx)
	} else {
		if parentOwner.Disposed() {
			return noop
		}
		managerOwner = parentOwner.NewChild()
		ctx = rx.WithOwner(ctx, managerOwner)
	}

	var (
		disposed    atomic.Bool
		disposeOnce sync.Once
	)
	dispose = func() {
		disposeOnce.Do(func() {
			disposed.Store(true)
			managerOwner.Dispose()
		})
	}
	managerOwner.OnCleanup(func() {
		disposed.Store(true)
	})
	if ctx.Done() != nil {
		stopAfter := context.AfterFunc(ctx, dispose)
		managerOwner.OnCleanup(func() {
			stopAfter()
		})
	}

	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return dispose
	}
	doc := g.Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return dispose
	}
	win := g.Get("window")

	rt := newWasmRuntime(nil, managerOwner)
	rt.css.init(nil)
	rt.events.install()

	list := doc.Call("querySelectorAll", "["+IslandAttrName+"]")
	if list.IsUndefined() || list.IsNull() {
		return dispose
	}
	n := islandJSInt(list.Get("length"))
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if el.IsUndefined() || el.IsNull() {
			continue
		}
		if el.Get("__fwIslandMounted").Truthy() {
			continue
		}
		name := islandJSString(el.Call("getAttribute", IslandAttrName))
		if !IsValidIslandName(name) {
			continue
		}
		mountFn, ok := reg.Lookup(name)
		if !ok || mountFn == nil {
			continue
		}
		el.Set("__fwIslandMounted", true)

		trigger := normalizeIslandTrigger(IslandTrigger(islandJSString(el.Call("getAttribute", IslandAttrTrigger))))
		props := capIslandProps(islandJSString(el.Call("getAttribute", IslandAttrProps)))

		var hydrateOnce sync.Once
		islandEl := el
		fn := mountFn
		hydrate := func() {
			hydrateOnce.Do(func() {
				if disposed.Load() || managerOwner.Disposed() {
					return
				}
				hydrateIslandElement(ctx, managerOwner, rt, islandEl, props, fn)
			})
		}

		switch trigger {
		case IslandVisible:
			scheduleIslandVisible(g, managerOwner, islandEl, &disposed, hydrate)
		case IslandIdle:
			scheduleIslandIdle(g, win, managerOwner, &disposed, hydrate)
		case IslandInteraction:
			scheduleIslandInteraction(managerOwner, islandEl, &disposed, hydrate)
		default:
			hydrate()
		}
	}

	return dispose
}

func hydrateIslandElement(
	baseCtx context.Context,
	managerOwner *rx.Owner,
	rt *wasmRuntime,
	el js.Value,
	props string,
	mountFn func(ctx context.Context, props string) h.Node,
) {
	islandOwner := managerOwner.NewChild()
	islandCtx := rx.WithOwner(baseCtx, islandOwner)

	node, panicked := callIslandMountSafe(islandCtx, islandOwner, mountFn, props)
	if panicked || node == nil {
		if panicked {
			islandOwner.Dispose()
		}
		return
	}

	rxinternal.BeginMount(rt.rxRT)
	defer rxinternal.EndMount(rt.rxRT)

	if hasIslandHydrationMarkers(rt.js, el) {
		if err := hydrateRoot(islandCtx, rt, el, node); err == nil {
			return
		} else {
			rt.reportError(islandCtx, err)
		}
		// Clean scoped fallback to CSR mount inside the island root.
		islandOwner.Dispose()
		islandOwner = managerOwner.NewChild()
		islandCtx = rx.WithOwner(baseCtx, islandOwner)
		node, panicked = callIslandMountSafe(islandCtx, islandOwner, mountFn, props)
		if panicked || node == nil {
			if panicked {
				islandOwner.Dispose()
			}
			return
		}
	}

	el.Set("textContent", "")
	_, _ = mountRootNode(islandCtx, rt, el, node)
}

func callIslandMountSafe(
	ctx context.Context,
	owner *rx.Owner,
	mountFn func(ctx context.Context, props string) h.Node,
	props string,
) (node h.Node, panicked bool) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			if owner != nil && !owner.Disposed() {
				owner.ReportError(&PanicError{
					Value: rec,
					Stack: captureStack(),
				})
			}
		}
	}()
	return mountFn(ctx, props), false
}

func hasIslandHydrationMarkers(jg *jsGlobals, el js.Value) bool {
	if jg == nil || el.IsUndefined() || el.IsNull() {
		return false
	}
	q := el.Call("querySelector", "[data-fw]")
	if !q.IsUndefined() && !q.IsNull() {
		return true
	}
	if jg.doc.IsUndefined() || jg.doc.IsNull() {
		return false
	}
	// NodeFilter.SHOW_COMMENT = 128
	tw := jg.doc.Call("createTreeWalker", el, 128, js.Null())
	for n := tw.Call("nextNode"); !n.IsUndefined() && !n.IsNull(); n = tw.Call("nextNode") {
		val := islandJSString(n.Get("nodeValue"))
		if len(val) >= 2 && (val[0] == '$' || val[0] == '/') {
			return true
		}
	}
	return false
}

func scheduleIslandVisible(
	g js.Value,
	owner *rx.Owner,
	el js.Value,
	disposed *atomic.Bool,
	hydrate func(),
) {
	ctor := g.Get("IntersectionObserver")
	if ctor.Type() != js.TypeFunction {
		hydrate()
		return
	}

	var (
		obs         js.Value
		cb          js.Func
		cleanupOnce sync.Once
	)
	cleanup := func() {
		cleanupOnce.Do(func() {
			if !obs.IsUndefined() && !obs.IsNull() {
				obs.Call("disconnect")
			}
			cb.Release()
		})
	}
	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if disposed.Load() || len(args) == 0 {
			return nil
		}
		entries := args[0]
		n := islandJSInt(entries.Get("length"))
		visible := false
		for i := 0; i < n; i++ {
			entry := entries.Index(i)
			if islandJSBool(entry.Get("isIntersecting")) || islandJSFloat(entry.Get("intersectionRatio")) > 0 {
				visible = true
				break
			}
		}
		if !visible {
			return nil
		}
		cleanup()
		hydrate()
		return nil
	})
	obs = ctor.New(cb)
	obs.Call("observe", el)
	owner.OnCleanup(cleanup)
}

func scheduleIslandIdle(
	g, win js.Value,
	owner *rx.Owner,
	disposed *atomic.Bool,
	hydrate func(),
) {
	if ricScope, ok := resolveJSMethodScope(win, g, "requestIdleCallback"); ok {
		var (
			handle      js.Value
			cb          js.Func
			fired       atomic.Bool
			cleanupOnce sync.Once
		)
		cleanup := func() {
			cleanupOnce.Do(func() {
				if !fired.Load() {
					if cancelScope, ok := resolveJSMethodScope(ricScope, g, "cancelIdleCallback"); ok && !handle.IsUndefined() && !handle.IsNull() {
						cancelScope.Call("cancelIdleCallback", handle)
					}
				}
				cb.Release()
			})
		}
		cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if disposed.Load() {
				return nil
			}
			fired.Store(true)
			cleanup()
			hydrate()
			return nil
		})
		opts := g.Get("Object").New()
		opts.Set("timeout", 2000)
		handle = ricScope.Call("requestIdleCallback", cb, opts)
		owner.OnCleanup(cleanup)
		return
	}

	if stScope, ok := resolveJSMethodScope(win, g, "setTimeout"); ok {
		var (
			handle      js.Value
			cb          js.Func
			fired       atomic.Bool
			cleanupOnce sync.Once
		)
		cleanup := func() {
			cleanupOnce.Do(func() {
				if !fired.Load() {
					if clearScope, ok := resolveJSMethodScope(stScope, g, "clearTimeout"); ok && !handle.IsUndefined() && !handle.IsNull() {
						clearScope.Call("clearTimeout", handle)
					}
				}
				cb.Release()
			})
		}
		cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if disposed.Load() {
				return nil
			}
			fired.Store(true)
			cleanup()
			hydrate()
			return nil
		})
		handle = stScope.Call("setTimeout", cb, 16)
		owner.OnCleanup(cleanup)
		return
	}

	hydrate()
}

func scheduleIslandInteraction(
	owner *rx.Owner,
	el js.Value,
	disposed *atomic.Bool,
	hydrate func(),
) {
	var (
		cb          js.Func
		cleanupOnce sync.Once
		triggerOnce sync.Once
	)
	cleanup := func() {
		cleanupOnce.Do(func() {
			if !el.IsUndefined() && !el.IsNull() {
				el.Call("removeEventListener", "pointerdown", cb)
				el.Call("removeEventListener", "focusin", cb)
				el.Call("removeEventListener", "keydown", cb)
			}
			cb.Release()
		})
	}
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		if disposed.Load() {
			return nil
		}
		triggerOnce.Do(func() {
			cleanup()
			hydrate()
		})
		return nil
	})
	el.Call("addEventListener", "pointerdown", cb)
	el.Call("addEventListener", "focusin", cb)
	el.Call("addEventListener", "keydown", cb)
	owner.OnCleanup(cleanup)
}

func resolveJSMethodScope(primary, fallback js.Value, method string) (js.Value, bool) {
	if !primary.IsUndefined() && !primary.IsNull() {
		if fn := primary.Get(method); fn.Type() == js.TypeFunction {
			return primary, true
		}
	}
	if !fallback.IsUndefined() && !fallback.IsNull() {
		if fn := fallback.Get(method); fn.Type() == js.TypeFunction {
			return fallback, true
		}
	}
	return js.Undefined(), false
}

func islandJSString(v js.Value) string {
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func islandJSBool(v js.Value) bool {
	if v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

func islandJSInt(v js.Value) int {
	if v.Type() == js.TypeNumber {
		return v.Int()
	}
	return 0
}

func islandJSFloat(v js.Value) float64 {
	if v.Type() == js.TypeNumber {
		return v.Float()
	}
	return 0
}
