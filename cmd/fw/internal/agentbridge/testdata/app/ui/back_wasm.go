//go:build js && wasm

package ui

import "syscall/js"

// goBack returns to the previous page of the tab's history.
func goBack() { js.Global().Get("history").Call("back") }
