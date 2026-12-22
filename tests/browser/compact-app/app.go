// Package compactapp is the fixture for the hydration-marker and SVG-symbol
// browser test (tests/browser/compact.test.mjs): a list of rows with bound
// values and two icons each, conditionals and a suspense boundary. "/" draws
// the icons from one sprite and "/inline" repeats their shapes in every row.
package compactapp

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Rows is the number of list rows of the page.
const Rows = 200

var redStyle = css.Style(css.Color("rgb(255, 0, 0)"))

// NewApp returns the fixture app.
func NewApp(opts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node { return page(ctx, spriteIcons()) })
	mux.Handle("/inline", func(ctx context.Context, _ *router.Context) h.Node { return page(ctx, inlineIcons()) })
	return app.New(mux, opts...)
}

// icons is how a page draws its two icons: sprite holds their definitions.
type icons struct {
	sprite h.Node
	check  func() h.Node
	remove func() h.Node
}

const (
	checkPath  = "M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4L9 16.2zM2 2h20v3H2V2zm0 20h20v-3H2v3z"
	removePath = "M6 19c0 1.1.9 2 2 2h8c1.1 0 2-.9 2-2V7H6v12zM8 9h8v10H8V9zm7.5-5-1-1h-5l-1 1H5v2h14V4h-3.5z"
)

func page(ctx context.Context, ic icons) h.Node {
	seed := make([]string, Rows)
	for i := range seed {
		seed[i] = "item-" + strconv.Itoa(i)
	}
	rows := rx.NewKeyedList(seed, func(s string) string { return s })
	bump := rx.New(1)
	show := rx.New(true)
	added := 0
	late := rx.NewResource(ctx, func(context.Context) (string, error) { return "loaded", nil })

	return h.Main(
		ic.sprite,
		h.Span(h.ID("red"), redStyle, ic.check()),
		h.P(h.ID("total"), h.TextInt(bump.Get)),
		h.P(h.ID("empty"), h.Text(func(t *rx.Track) string {
			if bump.Get(t) > 1 {
				return "bumped"
			}
			return ""
		})),
		h.Button(h.ID("bump"), h.Type("button"), h.Click(func() { bump.Update(func(n int) int { return n + 1 }) }), h.T("Bump")),
		h.Button(h.ID("toggle"), h.Type("button"), h.Click(func() { show.Update(func(b bool) bool { return !b }) }), h.T("Toggle")),
		h.Button(h.ID("swap"), h.Type("button"), h.Click(func() { rows.Swap(0, 1) }), h.T("Swap")),
		h.Button(h.ID("add"), h.Type("button"), h.Click(func() {
			added++
			rows.Append("added-" + strconv.Itoa(added))
		}), h.T("Add")),
		h.IfElse(show.Get,
			func(context.Context) h.Node { return h.P(h.ID("shown"), h.TextInt(bump.Get)) },
			func(context.Context) h.Node {
				return h.P(h.ID("hidden"), h.Text(func(*rx.Track) string { return "hidden" }))
			},
		),
		h.Suspense(h.P(h.T("loading")), func(context.Context) h.Node {
			return h.Await(late, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.Div(h.ID("late"), h.Span(h.Text(func(t *rx.Track) string { return v.Get(t) + " " + strconv.Itoa(bump.Get(t)) })), ic.check())
			})
		}),
		h.Ul(h.ID("list"), h.For(rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(
				ic.check(),
				h.Span(h.Text(item.Get)),
				h.Strong(h.TextInt(bump.Get)),
				h.Em(h.T("#"), h.TextInt(bump.Get)),
				h.Button(h.Type("button"), h.Click(func() { rows.RemoveKey(item.Peek()) }), ic.remove()),
			)
		})),
	)
}
