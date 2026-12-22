//go:build js && wasm

package ui

import "syscall/js"

// goBack returns to the previous page of the tab's history.
func goBack() { js.Global().Get("history").Call("back") }

// raisePageFaults makes the page produce three console cases the bridge test
// asserts: a rejected promise nobody handles, a framework-style warning, and a
// CSP violation from an inline script the strict policy refuses.
func raisePageFaults() {
	w := js.Global()
	w.Get("Promise").Call("reject", w.Get("Error").New("fixture rejection"))
	w.Get("console").Call("warn", "FW-APP-BLOCKING-HANDLER: fixture warning")
	doc := w.Get("document")
	script := doc.Call("createElement", "script")
	script.Set("textContent", "window.injected = 1")
	doc.Get("head").Call("appendChild", script)
}
