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
			return win.Call("confirm", msg).Bool()
		}
	}
	fn := g.Get("confirm")
	if fn.Type() != js.TypeFunction {
		return false
	}
	return g.Call("confirm", msg).Bool()
}
