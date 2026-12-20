//go:build js && wasm

package app

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MountIslands scans document.querySelectorAll("[data-fw-island]") and hydrates
// or mounts only registered island roots according to their data-fw-island-trigger
// mode ("load", "visible", "idle", or "interaction").
//
// Each island runs under its own child rx.Owner. Calling dispose (or cancelling
// ctx / disposing ctx's rx.Owner) tears down all island owners, observers, timers,
// event listeners, and js.Func callbacks, resets each island's mounted marker so
// a subsequent remount succeeds, and releases MountIslands' window.__FW_WASM_READY__
// lease.
//
// Hand-off ordering: once the initial scan completes — including synchronous
// hydration and first rx.Effect flush (EndMount) of all "load" islands and
// registration of all lazy triggers — MountIslands marks window.__FW_WASM_READY__
// true (at most once across concurrent Mount/MountIslands calls) in the same
// synchronous JS/Wasm turn before returning to the event loop. If reg is nil,
// ctx/owner is already done, DOM globals are missing, or every immediate "load"
// island fails without any lazy island scheduled, the flag is not set.
//
// Call ordering: (*App).Mount and app.Mount BLOCK until the app is disposed,
// so MountIslands written on the line after Mount is never reached. Call
// MountIslands before Mount, or from a WithOnMount hook:
//
//	dispose := app.MountIslands(ctx, reg)
//	defer dispose()
//	if err := a.Mount("#app"); err != nil { panic(err) }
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
		ctx, managerOwner = rx.NewRootContext(jsutil.WithDispatchScope(ctx))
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
	attemptedLoad := 0
	succeededLoad := 0
	scheduledLazy := 0
	var matchedNames map[string]struct{}
	if devhook.Enabled {
		matchedNames = make(map[string]struct{}, n)
	}
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if el.IsUndefined() || el.IsNull() {
			continue
		}
		name := islandJSString(el.Call("getAttribute", IslandAttrName))
		if el.Get("__fwIslandMounted").Truthy() {
			if devhook.Enabled && name != "" {
				matchedNames[name] = struct{}{}
			}
			continue
		}
		if !IsValidIslandName(name) {
			emitIslandDiagnostic(g, managerOwner, errcode.AppInvalidConfig,
				`invalid data-fw-island name "`+name+`"`, nil)
			continue
		}
		mountFn, ok := reg.Lookup(name)
		if !ok || mountFn == nil {
			emitIslandDiagnostic(g, managerOwner, errcode.AppInvalidConfig,
				`unregistered island "`+name+`": register it on the IslandRegistry passed to app.MountIslands`, nil)
			continue
		}
		if devhook.Enabled {
			matchedNames[name] = struct{}{}
		}
		el.Set("__fwIslandMounted", true)
		islandEl := el
		islandName := name
		managerOwner.OnCleanup(func() {
			if !islandEl.IsUndefined() && !islandEl.IsNull() {
				islandEl.Set("__fwIslandMounted", false)
			}
		})

		trigger := normalizeIslandTrigger(IslandTrigger(islandJSString(el.Call("getAttribute", IslandAttrTrigger))))
		props := capIslandProps(islandJSString(el.Call("getAttribute", IslandAttrProps)))

		var hydrateOnce sync.Once
		fn := mountFn
		hydrate := func() bool {
			ok := false
			hydrateOnce.Do(func() {
				if disposed.Load() || managerOwner.Disposed() {
					return
				}
				ok = hydrateIslandElement(ctx, managerOwner, rt, g, islandName, islandEl, props, fn)
				if !ok && !islandEl.IsUndefined() && !islandEl.IsNull() {
					islandEl.Set("__fwIslandMounted", false)
				}
			})
			return ok
		}
		hydrateVoid := func() {
			_ = hydrate()
		}

		switch trigger {
		case IslandVisible:
			scheduledLazy++
			scheduleIslandVisible(g, managerOwner, islandEl, &disposed, hydrateVoid)
		case IslandIdle:
			scheduledLazy++
			scheduleIslandIdle(g, win, managerOwner, &disposed, hydrateVoid)
		case IslandInteraction:
			scheduledLazy++
			scheduleIslandInteraction(managerOwner, islandEl, &disposed, hydrateVoid)
		default:
			attemptedLoad++
			if hydrate() {
				succeededLoad++
			}
		}
	}

	if devhook.Enabled {
		for _, regName := range reg.Names() {
			if _, ok := matchedNames[regName]; !ok {
				emitIslandDevWarn(g, errcode.AppInvalidConfig,
					`registered island "`+regName+`" did not mount: no matching [data-fw-island="`+regName+`"] element in document`)
			}
		}
	}

	if !disposed.Load() && !managerOwner.Disposed() && (attemptedLoad == 0 || succeededLoad > 0 || scheduledLazy > 0) {
		acquireWasmReady(rt, managerOwner)
	}

	return dispose
}

func emitIslandDevWarn(g js.Value, code errcode.Code, msg string) {
	if g.IsUndefined() || g.IsNull() {
		return
	}
	cons := g.Get("console")
	if cons.IsUndefined() || cons.IsNull() {
		return
	}
	err := errcode.New(code, msg, nil)
	if warnFn := cons.Get("warn"); warnFn.Type() == js.TypeFunction {
		cons.Call("warn", err.Error())
		return
	}
	if errFn := cons.Get("error"); errFn.Type() == js.TypeFunction {
		cons.Call("error", err.Error())
	}
}

