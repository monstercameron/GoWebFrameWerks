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
	"strings"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// pong is the reply of the fixture's RPC queries. The page answers /_fw/rpc/fixture.ping
// itself (PAGE_HTML in the e2e fixture server); fixture.slow never answers.
type pong struct {
	Pong string
}

var (
	pingQuery = rpc.Query[struct{}, pong](rpc.NewRegistry(), "fixture.ping")
	slowQuery = rpc.Query[struct{}, pong](rpc.NewRegistry(), "fixture.slow")
	ticks     = rpc.Stream[struct{}, pong](rpc.NewRegistry(), "fixture.ticks")
)

// probe calls the page's __asyncProbe, when the page defines it. It schedules a timer that
// throws, so the throw's async stack shows the task that called probe.
func probe(label string) {
	if p := js.Global().Get("__asyncProbe"); p.Type() == js.TypeFunction {
		p.Invoke(label)
	}
}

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
		if n := count.Get(t); n > 0 {
			probe(strconv.Itoa(n))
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
		// A debounced handler: its callback runs in a timer task, created by the click.
		h.Button(h.ID("debounce"), h.On("click", func(h.Event) { probe("debounce") }, h.Debounce(20*time.Millisecond)), h.T("debounced")),
		// An RPC whose completion runs after the fetch settles; the probe runs on that goroutine.
		h.Button(h.ID("rpc"), h.Click(func() {
			go func() {
				_, _ = pingQuery.Call(context.Background(), struct{}{})
				probe("rpc")
			}()
		}), h.T("rpc")),
		// An RPC that never settles. Its wait must not stop the page.
		h.Button(h.ID("rpc-slow"), h.Click(func() {
			go func() { _, _ = slowQuery.Call(context.Background(), struct{}{}) }()
		}), h.T("slow rpc")),
		// A subscription: its message callback runs after each read of the stream settles.
		h.Button(h.ID("rpc-stream"), h.Click(func() {
			ticks.Subscribe(context.Background(), struct{}{}, func(pong) { probe("stream") }, nil)
		}), h.T("rpc stream")),
		// An upload that reports progress, which uses XMLHttpRequest and not fetch.
		h.Button(h.ID("rpc-upload"), h.Click(func() {
			go func() {
				files := []rpc.MultipartFile{{Field: "f", Filename: "a.txt", Body: strings.NewReader("hello")}}
				_, _ = rpc.Upload[pong](context.Background(), "/upload", nil, files, func(_, _ int64) { probe("progress") })
				probe("uploaded")
			}()
		}), h.T("rpc upload")),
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
