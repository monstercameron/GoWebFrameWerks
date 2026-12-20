//go:build js && wasm && !fwdev

package app

import "syscall/js"

// checkDuplicateIDs is a no-op outside fwdev builds; the scan is dev-only.
func checkDuplicateIDs(js.Value) {}
