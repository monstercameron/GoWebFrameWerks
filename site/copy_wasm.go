//go:build js && wasm

package main

import "syscall/js"

// copyToClipboard writes text to the clipboard and reports whether the browser
// allowed it. done runs exactly once.
func copyToClipboard(text string, done func(ok bool)) {
	clip := js.Global().Get("navigator").Get("clipboard")
	if clip.IsUndefined() || clip.IsNull() {
		done(false)
		return
	}
	var resolved, rejected js.Func
	settle := func(ok bool) js.Func {
		return js.FuncOf(func(js.Value, []js.Value) any {
			resolved.Release()
			rejected.Release()
			done(ok)
			return nil
		})
	}
	resolved, rejected = settle(true), settle(false)
	clip.Call("writeText", text).Call("then", resolved, rejected)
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
