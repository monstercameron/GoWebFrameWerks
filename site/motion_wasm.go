//go:build js && wasm

package main

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type jsHandle struct{ view.ElementHandle }

// JS returns the DOM element behind the handle for web/graphics.Animate.
func (h jsHandle) JS() js.Value {
	raw, ok := h.RawJS()
	if !ok {
		return js.Undefined()
	}
	el, ok := raw.(js.Value)
	if !ok {
		return js.Undefined()
	}
	return el
}

func animHandle(el view.ElementHandle) view.ElementHandle {
	if el == nil {
		return nil
	}
	return jsHandle{el}
}
