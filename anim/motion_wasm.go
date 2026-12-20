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
	if fixed, ok := reducedMotionFixed(ctx); ok {
		return fixed
	}
	if sig, ok := reducedMotionOverride(ctx); ok {
		return sig.Get
	}

	win := js.Global().Get("window")
	if win.Type() != js.TypeObject || win.Get("matchMedia").Type() != js.TypeFunction {
		return rx.Const(false)
	}
	mql := win.Call("matchMedia", "(prefers-reduced-motion: reduce)")
	if mql.Type() != js.TypeObject {
		return rx.Const(false)
	}

	initial := mediaMatches(mql)
	o, hasOwner := rx.OwnerFromContext(ctx)
	if !hasOwner || o.Disposed() {
		return rx.Const(initial)
	}

	sig := rx.New(initial)
	var fn js.Func
	fn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeObject {
			sig.Set(mediaMatches(args[0]))
			return nil
		}
		sig.Set(mediaMatches(mql))
		return nil
	})

	useEventListener := mql.Get("addEventListener").Type() == js.TypeFunction
	if useEventListener {
		mql.Call("addEventListener", "change", fn)
	} else if mql.Get("addListener").Type() == js.TypeFunction {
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

// mediaMatches reads a MediaQueryList's matches flag. Anything other than a
// boolean (a partial host, or a list that was never filled in) reads as false,
// because js.Value.Bool panics on other types.
func mediaMatches(mql js.Value) bool {
	m := mql.Get("matches")
	return m.Type() == js.TypeBoolean && m.Bool()
}
