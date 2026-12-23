//go:build js && wasm

package observers

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SetVisualViewport is a no-op on js/wasm.
func (m *Mocks) SetVisualViewport(_ VisualViewportEntry) {}

// VisualViewport returns a getter tracking window.visualViewport, the part of
// the page that is not behind an on-screen keyboard or outside a pinch zoom. It
// changes at most once per frame, and stops when ctx ends or its rx.Owner is
// disposed. In a browser without visualViewport it is the layout viewport, with
// Scale 1 and Covered 0.
//
// To keep a bar above the keyboard, bind its bottom to Covered.
func VisualViewport(ctx context.Context) rx.Getter[VisualViewportEntry] {
	win := js.Global()
	vv := win.Get("visualViewport")
	sig := rx.New(readVisualViewport(win, vv))
	if win.Get("addEventListener").Type() != js.TypeFunction {
		return sig.Get
	}

	// Both events fire many times in a frame while a keyboard opens.
	pending := false
	var frame js.Value
	hasFrames := win.Get("requestAnimationFrame").Type() == js.TypeFunction
	update := js.FuncOf(func(js.Value, []js.Value) any {
		pending = false
		sig.Set(readVisualViewport(win, vv))
		return nil
	})
	onChange := js.FuncOf(func(js.Value, []js.Value) any {
		switch {
		case !hasFrames:
			sig.Set(readVisualViewport(win, vv))
		case !pending:
			pending = true
			frame = win.Call("requestAnimationFrame", update)
		}
		return nil
	})

	// The layout viewport can change alone, for example when a page asks for
	// interactive-widget=resizes-content.
	win.Call("addEventListener", "resize", onChange)
	if isJSObject(vv) {
		vv.Call("addEventListener", "resize", onChange)
		vv.Call("addEventListener", "scroll", onChange)
	}
	registerCleanup(ctx, func() {
		win.Call("removeEventListener", "resize", onChange)
		if isJSObject(vv) {
			vv.Call("removeEventListener", "resize", onChange)
			vv.Call("removeEventListener", "scroll", onChange)
		}
		if pending {
			win.Call("cancelAnimationFrame", frame)
		}
		onChange.Release()
		update.Release()
	})
	return sig.Get
}

func readVisualViewport(win, vv js.Value) VisualViewportEntry {
	inner := SizeEntry{Width: jsNumber(win.Get("innerWidth")), Height: jsNumber(win.Get("innerHeight"))}
	var client SizeEntry
	// In quirks mode clientHeight is the height of the whole page.
	if doc := win.Get("document"); isJSObject(doc) && doc.Get("compatMode").String() != "BackCompat" {
		if root := doc.Get("documentElement"); isJSObject(root) {
			client = SizeEntry{Width: jsNumber(root.Get("clientWidth")), Height: jsNumber(root.Get("clientHeight"))}
		}
	}
	layout := layoutViewport(inner, client)
	if !isJSObject(vv) {
		return wholeViewport(layout)
	}
	v := VisualViewportEntry{
		Width:      jsNumber(vv.Get("width")),
		Height:     jsNumber(vv.Get("height")),
		OffsetTop:  jsNumber(vv.Get("offsetTop")),
		OffsetLeft: jsNumber(vv.Get("offsetLeft")),
		Scale:      jsNumber(vv.Get("scale")),
	}
	v.Covered = coveredPixels(layout, v)
	return v
}
