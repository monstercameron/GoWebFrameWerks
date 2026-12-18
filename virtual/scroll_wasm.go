//go:build js && wasm

package virtual

import "github.com/monstercameron/GoWebFrameWerks/h"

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
			return ct.Get("scrollTop").Float()
		}
		tgt := raw.Get("target")
		if !tgt.IsUndefined() && !tgt.IsNull() {
			return tgt.Get("scrollTop").Float()
		}
	}
	if el != nil {
		if v, ok := el.JS(); ok && !v.IsUndefined() && !v.IsNull() {
			return v.Get("scrollTop").Float()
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
	return v.Get("clientHeight").Float()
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
