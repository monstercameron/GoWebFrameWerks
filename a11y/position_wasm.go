//go:build js && wasm

package a11y

import (
	"context"
	"strconv"
	"strings"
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

// formsContainingBlock reports whether a computed style makes its element the
// containing block of position:fixed descendants.
func formsContainingBlock(cs js.Value) bool {
	none := func(prop string) bool {
		v := cs.Get(prop)
		return v.Type() != js.TypeString || v.String() == "" || v.String() == "none"
	}
	if !none("transform") || !none("perspective") || !none("filter") || !none("backdropFilter") {
		return true
	}
	for _, prop := range []string{"contain", "willChange"} {
		v := cs.Get(prop)
		if v.Type() != js.TypeString {
			continue
		}
		for _, word := range []string{"layout", "paint", "strict", "content", "transform", "perspective", "filter"} {
			if strings.Contains(v.String(), word) {
				return true
			}
		}
	}
	return false
}

// parsePx returns the number in a computed length such as "16px", or 0.
func parsePx(v js.Value) float64 {
	if v.Type() != js.TypeString {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(v.String(), "px"), 64)
	if err != nil {
		return 0
	}
	return f
}

// zoomScale returns the viewport pixels per layout pixel that an ancestor's
// CSS zoom gives el, measured on its nearest ancestor wide enough to measure
// reliably (offsetWidth is an integer). It is 1 when nothing is zoomed. It is
// only meaningful when no ancestor forms a containing block, so a transform
// cannot be mistaken for zoom.
func zoomScale(el js.Value) float64 {
	for anc := el.Get("parentElement"); !anc.IsNull() && !anc.IsUndefined(); anc = anc.Get("parentElement") {
		w := anc.Get("offsetWidth")
		if w.Type() != js.TypeNumber || w.Float() < 32 {
			continue
		}
		scale := anc.Call("getBoundingClientRect").Get("width").Float() / w.Float()
		if scale <= 0 || (scale > 0.99 && scale < 1.01) {
			return 1
		}
		return scale
	}
	return 1
}

// measurePopup returns the popup's containing block in viewport pixels and its
// layout size in viewport pixels. The size comes from offsetWidth and
// offsetHeight, not from the bounding rect, so an entrance animation's scale
// does not change where the popup is placed. ok is false when popup has no
// layout yet.
func measurePopup(popup *h.ElRef) (cb containingBlock, size Rect, ok bool) {
	cb.Scale = 1
	if popup == nil {
		return cb, size, false
	}
	el, bound := popup.JS()
	if !bound || el.IsUndefined() || el.IsNull() || el.Get("offsetWidth").Type() != js.TypeNumber {
		return cb, size, false
	}
	win := js.Global()
	scale := 1.0
	style := win.Call("getComputedStyle", el)
	cb.MarginLeft = parsePx(style.Get("marginLeft"))
	cb.MarginTop = parsePx(style.Get("marginTop"))
	found := false
	for anc := el.Get("parentElement"); !anc.IsNull() && !anc.IsUndefined(); anc = anc.Get("parentElement") {
		cs := win.Call("getComputedStyle", anc)
		// An SVG foreignObject is always a containing block.
		if anc.Get("localName").String() != "foreignObject" && !formsContainingBlock(cs) {
			continue
		}
		r := anc.Call("getBoundingClientRect")
		// SVG and MathML elements have no offsetWidth. The computed width of a
		// foreignObject is its size before the drawing is scaled.
		w := parsePx(cs.Get("width"))
		if ow := anc.Get("offsetWidth"); ow.Type() == js.TypeNumber {
			w = ow.Float()
		}
		if w > 0 {
			scale = r.Get("width").Float() / w
		}
		cb.X = r.Get("left").Float() + scale*anc.Get("clientLeft").Float()
		cb.Y = r.Get("top").Float() + scale*anc.Get("clientTop").Float()
		cb.Scale = scale
		found = true
		break
	}
	if !found {
		scale = zoomScale(el)
		cb.Scale = scale
	}
	size = Rect{Width: el.Get("offsetWidth").Float() * scale, Height: el.Get("offsetHeight").Float() * scale}
	return cb, size, size.Width > 0 || size.Height > 0
}

// popupIsRTL reports whether the popup's computed direction is right-to-left.
func popupIsRTL(popup *h.ElRef) bool {
	if popup == nil {
		return false
	}
	el, ok := popup.JS()
	if !ok || el.IsUndefined() || el.IsNull() {
		return false
	}
	dir := js.Global().Call("getComputedStyle", el).Get("direction")
	return dir.Type() == js.TypeString && dir.String() == "rtl"
}

func platformPositionOverlay(ctx context.Context, anchor, popup *h.ElRef, opts PositionOptions) *PositionedOverlay {
	win := js.Global()
	anchorRect, _ := readDOMRect(anchor)
	popupRect, _ := readDOMRect(popup)
	initial := ComputeOverlayPosition(anchorRect, popupRect, readViewportRect(win), opts)
	ov := newPositionedOverlay(anchor, popup, opts, initial)
	// A popup that has no layout yet reports no size; converting against it
	// would invent a containing-block offset, so conversion is skipped for it.
	if cb, size, ok := measurePopup(popup); ok {
		initial = ComputeOverlayPosition(anchorRect, size, readViewportRect(win), resolvePlacement(opts, popupIsRTL(popup)))
		initial = cb.toLocal(initial)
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
		cb, size, sized := measurePopup(popup)
		if sized {
			pRect = size
		}
		pos := ComputeOverlayPosition(aRect, pRect, vp, resolvePlacement(opts, popupIsRTL(popup)))
		if sized {
			pos = cb.toLocal(pos)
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
