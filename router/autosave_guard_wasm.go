//go:build js && wasm

package router

import "syscall/js"

func defaultDirtyConfirm(msg string) bool {
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return false
	}
	if win := g.Get("window"); !win.IsUndefined() && !win.IsNull() {
		if fn := win.Get("confirm"); fn.Type() == js.TypeFunction {
			return confirmed(win.Call("confirm", msg))
		}
	}
	fn := g.Get("confirm")
	if fn.Type() != js.TypeFunction {
		return false
	}
	return confirmed(g.Call("confirm", msg))
}

// confirmed reports whether confirm answered true. A page, an embedding app or
// a test tool can replace confirm with a function that returns nothing or a
// Promise. That is not a yes, so the navigation stays blocked.
func confirmed(v js.Value) bool {
	return v.Type() == js.TypeBoolean && v.Bool()
}
