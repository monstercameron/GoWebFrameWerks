//go:build js && wasm

package offlinepwa

import "syscall/js"

// reloadPage loads the page again, now from the new version.
func reloadPage() {
	js.Global().Get("location").Call("reload")
}
