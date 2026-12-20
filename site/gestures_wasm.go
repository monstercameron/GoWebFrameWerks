//go:build js && wasm

package main

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// beginDrag marks a drag as a move and hands the browser a payload. Firefox
// starts no drag without one, and the drop reads nothing from it: the demos
// keep the dragged key in a signal.
func beginDrag(e h.Event, payload string) {
	raw, ok := e.Raw()
	if !ok {
		return
	}
	if dt := raw.Get("dataTransfer"); dt.Truthy() {
		dt.Set("effectAllowed", "move")
		dt.Call("setData", "text/plain", payload)
	}
}

// setDropEffect sets the cursor a drop target shows: "move", "copy" or "none".
func setDropEffect(e h.Event, effect string) {
	raw, ok := e.Raw()
	if !ok {
		return
	}
	if dt := raw.Get("dataTransfer"); dt.Truthy() {
		dt.Set("dropEffect", effect)
	}
}

// beforeInputData reads what a beforeinput event is about to insert and its
// inputType. The portable event snapshot carries neither.
func beforeInputData(e h.Event) (data, inputType string) {
	raw, ok := e.Raw()
	if !ok {
		return "", ""
	}
	if d := raw.Get("data"); d.Type() == js.TypeString {
		data = d.String()
	}
	if it := raw.Get("inputType"); it.Type() == js.TypeString {
		inputType = it.String()
	}
	return data, inputType
}

// copyText replaces what a copy event puts on the clipboard.
func copyText(e h.Event, text string) bool {
	raw, ok := e.Raw()
	if !ok {
		return false
	}
	cd := raw.Get("clipboardData")
	if !cd.Truthy() {
		return false
	}
	cd.Call("setData", "text/plain", text)
	raw.Call("preventDefault")
	return true
}
