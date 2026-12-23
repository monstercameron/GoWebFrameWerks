//go:build js && wasm

package main

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// firstRenderFade is an entrance that starts at opacity 0, so an element whose
// entrance never plays shows up as invisible.
var firstRenderFade = anim.Fade(anim.WithDuration(300 * time.Millisecond))

type firstRenderRow struct {
	ID    string
	Seats int
}

// mountFirstRender mounts the first-render scenario: a hash-routed, client-only
// app whose screens start an animation while they are first built. Each screen
// is reachable by loading its URL (the client shell builds it) or by a link
// click (a client route change).
func mountFirstRender() {
	mux := router.New(router.WithHashMode())
	mux.Layout(firstRenderLayout, func(r *router.Mux) {
		r.HandleIndex(firstRenderHome)
		r.Handle("/if", firstRenderIf)
		r.Handle("/presence", firstRenderPresence)
		r.Handle("/flip", firstRenderFLIP)
		r.Handle("/replay", firstRenderReplay)
		r.Handle("/key", firstRenderKey)
		r.Handle("/swap", firstRenderSwap)
		r.Handle("/svg", firstRenderSVG)
	})
	_ = app.New(mux).Mount("#app")
}

func firstRenderLayout(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
	return h.Div(h.TestID("fr-shell"), outlet)
}

func firstRenderHome(_ context.Context, _ *router.Context) h.Node {
	links := []string{"if", "presence", "flip", "replay", "key"}
	items := make([]h.Item, 0, len(links))
	for _, l := range links {
		items = append(items, router.Link("/"+l, h.TestID("link-"+l), h.T(l)))
	}
	return h.Nav(items...)
}

func firstRenderIf(_ context.Context, _ *router.Context) h.Node {
	return anim.If(func(*rx.Track) bool { return true }, firstRenderFade, func(context.Context) h.Node {
		return h.Div(h.TestID("fr-target"), h.T("anim.If"))
	})
}

func firstRenderPresence(_ context.Context, _ *router.Context) h.Node {
	return anim.Presence(func(*rx.Track) bool { return true }, firstRenderFade,
		func(context.Context, rx.Read[anim.Phase]) h.Node {
			return h.Div(h.TestID("fr-target"), h.T("anim.Presence"))
		})
}

func firstRenderFLIP(_ context.Context, _ *router.Context) h.Node {
	rows := rx.NewKeyedListEqual(
		[]firstRenderRow{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		func(r firstRenderRow) string { return r.ID },
		func(x, y firstRenderRow) bool { return x == y },
	)
	enter := firstRenderFade
	// The list sits inside an h.If, so its rows are built under a parent that
	// is not in the page yet.
	return h.Div(h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node {
		return h.Div(anim.ForFLIP(rows, anim.FLIPOpts{Duration: 300 * time.Millisecond, Enter: &enter},
			func(_ context.Context, row rx.Read[firstRenderRow], _ rx.Read[int]) h.Node {
				return h.Div(h.TestID("fr-target-"+row.Peek().ID), h.T(row.Peek().ID))
			}))
	}))
}

func firstRenderReplay(_ context.Context, _ *router.Context) h.Node {
	return h.Div(h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node {
		return h.Div(h.TestID("fr-target"), h.T("anim.Replay"),
			anim.Replay(func(*rx.Track) int { return 0 }, firstRenderFade, anim.ReplayOnMount()))
	}))
}

// firstRenderKey puts an h.Key directly inside buttons, the shape of a grid
// tile whose art follows a signal: first, between and after other children,
// with SVG content, and inside the rows of a keyed list.
func firstRenderKey(_ context.Context, _ *router.Context) h.Node {
	n := rx.New(1)
	art := func(_ context.Context, k int) h.Node {
		return h.Svg(h.ViewBox("0 0 8 8"), h.SVGRect(h.Width(strconv.Itoa(k)), h.Height("4")))
	}
	key := func() h.Node { return h.Key(n.Get, art) }
	tile := func(id string, items ...h.Item) h.Node {
		return h.Button(append([]h.Item{h.TestID(id), h.Type("button")}, items...)...)
	}
	rows := rx.NewKeyedListEqual(
		[]firstRenderRow{{ID: "r1", Seats: 1}, {ID: "r2", Seats: 1}},
		func(r firstRenderRow) string { return r.ID },
		func(x, y firstRenderRow) bool { return x == y },
	)
	return h.Div(
		h.Button(h.TestID("fr-bump"), h.Click(func() { n.Update(func(v int) int { return v + 1 }) }), h.T("bump")),
		tile("fr-tile-only", key()),
		tile("fr-tile-first", key(), h.Span(h.T("after")), h.Div(h.T("more"))),
		tile("fr-tile-mid", h.Span(h.T("before")), key(), h.Div(h.T("more"))),
		tile("fr-tile-last", h.Span(h.T("before")), h.Div(h.T("more")), key()),
		h.Button(h.TestID("fr-bump-rows"), h.T("bump rows"), h.Click(func() {
			for _, r := range rows.PeekAll() {
				rows.UpdateKey(r.ID, func(r *firstRenderRow) { r.Seats++ })
			}
		})),
		// The tile's key follows its own row, as a grid tile whose art follows its seats does.
		anim.ForFLIP(rows, anim.FLIPOpts{Duration: 100 * time.Millisecond}, func(_ context.Context, row rx.Read[firstRenderRow], _ rx.Read[int]) h.Node {
			return h.Button(h.TestID("fr-tile-row-"+row.Peek().ID), h.Type("button"),
				anim.Replay(func(t *rx.Track) int { return row.Get(t).Seats }, firstRenderFade),
				h.Key(func(t *rx.Track) int { return row.Get(t).Seats }, art), h.Span(h.T(row.Peek().ID)))
		}),
	)
}

