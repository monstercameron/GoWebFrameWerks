// Package ui is the fixture app of the agent bridge contract test: a counter, a
// bound input, a keyed list of components, an RPC, a panicking handler and a
// second route.
package ui

import (
	"context"
	"runtime"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"app/shared"
)

type item struct {
	ID    int
	Label string
}

// HomePage is the page the test drives.
func HomePage(ctx context.Context, _ *router.Context) h.Node {
	count := rx.New(0).DevKey("count")
	name := rx.New("").DevKey("name")
	greeting := rx.New("").DevKey("greeting")
	items := rx.NewKeyedList([]item{{1, "apple"}, {2, "pear"}, {3, "plum"}}, func(i item) int { return i.ID })
	banner := rx.New(false)

	return h.Main(
		h.If(banner.Get, func(context.Context) h.Node { return h.Div(h.ID("banner"), h.T("banner")) }),
		h.H1(h.T("Bridge fixture")),
		h.P(h.ID("count"), h.Text(func(t *rx.Track) string {
			return "Count: " + strconv.Itoa(count.Get(t))
		})),
		h.Button(h.ID("inc"), h.Type("button"), h.Click(func() {
			count.Update(func(v int) int { return v + 1 })
			n := count.Peek()
			println("counter clicked", n)
			devtools.Break("counter.inc", devtools.Int("count", n))
			devtools.Probe("counter.probe", devtools.Int("count", n), devtools.Str("password", "s3cr3t-probe-value"))
		}), h.T("Increment")),
		h.Label(h.HtmlFor("who"), h.T("Name")),
		h.Input(h.ID("who"), h.Type("text"), h.BindValue(name)),
		h.Button(h.ID("greet"), h.Type("button"), h.Click(func() {
			who := name.Peek()
			app.Go(ctx, func(ctx context.Context) {
				reply, err := shared.Hello.Call(ctx, shared.HelloRequest{Name: who})
				if err != nil {
					println("hello failed: " + err.Error())
					return
				}
				greeting.Set(reply.Message)
			})
		}), h.T("Greet")),
		h.P(h.ID("greeting"), h.Text(greeting.Get)),
		h.Ul(h.ID("items"), h.For(items, func(rowCtx context.Context, row rx.Read[item], _ rx.Read[int]) h.Node {
			rx.DevName(rowCtx, "ItemRow")
			return h.Li(h.Attr("class", "item"), h.Text(func(t *rx.Track) string { return row.Get(t).Label }))
		})),
		h.Button(h.ID("crash"), h.Type("button"), h.Click(func() {
			panic("fixture handler panic")
		}), h.T("Crash")),
		h.Button(h.ID("faults"), h.Type("button"), h.Click(raisePageFaults), h.T("Faults")),
		h.Button(h.ID("slow"), h.Type("button"), h.Click(func() {
			slowSink = burnCPU(400 * time.Millisecond)
		}), h.T("Slow")),
		h.Button(h.ID("shift"), h.Type("button"), h.Click(func() {
			// Content moves 700 ms after the click, outside the 500 ms window
			// in which a shift counts as caused by input.
			time.AfterFunc(700*time.Millisecond, func() {
				app.Go(ctx, func(context.Context) { banner.Set(true) })
			})
		}), h.T("Shift")),
		h.Button(h.ID("churn"), h.Type("button"), h.Click(func() {
			slowSink = churn()
		}), h.T("Churn")),
		h.Button(h.ID("nested"), h.Type("button"), h.Click(pickNested), h.T("Nested")),
		h.Button(h.ID("step"), h.Type("button"), h.Click(stepClick), h.T("Step")),
	)
}

// churn allocates and collects, so the Go collector runs during the recording.
//
//go:noinline
func churn() uint32 {
	var sum uint32
	for range 64 {
		buf := make([]byte, 1<<20)
		buf[len(buf)-1] = 1
		sum += uint32(buf[len(buf)-1])
	}
	runtime.GC()
	return sum
}

// slowSink keeps the compiler from dropping the work of burnCPU.
var slowSink uint32

// burnCPU is the deliberately slow function fw_cpu_profile and fw_trace must
// point at. The clock is read rarely, so the time is spent here.
//
//go:noinline
func burnCPU(d time.Duration) uint32 {
	sum := uint32(2166136261)
	for start := time.Now(); time.Since(start) < d; {
		for i := uint32(0); i < 1<<18; i++ {
			sum = (sum ^ i) * 16777619
		}
	}
	return sum
}

// AboutPage is the second route.
func AboutPage(_ context.Context, _ *router.Context) h.Node {
	// The test waits for this signal before it clicks Back.
	rx.New(true).DevKey("about.mounted")

	return h.Main(
		h.H1(h.T("About the fixture")),
		h.Button(h.ID("back"), h.Type("button"), h.Click(goBack), h.T("Back")),
	)
}

// NewApp builds the fixture application.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	mux.Handle("/about", AboutPage)
	mux.Handle("/input", InputPage)
	return app.New(mux, app.WithRPC(shared.Registry))
}
