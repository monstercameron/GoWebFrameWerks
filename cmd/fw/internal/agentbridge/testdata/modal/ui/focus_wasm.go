//go:build js && wasm

package ui

import "syscall/js"

// activeElementID returns the id of the focused element, "" when none has an id.
func activeElementID() string {
	return js.Global().Get("document").Get("activeElement").Get("id").String()
}