// firstRenderSwap holds entrances inside branches that h.Key swaps and rows that
// arrive later, directly and below another control (issue #238).
func firstRenderSwap(_ context.Context, _ *router.Context) h.Node {
	n := rx.New(1)
	always := func(*rx.Track) bool { return true }
	enter := func(id string) h.Node {
		return anim.If(always, firstRenderFade, func(context.Context) h.Node { return h.Div(h.TestID(id), h.T(id)) })
	}
	key := func(node func() h.Node) h.Node {
		return h.Key(n.Get, func(context.Context, int) h.Node { return node() })
	}
	return h.Div(
		h.Button(h.TestID("fr-swap"), h.T("swap"), h.Click(func() { n.Update(func(v int) int { return v + 1 }) })),
		h.Div(key(func() h.Node { return enter("sw-key") })),
		h.Div(key(func() h.Node { return h.Div(enter("sw-key-div")) })),
		h.Div(h.Span(h.T("before")), key(func() h.Node { return h.Div(key(func() h.Node { return h.P(enter("sw-key-key")) })) })),
		h.Div(h.If(always, func(context.Context) h.Node { return key(func() h.Node { return h.Div(enter("sw-if-key")) }) })),
		h.Div(h.ForSlice(func(t *rx.Track) []int {
			v := n.Get(t)
			return []int{-v, 0, v}
		}, strconv.Itoa, func(a, b int) bool { return a == b }, func(_ context.Context, r rx.Read[int], _ rx.Read[int]) h.Node {
			id := "sw-row-" + strconv.Itoa(r.Peek())
			return h.Div(h.Div(enter(id)))
		})),
	)
}

// firstRenderSVG draws shapes inside an svg after the first mount: a branch, rows
// and HTML in a foreignObject (issue #234).
func firstRenderSVG(_ context.Context, _ *router.Context) h.Node {
	n := rx.New(1)
	shapes := func(v int) h.Node {
		return h.G(h.Circle(h.Attr("r", "20"), h.Attr("cx", strconv.Itoa(20*v)), h.Attr("cy", "50")),
			h.G(h.Elem("image", h.Attr("width", "20"), h.Attr("height", "20"))))
	}
	ints := func(t *rx.Track) []int {
		out := make([]int, n.Get(t))
		for i := range out {
			out[i] = i
		}
		return out
	}
	return h.Div(
		h.Button(h.TestID("fr-more"), h.T("more"), h.Click(func() { n.Update(func(v int) int { return v + 1 }) })),
		h.Svg(h.TestID("svg-key"), h.ViewBox("0 0 100 100"), h.G(h.Key(n.Get, func(_ context.Context, v int) h.Node { return shapes(v) }))),
		h.Svg(h.TestID("svg-if"), h.ViewBox("0 0 100 100"), h.If(func(t *rx.Track) bool { return n.Get(t) > 1 }, func(context.Context) h.Node { return shapes(1) })),
		h.Svg(h.TestID("svg-for"), h.ViewBox("0 0 100 100"), h.G(h.ForSlice(ints, strconv.Itoa, func(a, b int) bool { return a == b },
			func(_ context.Context, r rx.Read[int], _ rx.Read[int]) h.Node { return shapes(r.Peek()) }))),
		h.Svg(h.TestID("svg-html"), h.ViewBox("0 0 100 100"), h.ForeignObject(h.Width("100"), h.Height("100"),
			h.Key(n.Get, func(_ context.Context, v int) h.Node { return h.P(h.T(strconv.Itoa(v))) }))),
	)
}
