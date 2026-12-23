//go:build js && wasm

package app

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// warnFragmentItem reports an item that a fragment leaves out because it needs
// an element. It is compiled out unless the build has -tags fwdev.
func warnFragmentItem(item view.Item) {
	if !devhook.Enabled {
		return
	}
	if what := view.FragmentDrops(item); what != "" {
		devhook.Warn("h: a Fragment has no element, so " + what + " in it has no effect; put it on an element inside or around the Fragment")
	}
}
