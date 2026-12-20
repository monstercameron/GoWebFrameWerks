//go:build js && wasm && fwdev

package app

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

// checkDuplicateIDs schedules a duplicate DOM id scan of doc. Only fwdev builds link devtools,
// so non-fwdev Wasm binaries add no devtools bytes.
func checkDuplicateIDs(doc js.Value) {
	devtools.CheckDuplicateIDs(doc)
}
