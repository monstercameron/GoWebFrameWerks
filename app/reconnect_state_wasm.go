//go:build js && wasm

package app

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

func reconnectSessionStorage() (ss js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			ss = js.Undefined()
			ok = false
		}
	}()
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return js.Undefined(), false
	}
	win, panicVal := jsutil.SafeGet(g, "window")
	if panicVal != nil || win.IsUndefined() || win.IsNull() {
		win = g
	}
	ss, panicVal = jsutil.SafeGet(win, "sessionStorage")
	if panicVal != nil || ss.IsUndefined() || ss.IsNull() {
		return js.Undefined(), false
	}
	return ss, true
}

func writeReconnectRaw(key, val string) (err error) {
	ss, ok := reconnectSessionStorage()
	if !ok {
		return ErrReconnectStorageUnavailable
	}
	defer func() {
		if recover() != nil {
			err = ErrReconnectStorageUnavailable
		}
	}()
	setFn, panicVal := jsutil.SafeGet(ss, "setItem")
	if panicVal != nil || setFn.Type() != js.TypeFunction {
		return ErrReconnectStorageUnavailable
	}
	ss.Call("setItem", key, val)
	return nil
}

func readReconnectRaw(key string) (val string, ok bool) {
	ss, hasSS := reconnectSessionStorage()
	if !hasSS {
		return "", false
	}
	defer func() {
		if recover() != nil {
			val = ""
			ok = false
		}
	}()
	getFn, panicVal := jsutil.SafeGet(ss, "getItem")
	if panicVal != nil || getFn.Type() != js.TypeFunction {
		return "", false
	}
	v := ss.Call("getItem", key)
	if v.Type() != js.TypeString {
		return "", false
	}
	return v.String(), true
}

func deleteReconnectRaw(key string) {
	ss, hasSS := reconnectSessionStorage()
	if !hasSS {
		return
	}
	defer func() {
		_ = recover()
	}()
	remFn, panicVal := jsutil.SafeGet(ss, "removeItem")
	if panicVal != nil || remFn.Type() != js.TypeFunction {
		return
	}
	ss.Call("removeItem", key)
}
