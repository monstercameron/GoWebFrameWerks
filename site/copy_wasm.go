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

// syncDocumentTheme mirrors the effective theme onto <html data-theme> (so the
// page background, scrollbars and portal layers match) and onto the
// theme-color meta tag used by mobile browser chrome.
func syncDocumentTheme(theme string) {
	defer func() { _ = recover() }()
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return
	}
	doc.Get("documentElement").Call("setAttribute", "data-theme", theme)
	meta := doc.Call("querySelector", `meta[name="theme-color"]`)
	if meta.IsNull() || meta.IsUndefined() {
		return
	}
	color := "#E8ECEA"
	if theme == "dark" {
		color = "#1F2427"
	}
	meta.Call("setAttribute", "content", color)
}
