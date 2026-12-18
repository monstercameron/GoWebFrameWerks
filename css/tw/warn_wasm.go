//go:build js && wasm

package tw

import "syscall/js"

func defaultWarnDroppedToken(msg string) {
	global := js.Global()
	if global.IsUndefined() || global.IsNull() {
		return
	}
	con := global.Get("console")
	if con.IsUndefined() || con.IsNull() {
		return
	}
	if con.Get("warn").Type() != js.TypeFunction {
		return
	}
	con.Call("warn", msg)
}
