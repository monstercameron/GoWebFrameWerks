//go:build js && wasm

package router

import "syscall/js"

func defaultDirtyConfirm(msg string) bool {
	win := js.Global()
	if win.IsUndefined() || win.IsNull() {
		return false
	}
	fn := win.Get("confirm")
	if fn.Type() != js.TypeFunction {
		return false
	}
	return win.Call("confirm", msg).Bool()
}
