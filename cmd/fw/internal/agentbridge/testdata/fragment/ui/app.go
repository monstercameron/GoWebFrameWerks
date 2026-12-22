// Package ui is the page of the RawFragment browser proof.
package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// NewApp is the application both the server and the Wasm client mount.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux)
}

// HomePage places fragments at the edges of text, as several roots, as table
// rows, next to comments that look like framework markers, as nothing, and in
// an If, an IfElse and a keyed For that moves them.
func HomePage(context.Context, *router.Context) h.Node {
	on := rx.New(false).DevKey("on")
	keys := rx.NewKeyedList([]string{"a1", "b2", "c3"}, func(s string) string { return s }).DevKey("keys")

	return h.Main(
		h.Div(h.ID("prose"),
			h.T("lead "),
			h.RawFragment(sanitize.TrustedHTML("<b>bold</b> text")),
			h.T(" tail"),
		),
		h.Table(h.ID("tbl"), h.Tbody(
			h.RawFragment(sanitize.TrustedHTML("<tr><td>r1</td></tr><tr><td>r2</td></tr>")),
		)),
		h.Div(h.ID("roots"), h.RawFragment(sanitize.TrustedHTML("<p>root-a</p>mid<p>root-b</p>"))),
		h.Div(h.ID("marker"), h.RawFragment(sanitize.TrustedHTML("<!--$--><span>look</span><!--$-->"))),
		h.Div(h.ID("empty"), h.RawFragment(sanitize.TrustedHTML(""))),
		h.Button(h.ID("toggle"), h.Type("button"), h.Click(func() { on.Update(func(v bool) bool { return !v }) }), h.T("Toggle")),
		h.Div(h.ID("swap"),
			h.IfElse(on.Get,
				func(context.Context) h.Node { return h.RawFragment(sanitize.TrustedHTML("<em>on</em>")) },
				func(context.Context) h.Node { return h.RawFragment(sanitize.TrustedHTML("<s>off</s>")) },
			),
			h.If(on.Get, func(context.Context) h.Node { return h.RawFragment(sanitize.TrustedHTML("<u>extra</u>")) }),
		),
		h.Button(h.ID("swapkeys"), h.Type("button"), h.Click(func() { keys.Swap(0, 2) }), h.T("Swap")),
		h.Div(h.ID("list"), h.For(keys, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.RawFragment(sanitize.TrustedHTML("<i>" + item.Peek() + "</i>"))
		})),
	)
}
