//go:build js && wasm

package jsutil

import "syscall/js"

// SafeGet reads target[prop] through Reflect.get via js.Value.Call so that
// browser property getters that throw (for example window.indexedDB,
// window.localStorage, window.sessionStorage, window.caches, or document.cookie
// in sandboxed iframes or strict privacy modes) are caught by Go's wasm_exec.js
// call wrapper and returned as a recovered panic value instead of crashing the
// Go Wasm runtime.
func SafeGet(target js.Value, prop string) (val js.Value, panicVal any) {
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), nil
	}
	defer func() {
		if r := recover(); r != nil {
			val = js.Undefined()
			panicVal = r
		}
	}()
	reflectObj := js.Global().Get("Reflect")
	if reflectObj.Type() == js.TypeObject {
		return reflectObj.Call("get", target, prop), nil
	}
	return target.Get(prop), nil
}

// SafeSet writes target[prop] = value through Reflect.set via js.Value.Call so
// that throwing setters (for example document.cookie in sandboxed contexts) are
// caught and returned as a recovered panic value instead of crashing the Go
// Wasm runtime.
func SafeSet(target js.Value, prop string, value any) (panicVal any) {
	if target.IsUndefined() || target.IsNull() {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
		}
	}()
	reflectObj := js.Global().Get("Reflect")
	if reflectObj.Type() == js.TypeObject {
		reflectObj.Call("set", target, prop, value)
		return nil
	}
	target.Set(prop, value)
	return nil
}
