//go:build js && wasm

package main

import "syscall/js"

func copyToClipboard(text string) {
	defer func() { _ = recover() }()
	nav := js.Global().Get("navigator")
	if nav.IsUndefined() || nav.IsNull() {
		return
	}
	reflectObj := js.Global().Get("Reflect")
	var clip js.Value
	if reflectObj.Type() == js.TypeObject {
		clip = reflectObj.Call("get", nav, "clipboard")
	} else {
		clip = nav.Get("clipboard")
	}
	if clip.IsUndefined() || clip.IsNull() {
		return
	}
	writeText := clip.Get("writeText")
	if writeText.Type() == js.TypeFunction {
		clip.Call("writeText", text)
	}
}

func querySelectorCount(selector string) int {
	defer func() { _ = recover() }()
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return 0
	}
	list := doc.Call("querySelectorAll", selector)
	if list.IsUndefined() || list.IsNull() {
		return 0
	}
	return list.Get("length").Int()
}
