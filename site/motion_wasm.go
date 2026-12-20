//go:build js && wasm

package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"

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

// observeSeen reports the intersection of el with the viewport. ObserveIntersection
// takes a js.Value, which ElRef exposes through JS.
func observeSeen(ctx context.Context, el *h.ElRef) rx.Getter[observers.IntersectionEntry] {
	v, ok := el.JS()
	if !ok {
		return rx.New(observers.IntersectionEntry{}).Get
	}
	return observers.ObserveIntersection(ctx, v, revealOpts)
}
