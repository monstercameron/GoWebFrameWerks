//go:build js && wasm

package wasmel

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

var _ view.TextSelectionHandle = (*Handle)(nil)

// selectable reports whether the element is connected and exposes a text
// selection. The DOM returns null for selectionStart on non-text input types and
// on elements without a selection, so a non-number here means "no selection".
func (h *Handle) selectable() bool {
	if jsNil(h.el) || !JSBool(h.el.Get("isConnected")) {
		return false
	}
	return h.el.Get("selectionStart").Type() == js.TypeNumber &&
		h.el.Get("selectionEnd").Type() == js.TypeNumber
}

// TextSelection returns the selection offsets in UTF-16 code units.
func (h *Handle) TextSelection() (start, end int, ok bool) {
	if !h.selectable() {
		return 0, 0, false
	}
	return JSInt(h.el.Get("selectionStart")), JSInt(h.el.Get("selectionEnd")), true
}

// SetTextSelection calls setSelectionRange. The browser clamps offsets past the
// end of the value. A DOM exception, such as one from a control that lost its
// selection between the check and the call, is reported as false, not a panic.
func (h *Handle) SetTextSelection(start, end int) (ok bool) {
	if !h.selectable() {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	h.el.Call("setSelectionRange", start, end)
	return true
}

// ReplaceTextSelection replaces the selected text with text through setRangeText,
// which leaves the caret after the inserted text, then dispatches a bubbling input
// event so bound state observes the change.
func (h *Handle) ReplaceTextSelection(text string) (ok bool) {
	start, end, sel := h.TextSelection()
	if !sel {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	h.el.Call("setRangeText", text, start, end, "end")
	opts := js.Global().Get("Object").New()
	opts.Set("bubbles", true)
	h.el.Call("dispatchEvent", js.Global().Get("Event").New("input", opts))
	return true
}
