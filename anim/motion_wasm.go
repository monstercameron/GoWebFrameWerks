//go:build js && wasm

package anim

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MotionPreference returns a reactive reader reporting true when the user's
// system/browser prefers reduced motion ("(prefers-reduced-motion: reduce)").
// When ctx carries an rx.Owner, changes to the media query update the returned
// reader reactively and clean up the JS listener on Owner disposal.
func MotionPreference(ctx context.Context) rx.Getter[bool] {
	if sig, ok := reducedMotionOverride(ctx); ok {
		return sig.Get
	}

	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() || win.Get("matchMedia").IsUndefined() {
		return rx.Const(false)
	}
	mql := win.Call("matchMedia", "(prefers-reduced-motion: reduce)")
	if mql.IsUndefined() || mql.IsNull() {
		return rx.Const(false)
	}

	initial := mql.Get("matches").Bool()
	o, hasOwner := rx.OwnerFromContext(ctx)
	if !hasOwner || o.Disposed() {
		return rx.Const(initial)
	}

	sig := rx.New(initial)
	var fn js.Func
	fn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			sig.Set(args[0].Get("matches").Bool())
			return nil
		}
		sig.Set(mql.Get("matches").Bool())
		return nil
	})

	useEventListener := !mql.Get("addEventListener").IsUndefined()
	if useEventListener {
		mql.Call("addEventListener", "change", fn)
	} else if !mql.Get("addListener").IsUndefined() {
		mql.Call("addListener", fn)
	} else {
		fn.Release()
		return rx.Const(initial)
	}

	o.OnCleanup(func() {
		if useEventListener {
			mql.Call("removeEventListener", "change", fn)
		} else {
			mql.Call("removeListener", fn)
		}
		fn.Release()
	})

	return sig.Get
}
