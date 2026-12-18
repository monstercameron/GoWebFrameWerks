//go:build js && wasm

package observers

import (
	"context"
	"sync"
	"syscall/js"
)

// OnPageHide attaches synchronous browser pagehide and visibilitychange
// (visibilityState === "hidden") listeners that invoke fn. Listeners and
// js.Func handles are released automatically on Owner.Dispose() or ctx.Done().
func OnPageHide(ctx context.Context, fn func()) {
	if fn == nil || lifecycleScopeClosed(ctx) {
		return
	}
	if hooks, ok := explicitLifecycleHooks(ctx); ok {
		hooks.addPageHide(ctx, fn)
	}

	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return
	}

	var hasHide bool
	var onHide js.Func
	if win.Get("addEventListener").Type() == js.TypeFunction {
		onHide = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			fn()
			return nil
		})
		win.Call("addEventListener", "pagehide", onHide)
		hasHide = true
	}

	var hasVis bool
	var onVis js.Func
	doc := win.Get("document")
	if !doc.IsUndefined() && !doc.IsNull() && doc.Get("addEventListener").Type() == js.TypeFunction {
		onVis = js.FuncOf(func(_ js.Value, _ []js.Value) any {
			if doc.Get("visibilityState").String() == "hidden" {
				fn()
			}
			return nil
		})
		doc.Call("addEventListener", "visibilitychange", onVis)
		hasVis = true
	}

	if !hasHide && !hasVis {
		return
	}
	var once sync.Once
	registerCleanup(ctx, func() {
		once.Do(func() {
			if hasHide {
				if win.Get("removeEventListener").Type() == js.TypeFunction {
					win.Call("removeEventListener", "pagehide", onHide)
				}
				onHide.Release()
			}
			if hasVis {
				if doc.Get("removeEventListener").Type() == js.TypeFunction {
					doc.Call("removeEventListener", "visibilitychange", onVis)
				}
				onVis.Release()
			}
		})
	})
}

// OnBeforeUnload is the low-level browser beforeunload leave-prompt hook. When
// fn returns true, ev.preventDefault() is called and ev.returnValue is set to "".
// The listener and js.Func are released automatically on Owner.Dispose() or ctx.Done().
//
// Note: This primitive is distinct from app.OnBeforeUnload(ctx, func()), which
// flushes synchronous state on pagehide and beforeunload without prompting. For
// synchronous state flushing use app.OnBeforeUnload; for unsaved-changes leave
// prompts covering both SPA route navigation and browser unload, prefer
// router.GuardDirty or router.GuardAutoSave.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	if fn == nil || lifecycleScopeClosed(ctx) {
		return
	}
	if hooks, ok := explicitLifecycleHooks(ctx); ok {
		hooks.addBeforeUnload(ctx, fn)
	}

	win := js.Global()
	if win.IsUndefined() || win.IsNull() || win.Get("addEventListener").Type() != js.TypeFunction {
		return
	}

	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if fn() && len(args) > 0 {
			ev := args[0]
			if !ev.IsUndefined() && !ev.IsNull() {
				if ev.Get("preventDefault").Type() == js.TypeFunction {
					ev.Call("preventDefault")
				}
				ev.Set("returnValue", "")
			}
		}
		return nil
	})
	win.Call("addEventListener", "beforeunload", cb)

	var once sync.Once
	registerCleanup(ctx, func() {
		once.Do(func() {
			if win.Get("removeEventListener").Type() == js.TypeFunction {
				win.Call("removeEventListener", "beforeunload", cb)
			}
			cb.Release()
		})
	})
}
