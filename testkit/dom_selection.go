//go:build !js || !wasm

package testkit

import (
	"strings"
	"unicode/utf16"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Selection returns the selection of the element as UTF-16 code-unit offsets, the
// headless equivalent of h.ElRef.Selection. It returns ok == false for a detached
// element or one without a selection, such as a non-text input type.
func (e *TestEl) Selection() (h.TextSelection, bool) {
	if e == nil || e.dom == nil || e.node == nil {
		return h.TextSelection{}, false
	}
	e.dom.mu.RLock()
	defer e.dom.mu.RUnlock()
	if !selectableLocked(e.node) || !connectedLocked(e.node, e.dom.root) {
		return h.TextSelection{}, false
	}
	start, end := selectionLocked(e.node)
	return h.TextSelection{Start: start, End: end}, true
}

// SetSelection selects the UTF-16 range sel, the headless equivalent of
// h.ElRef.SetSelection. Offsets past the value length are clamped. It returns
// false for a negative or reversed range, a detached element, or a control without
// a selection.
func (e *TestEl) SetSelection(sel h.TextSelection) bool {
	if e == nil || e.dom == nil || e.node == nil || sel.Start < 0 || sel.End < sel.Start {
		return false
	}
	e.dom.mu.Lock()
	defer e.dom.mu.Unlock()
	if !selectableLocked(e.node) || !connectedLocked(e.node, e.dom.root) {
		return false
	}
	units := len(utf16.Encode([]rune(controlValueLocked(e.node))))
	e.node.selStart = min(sel.Start, units)
	e.node.selEnd = min(sel.End, units)
	e.node.selSet = true
	return true
}

// ReplaceSelection replaces the selected text with text, places the caret after
// it, invokes BindValueItem.Write when bound, and dispatches a bubbling input
// event, mirroring h.ElRef.ReplaceSelection. It returns false, and changes
// nothing, when Selection would return false.
func (e *TestEl) ReplaceSelection(text string) bool {
	if e == nil || e.dom == nil || e.node == nil {
		return false
	}
	e.dom.mu.Lock()
	if !selectableLocked(e.node) || !connectedLocked(e.node, e.dom.root) {
		e.dom.mu.Unlock()
		return false
	}
	units := utf16.Encode([]rune(controlValueLocked(e.node)))
	start, end := selectionLocked(e.node)
	inserted := utf16.Encode([]rune(text))
	next := make([]uint16, 0, len(units)-(end-start)+len(inserted))
	next = append(next, units[:start]...)
	next = append(next, inserted...)
	next = append(next, units[end:]...)

	value := string(utf16.Decode(next))
	e.node.value = value
	e.node.hasValue = true
	e.node.selStart = start + len(inserted)
	e.node.selEnd = e.node.selStart
	e.node.selSet = true
	bv := e.node.bindVal
	e.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write(value)
	}
	e.dispatchEvent("input", view.EventData{Type: "input", Value: value, DataText: text})
	e.dom.Flush()
	return true
}

var _ view.TextSelectionHandle = (*headlessHandle)(nil)

// TextSelection implements view.TextSelectionHandle.
func (hd *headlessHandle) TextSelection() (start, end int, ok bool) {
	if hd == nil || hd.dom == nil || hd.el == nil {
		return 0, 0, false
	}
	sel, ok := (&TestEl{dom: hd.dom, node: hd.el}).Selection()
	return sel.Start, sel.End, ok
}

// SetTextSelection implements view.TextSelectionHandle.
func (hd *headlessHandle) SetTextSelection(start, end int) bool {
	if hd == nil || hd.dom == nil || hd.el == nil {
		return false
	}
	return (&TestEl{dom: hd.dom, node: hd.el}).SetSelection(h.TextSelection{Start: start, End: end})
}

// ReplaceTextSelection implements view.TextSelectionHandle.
func (hd *headlessHandle) ReplaceTextSelection(text string) bool {
	if hd == nil || hd.dom == nil || hd.el == nil {
		return false
	}
	return (&TestEl{t: hd.dom.t, dom: hd.dom, node: hd.el}).ReplaceSelection(text)
}

// selectableLocked reports whether n exposes a text selection. It mirrors the DOM:
// textarea and the text-like input types only. Caller holds dom.mu.
func selectableLocked(n *domNode) bool {
	if n.kind != kindElement {
		return false
	}
	switch n.tag {
	case "textarea":
		return true
	case "input":
		switch strings.ToLower(n.attrs["type"]) {
		case "", "text", "search", "url", "tel", "password":
			return true
		}
	}
	return false
}

// connectedLocked reports whether n is attached below root. Caller holds dom.mu.
func connectedLocked(n, root *domNode) bool {
	for cur := n; cur != nil; cur = cur.parent {
		if cur == root {
			return true
		}
	}
	return false
}

// selectionLocked returns the selection offsets of n in UTF-16 code units. A
// control whose selection was never set has a collapsed caret at the end of its
// value, as a browser does. Caller holds dom.mu.
func selectionLocked(n *domNode) (start, end int) {
	units := len(utf16.Encode([]rune(controlValueLocked(n))))
	if !n.selSet {
		return units, units
	}
	return min(n.selStart, units), min(n.selEnd, units)
}
