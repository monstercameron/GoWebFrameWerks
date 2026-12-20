//go:build js && wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountWheel mounts two scrollable boxes: one whose OnWheel asks for
// Prevent, one whose OnWheel does not. The wheel tests check that only the
// second one scrolls.
func mountWheel() {
	_ = app.Mount("#app", wheelScenario)
}

func wheelBox(id string, count *rx.Signal[int], opts ...h.EventOption) h.Node {
	return h.Div(
		h.TestID(id),
		css.Style(
			css.Width(css.Px(300)), css.Height(css.Px(150)),
			css.Overflow("auto"), css.Bg("rgb(229, 231, 235)"),
		),
		h.OnWheel(func(h.Event) { count.Update(func(n int) int { return n + 1 }) }, opts...),
		h.Div(css.Style(css.Height(css.Px(2000))), h.T("tall content")),
	)
}

func wheelScenario(context.Context) h.Node {
	prevented, plain := rx.New(0), rx.New(0)
	return h.Div(
		wheelBox("prevent-box", prevented, h.Prevent()),
		wheelBox("plain-box", plain),
		h.Span(h.TestID("prevent-count"), h.TextInt(prevented.Get)),
		h.Span(h.TestID("plain-count"), h.TextInt(plain.Get)),
	)
}
