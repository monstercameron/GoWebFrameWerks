//go:build js && wasm

package a11y

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func readDOMRect(ref *h.ElRef) (Rect, bool) {
	if ref == nil {
		return Rect{}, false
	}
	el, ok := ref.JS()
	if !ok || el.IsUndefined() || el.IsNull() {
		return Rect{}, false
	}
	fn := el.Get("getBoundingClientRect")
	if fn.Type() != js.TypeFunction {
		return Rect{}, false
	}
	dr := el.Call("getBoundingClientRect")
	if dr.IsUndefined() || dr.IsNull() {
		return Rect{}, false
	}
	return Rect{
		X:      dr.Get("left").Float(),
		Y:      dr.Get("top").Float(),
		Width:  dr.Get("width").Float(),
		Height: dr.Get("height").Float(),
	}, true
}

func readViewportRect(win js.Value) Rect {
	if win.IsUndefined() || win.IsNull() {
		return Rect{}
	}
	var w, h float64
	if vw := win.Get("innerWidth"); vw.Type() == js.TypeNumber {
		w = vw.Float()
	}
	if vh := win.Get("innerHeight"); vh.Type() == js.TypeNumber {
		h = vh.Float()
	}
	return Rect{X: 0, Y: 0, Width: w, Height: h}
}

func platformPositionOverlay(ctx context.Context, anchor, popup *h.ElRef, opts PositionOptions) *PositionedOverlay {
	win := js.Global()
	anchorRect, _ := readDOMRect(anchor)
	popupRect, _ := readDOMRect(popup)
	initial := ComputeOverlayPosition(anchorRect, popupRect, readViewportRect(win), opts)
	ov := newPositionedOverlay(anchor, popup, opts, initial)
	// A popup that has no layout yet reports a zero rect; converting against it
	// would invent a containing-block offset, so conversion is skipped for it.
	if popupRect.Width > 0 || popupRect.Height > 0 {
		initial = toContainingBlockCoords(initial, popupRect, 0, 0)
		ov.x.Set(initial.X)
		ov.y.Set(initial.Y)
	}

	update := func() {
		aRect, aOK := readDOMRect(anchor)
		if !aOK {
			return
		}
		pRect, _ := readDOMRect(popup)
		vp := readViewportRect(win)
		pos := ComputeOverlayPosition(aRect, pRect, vp, opts)
		if pRect.Width > 0 || pRect.Height > 0 {
			// Measured while translated by the values currently applied.
			pos = toContainingBlockCoords(pos, pRect, ov.x.Peek(), ov.y.Peek())
		}
		if ov.x.Peek() != pos.X {
			ov.x.Set(pos.X)
		}
		if ov.y.Peek() != pos.Y {
			ov.y.Set(pos.Y)
		}
		if ov.placement.Peek() != pos.Placement {
			ov.placement.Set(pos.Placement)
		}
	}
	ov.updateFn = update

	if win.IsUndefined() || win.IsNull() || win.Get("addEventListener").Type() != js.TypeFunction {
		return ov
	}

	var released bool
	var mu sync.Mutex
	onEvent := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		mu.Lock()
		done := released
		mu.Unlock()
		if done {
			return nil
		}
		update()
		return nil
	})

	objCtor := win.Get("Object")
	scrollOpts := objCtor.New()
	scrollOpts.Set("capture", true)
	scrollOpts.Set("passive", true)
	resizeOpts := objCtor.New()
	resizeOpts.Set("passive", true)

	win.Call("addEventListener", "scroll", onEvent, scrollOpts)
	win.Call("addEventListener", "resize", onEvent, resizeOpts)

	if owner, ok := rx.OwnerFromContext(ctx); ok {
		var once sync.Once
		owner.OnCleanup(func() {
			once.Do(func() {
				mu.Lock()
				released = true
				mu.Unlock()
				if win.Get("removeEventListener").Type() == js.TypeFunction {
					win.Call("removeEventListener", "scroll", onEvent, scrollOpts)
					win.Call("removeEventListener", "resize", onEvent, resizeOpts)
				}
				onEvent.Release()
			})
		})
	}

	return ov
}
