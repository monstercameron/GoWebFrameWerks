//go:build js && wasm

package virtual

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

// scrollNumber returns v as a float, or 0 when the property is missing or not
// a number. js.Value.Float panics on any other type, and a partial host or a
// custom element can expose scrollTop as a string or leave it undefined.
func scrollNumber(v js.Value) float64 {
	if v.Type() != js.TypeNumber {
		return 0
	}
	return v.Float()
}

func observeTarget(el *h.ElRef) any {
	if el == nil {
		return nil
	}
	v, ok := el.JS()
	if !ok {
		return nil
	}
	return v
}

func readScrollTop(ev h.Event, el *h.ElRef) float64 {
	if raw, ok := ev.Raw(); ok && !raw.IsUndefined() && !raw.IsNull() {
		ct := raw.Get("currentTarget")
		if !ct.IsUndefined() && !ct.IsNull() {
			return scrollNumber(ct.Get("scrollTop"))
		}
		tgt := raw.Get("target")
		if !tgt.IsUndefined() && !tgt.IsNull() {
			return scrollNumber(tgt.Get("scrollTop"))
		}
	}
	if el != nil {
		if v, ok := el.JS(); ok && !v.IsUndefined() && !v.IsNull() {
			return scrollNumber(v.Get("scrollTop"))
		}
	}
	return 0
}

func readClientHeight(el *h.ElRef) float64 {
	if el == nil {
		return 0
	}
	v, ok := el.JS()
	if !ok || v.IsUndefined() || v.IsNull() {
		return 0
	}
	return scrollNumber(v.Get("clientHeight"))
}

func writeScrollTop(el *h.ElRef, px float64) {
	if el == nil {
		return
	}
	v, ok := el.JS()
	if !ok || v.IsUndefined() || v.IsNull() {
		return
	}
	if px < 0 {
		px = 0
	}
	v.Set("scrollTop", px)
}

// rowsInUse returns a function that reports whether a drawn row holds the focus
// or a part of the selected text. It returns nil when no row can.
func rowsInUse(container *h.ElRef) func(row *h.ElRef) bool {
	root, ok := container.JS()
	if !ok {
		return nil
	}
	doc := js.Global().Get("document")
	active := doc.Get("activeElement")
	if tree := root.Call("getRootNode").Get("activeElement"); tree.Truthy() {
		active = tree // inside a shadow root
	}
	focused := active.Truthy() && !active.Equal(root) && root.Call("contains", active).Bool()

	var selected js.Value
	if sel := doc.Call("getSelection"); sel.Truthy() && sel.Get("rangeCount").Int() > 0 && !sel.Get("isCollapsed").Bool() {
		selected = sel.Call("getRangeAt", 0)
	}
	if !focused && !selected.Truthy() {
		return nil
	}
	return func(row *h.ElRef) bool {
		el, ok := row.JS()
		if !ok {
			return false
		}
		return (focused && el.Call("contains", active).Bool()) ||
			(selected.Truthy() && selected.Call("intersectsNode", el).Bool())
	}
}

// newFrames returns a function that runs fn in the next animation frame, and one
// that cancels what is still pending.
func newFrames() (next func(fn func()), stop func()) {
	frames := graphics.NewFrameScheduler()
	next = func(fn func()) {
		frames.Subscribe(func(float64) bool {
			fn()
			return false
		})
	}
	return next, frames.Close
}