func emitIslandDiagnostic(g js.Value, owner *rx.Owner, code errcode.Code, msg string, cause error) {
	err := errcode.New(code, msg, cause)
	if owner != nil && !owner.Disposed() {
		owner.ReportError(err)
	}
	if g.IsUndefined() || g.IsNull() {
		return
	}
	cons := g.Get("console")
	if cons.IsUndefined() || cons.IsNull() {
		return
	}
	if errFn := cons.Get("error"); errFn.Type() == js.TypeFunction {
		cons.Call("error", err.Error())
	}
}

func hydrateIslandElement(
	baseCtx context.Context,
	managerOwner *rx.Owner,
	rt *wasmRuntime,
	g js.Value,
	name string,
	el js.Value,
	props string,
	mountFn func(ctx context.Context, props string) h.Node,
) bool {
	islandOwner := managerOwner.NewChild()
	islandCtx := rx.WithOwner(baseCtx, islandOwner)

	node, panicErr := callIslandMountSafe(islandCtx, islandOwner, mountFn, props)
	if panicErr != nil {
		emitIslandDiagnostic(g, islandOwner, errcode.ConcPanic,
			`island "`+name+`" failed to mount: `+panicErr.Error(), panicErr)
		islandOwner.Dispose()
		return false
	}
	if node == nil {
		emitIslandDiagnostic(g, islandOwner, errcode.AppInvalidConfig,
			`registered island "`+name+`" returned nil node and did not mount`, nil)
		islandOwner.Dispose()
		return false
	}

	rxinternal.BeginMount(rt.rxRT)
	defer rxinternal.EndMount(rt.rxRT)

	if prefix, startIdx, hasMarkers := detectIslandMarkerScope(rt.js, el); hasMarkers {
		if err := hydrateRootWithScope(islandCtx, rt, el, node, prefix, startIdx); err == nil {
			return true
		} else {
			rt.reportError(islandCtx, err)
			emitIslandDiagnostic(g, islandOwner, errcode.HydrateMismatch,
				`island "`+name+`" hydration fallback: `+err.Error(), err)
		}
		// Clean scoped fallback to CSR mount inside the island root.
		islandOwner.Dispose()
		islandOwner = managerOwner.NewChild()
		islandCtx = rx.WithOwner(baseCtx, islandOwner)
		node, panicErr = callIslandMountSafe(islandCtx, islandOwner, mountFn, props)
		if panicErr != nil {
			emitIslandDiagnostic(g, islandOwner, errcode.ConcPanic,
				`island "`+name+`" failed to mount: `+panicErr.Error(), panicErr)
			islandOwner.Dispose()
			return false
		}
		if node == nil {
			return true
		}
	}

	el.Set("textContent", "")
	if _, err := mountRootNode(islandCtx, rt, el, node); err != nil {
		emitIslandDiagnostic(g, islandOwner, errcode.HydrateMismatch,
			`island "`+name+`" failed to mount: `+err.Error(), err)
		islandOwner.Dispose()
		return false
	}
	return true
}

func callIslandMountSafe(
	ctx context.Context,
	owner *rx.Owner,
	mountFn func(ctx context.Context, props string) h.Node,
	props string,
) (node h.Node, panicErr *PanicError) {
	defer func() {
		if rec := recover(); rec != nil {
			panicErr = &PanicError{
				Value: rec,
				Stack: captureStack(),
			}
			if owner != nil && !owner.Disposed() {
				owner.ReportError(panicErr)
			}
		}
	}()
	return mountFn(ctx, props), nil
}

// detectIslandMarkerScope inspects el's descendants in document order to find
// the first SSR hydration marker (data-fw attribute or <!--$...--> comment) and
// returns its parsed (scopePrefix, startChildIdx, hasMarkers). Detecting the
// SSR scope offset lets MountIslands hydrate islands in place even when earlier
// siblings outside the island (skipped by app.Mount) incremented SSR's scope counter.
func detectIslandMarkerScope(jg *jsGlobals, el js.Value) (prefix string, startIdx int, hasMarkers bool) {
	if jg == nil || el.IsUndefined() || el.IsNull() {
		return "", 0, false
	}
	sawMarker := false
	// Iterative pre-order walk over el's descendants so we preserve exact document
	// order without recursion depth risk or requiring createTreeWalker in minimal DOMs.
	first := el.Get("firstChild")
	if !first.IsUndefined() && !first.IsNull() {
		stack := make([]js.Value, 1, 16)
		stack[0] = first
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur.IsUndefined() || cur.IsNull() {
				continue
			}
			if next := cur.Get("nextSibling"); !next.IsUndefined() && !next.IsNull() {
				stack = append(stack, next)
			}
			nt := islandJSInt(cur.Get("nodeType"))
			if nt == 1 {
				if fw := islandJSString(cur.Call("getAttribute", "data-fw")); fw != "" {
					sawMarker = true
					if p, idx, ok := parseHydrationScopeKey(fw); ok {
						return p, idx, true
					}
				}
				if child := cur.Get("firstChild"); !child.IsUndefined() && !child.IsNull() {
					stack = append(stack, child)
				}
			} else if nt == 8 {
				val := islandJSString(cur.Get("nodeValue"))
				if len(val) >= 2 && val[0] == '$' {
					sawMarker = true
					if p, idx, ok := parseHydrationScopeKey(val[1:]); ok {
						return p, idx, true
					}
				}
			}
		}
		return "", 0, sawMarker
	}
	return "", 0, hasIslandHydrationMarkers(jg, el)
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
				el.Call("removeEventListener", "click", cb)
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
	// click covers activation without pointer events (assistive tech, el.click()).
	// This listener runs before the click bubbles to the delegated document handler,
	// so the hydrated slot still handles that same click.
	el.Call("addEventListener", "click", cb)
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
