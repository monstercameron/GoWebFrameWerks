//go:build js && wasm

// Command fixture is the page the devtools-extension e2e test inspects. Build it
// with -tags fwdev, as fw dev does, so window.__FW_DEVTOOLS__ exists. It has a
// named root component, a dev-keyed counter signal, and a keyed list whose rows
// are named components with keys, so the panel has a tree to show and a signal
// to edit.
package main

import (
	"context"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type row struct {
	ID    int
	Label string
}

func main() {
	_ = app.Mount("#app", root)
}

func root(ctx context.Context) h.Node {
	rx.DevName(ctx, "FixtureApp")
	count := rx.New(0).DevKey("fixture.count")
	// An unkeyed signal: the panel lists it as auto-named and read-only.
	status := rx.New("ready")
	items := rx.NewKeyedList([]row{{ID: 41, Label: "apples"}, {ID: 42, Label: "pears"}, {ID: 43, Label: "plums"}},
		func(r row) int { return r.ID })
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		n := count.Get(t)
		// __asyncProbe is defined by the page. It schedules a timer that throws, so the async
		// stack of that throw shows the effect and the event that caused it.
		if probe := js.Global().Get("__asyncProbe"); n > 0 && probe.Type() == js.TypeFunction {
			probe.Invoke(n)
		}
	})
	return h.Div(
		h.ID("app"),
		h.ErrorBoundary(func(err error, _ func()) h.Node {
			return h.P(h.ID("caught"), h.T(err.Error()))
		}, panicky),
		h.Button(h.ID("inc"), h.Click(func() {
			n := count.Peek() + 1
			devtools.Break("fixture.inc", devtools.Int("count", n))
			devtools.Probe("fixture.probe", devtools.Int("count", n))
			count.Set(n)
		}), h.T("increment")),
		h.Span(h.ID("count"), h.Text(func(t *rx.Track) string { return strconv.Itoa(count.Get(t)) })),
		h.Span(h.ID("status"), h.Text(func(t *rx.Track) string { return status.Get(t) })),
		h.Ul(h.For(items, func(rowCtx context.Context, item rx.Read[row], _ rx.Read[int]) h.Node {
			rx.DevName(rowCtx, "CartRow")
			return h.Li(h.Attr("data-row", "cart"), h.Text(func(t *rx.Track) string { return item.Get(t).Label }))
		})),
		h.If(rx.Const(true), hostile),
	)
}

func panicInEffect() { panic("fixture effect panic") }

// panicky has an effect that panics when its button is clicked. Its error boundary
// must show the panic and leave the rest of the page working.
func panicky(ctx context.Context) h.Node {
	boom := rx.New(false)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		if boom.Get(t) {
			panicInEffect()
		}
	})
	return h.Button(h.ID("boom"), h.Click(func() { boom.Set(true) }), h.T("panic in an effect"))
}

// hostile is a child component whose name is markup. The panel must show it as text.
// h.If gives it its own owner, so the name does not rename the root.
func hostile(ctx context.Context) h.Node {
	rx.DevName(ctx, `<img src=x onerror="window.__pwned=1">Hostile`)
	return h.P(h.ID("hostile"), h.T("component named with markup"))
}
