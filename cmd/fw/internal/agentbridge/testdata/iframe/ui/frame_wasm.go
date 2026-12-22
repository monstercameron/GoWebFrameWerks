//go:build js && wasm

package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

// frameState reports the frame element as the browser has it: its sandbox
// attribute, its allow attribute and whether the ref still resolves.
func frameState(el *h.ElRef) string {
	v, ok := el.JS()
	if !ok || !v.Truthy() {
		return "no element"
	}
	state := "sandbox=absent"
	if v.Call("hasAttribute", "sandbox").Bool() {
		state = "sandbox=" + v.Call("getAttribute", "sandbox").String()
	}
	if v.Call("hasAttribute", "allow").Bool() {
		state += " allow=" + v.Call("getAttribute", "allow").String()
	}
	return state + " connected=" + boolText(v.Get("isConnected").Bool())
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
