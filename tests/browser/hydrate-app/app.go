// Package hydrateapp is the fixture for the hydration browser test
// (tests/browser/hydrate.test.mjs). A page holds one layout, filled with every
// pair of a block that comes before and a target block. The same page is served
// as server HTML, as a stream, and as an empty shell that the client mounts, so
// the test can compare a hydrated copy with a client-mounted one.
package hydrateapp

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// PortalID is the slot that portal blocks render into.
const PortalID = "portal-slot"

// state is the signals that one group of blocks reads.
type state struct {
	n    *rx.Signal[int]
	on   *rx.Signal[bool]
	text *rx.Signal[string]
	// none starts as the empty string, so its server slot has no text node.
	none *rx.Signal[string]
	rows *rx.KeyedList[string, string]
	gone *rx.KeyedList[string, string]
	bad  *rx.Signal[bool]
	res  *rx.Resource[string]
}

func newState(ctx context.Context, name string, delay time.Duration) *state {
	self := func(s string) string { return s }
	return &state{
		n:    rx.New(0),
		on:   rx.New(true),
		text: rx.New("t0"),
		none: rx.New(""),
		rows: rx.NewKeyedList([]string{"a", "b", "c"}, self),
		gone: rx.NewKeyedList(nil, self),
		bad:  rx.New(false),
		res: rx.NewResource(ctx, func(context.Context) (string, error) {
			if delay > 0 {
				time.Sleep(delay) // the shell of a stream goes out before this resolves
			}
			return "loaded", nil
		}, rx.WithKey[string]("res-"+name), rx.WithCodec[string](rpc.JSONCodec())),
	}
}

// steps are the updates that the test applies one at a time.
var steps = []func(*state){
	func(s *state) { s.n.Set(1) },
	func(s *state) { s.on.Set(false) },
	func(s *state) { s.text.Set(""); s.none.Set("filled") },
	func(s *state) { s.rows.Swap(0, 2) },
	func(s *state) { s.rows.InsertAt(1, "d"); s.gone.Append("x", "y") },
	func(s *state) { s.on.Set(true); s.n.Set(2) },
	func(s *state) { s.rows.RemoveKey("b"); s.gone.Swap(0, 1) },
	func(s *state) { s.res.Mutate("changed") },
	func(s *state) { s.rows.Clear(); s.bad.Set(true) },
	func(s *state) { s.rows.SetAll([]string{"e", "a"}); s.gone.Clear() },
	func(s *state) { s.text.Set("t1"); s.none.Set(""); s.n.Set(3) },
}

// block is one kind of node. Reactive blocks have no element of their own.
type block struct {
	name string
	node func(*state) h.Node
}

func bareRow(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
	return h.Text(item.Get)
}

var blocks = []block{
	{"none", func(*state) h.Node { return h.None() }},
	{"text", func(*state) h.Node { return h.T("static") }},
	{"elem", func(*state) h.Node { return h.P(h.T("static")) }},
	{"raw", func(*state) h.Node { return h.RawHTML(sanitize.TrustedHTML("raw <b>1</b><i>2</i>")) }},
	{"bind", func(s *state) h.Node { return h.Text(s.text.Get) }},
	{"bind-empty", func(s *state) h.Node { return h.Text(s.none.Get) }},
	{"int", func(s *state) h.Node { return h.TextInt(s.n.Get) }},
	{"key", func(s *state) h.Node {
		return h.Key(s.n.Get, func(_ context.Context, n int) h.Node { return h.P(h.T("k" + strconv.Itoa(n))) })
	}},
	{"key-text", func(s *state) h.Node {
		return h.Key(s.n.Get, func(_ context.Context, n int) h.Node { return h.T("k" + strconv.Itoa(n)) })
	}},
	{"key-frag", func(s *state) h.Node {
		return h.Key(s.n.Get, func(_ context.Context, n int) h.Node {
			return h.Fragment(h.T("k"), h.P(h.TextInt(s.n.Get)), h.T(strconv.Itoa(n)))
		})
	}},
	{"key-nested", func(s *state) h.Node {
		return h.Key(s.n.Get, func(context.Context, int) h.Node {
			return h.If(s.on.Get, func(context.Context) h.Node {
				return h.For(s.rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
					return h.Key(s.on.Get, func(context.Context, bool) h.Node { return h.Em(h.Text(item.Get)) })
				})
			})
		})
	}},
	{"if", func(s *state) h.Node {
		return h.If(s.on.Get, func(context.Context) h.Node { return h.P(h.T("on"), h.TextInt(s.n.Get)) })
	}},
	{"if-false", func(s *state) h.Node {
		return h.If(func(t *rx.Track) bool { return !s.on.Get(t) }, func(context.Context) h.Node { return h.P(h.T("off")) })
	}},
	{"if-text", func(s *state) h.Node {
		return h.If(s.on.Get, func(context.Context) h.Node { return h.T("on") })
	}},
	{"if-else", func(s *state) h.Node {
		return h.IfElse(s.on.Get,
			func(context.Context) h.Node { return h.Fragment(h.P(h.T("yes")), h.Text(s.text.Get)) },
			func(context.Context) h.Node { return h.Strong(h.T("no")) })
	}},
	{"switch", func(s *state) h.Node {
		return h.Switch(s.n.Get,
			h.Case(0, func(context.Context) h.Node { return h.P(h.T("zero")) }),
			h.Case(2, func(context.Context) h.Node { return h.T("two") }))
	}},
	{"for", func(s *state) h.Node {
		return h.For(s.rows, func(_ context.Context, item rx.Read[string], idx rx.Read[int]) h.Node {
			return h.P(h.TextInt(idx.Get), h.Strong(h.Text(item.Get)))
		})
	}},
	{"for-empty", func(s *state) h.Node {
		return h.For(s.gone, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.P(h.Text(item.Get))
		})
	}},
	{"for-text", func(s *state) h.Node { return h.For(s.rows, bareRow) }},
	{"for-frag", func(s *state) h.Node {
		return h.For(s.rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Fragment(
				h.If(s.on.Get, func(context.Context) h.Node { return h.Em(h.T("+")) }),
				h.Strong(h.Text(item.Get)))
		})
	}},
	{"suspense", func(s *state) h.Node {
		return h.Suspense(h.P(h.T("loading")), func(context.Context) h.Node {
			return h.Await(s.res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.P(h.Text(v.Get), h.TextInt(s.n.Get))
			})
		})
	}},
	{"suspense-ready", func(s *state) h.Node {
		return h.Suspense(h.P(h.T("loading")), func(context.Context) h.Node {
			return h.Key(s.n.Get, func(_ context.Context, n int) h.Node { return h.P(h.T(strconv.Itoa(n))) })
		})
	}},
	{"boundary", func(s *state) h.Node {
		return h.ErrorBoundary(
			func(error, func()) h.Node { return h.P(h.T("failed")) },
			func(context.Context) h.Node {
				return h.Fragment(
					h.If(s.on.Get, func(context.Context) h.Node { return h.P(h.T("ok")) }),
					h.If(s.bad.Get, func(context.Context) h.Node { panic(errors.New("boundary step")) }))
			})
	}},
	{"fragment", func(s *state) h.Node {
		return h.Fragment(
			h.T("f"),
			h.If(s.on.Get, func(context.Context) h.Node { return h.P(h.T("on")) }),
			h.Fragment(h.Key(s.n.Get, func(_ context.Context, n int) h.Node { return h.Strong(h.T(strconv.Itoa(n))) })),
			h.T("g"))
	}},
	{"portal", func(s *state) h.Node {
		return h.Portal("#"+PortalID, func(context.Context) h.Node { return h.P(h.T("p"), h.TextInt(s.n.Get)) })
	}},
	{"dynamic", func(s *state) h.Node {
		return h.P(h.BindAttr("title", s.text.Get),
			h.If(s.on.Get, func(context.Context) h.Node { return h.Em(h.T("in")) }))
	}},
}

// layout places a block before (b) and a target block (t). Each call of b or t
// builds a new node.
type layout struct {
	name string
	node func(s *state, b, t func() h.Node) h.Node
}

var layouts = []layout{
	{"static-wrapper", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(b(), h.Div(t())) }},
	{"siblings", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(b(), t()) }},
	{"wrapper-first", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(h.Div(t()), b(), h.Div(t())) }},
	{"element-between", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(b(), h.Hr(), h.Div(t()), h.Hr()) }},
	{"text-between", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(b(), h.T("x"), h.Div(t()), h.T("y"), t()) }},
	{"text-around", func(_ *state, b, t func() h.Node) h.Node { return h.Fragment(b(), h.Div(h.T("x"), t(), h.T("y"))) }},
	{"deep-wrapper", func(_ *state, b, t func() h.Node) h.Node {
		return h.Fragment(b(), h.Div(h.Span(h.T("x")), h.Div(t(), h.Span(h.T("y")))), t())
	}},
	{"wrapped-fragment", func(_ *state, b, t func() h.Node) h.Node {
		return h.Fragment(h.Fragment(b()), h.Fragment(h.Div(h.Fragment(b(), t()))))
	}},
	{"dynamic-wrapper", func(s *state, b, t func() h.Node) h.Node {
		return h.Fragment(b(), h.Div(h.BindAttr("title", s.text.Get), t()))
	}},
	{"in-if", func(s *state, b, t func() h.Node) h.Node {
		return h.Fragment(b(), h.If(s.on.Get, func(context.Context) h.Node { return h.Fragment(b(), h.Div(t())) }))
	}},
	{"in-key", func(s *state, b, t func() h.Node) h.Node {
		return h.Fragment(b(), h.Div(h.Key(s.n.Get, func(context.Context, int) h.Node { return h.Fragment(b(), h.Div(t()), t()) })))
	}},
	{"in-for", func(s *state, b, t func() h.Node) h.Node {
		return h.Fragment(b(), h.Div(h.For(s.rows, func(context.Context, rx.Read[string], rx.Read[int]) h.Node {
			return h.Fragment(b(), h.Div(t()))
		})))
	}},
	{"in-for-element", func(s *state, b, t func() h.Node) h.Node {
		return h.Div(h.For(s.rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Section(h.Text(item.Get), b(), h.Div(t()))
		}))
	}},
}

// NewApp returns the fixture app. onState receives a function that runs one
// update of the page: group "before" or "target", and the step number.
func NewApp(onState func(step func(group string, i int)), opts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/issue/{mode}/{before}", issuePage)
	mux.Handle("/all/{mode}/{layout}", func(ctx context.Context, rc *router.Context) h.Node {
		var delay time.Duration
		if rc.PeekPathValue("mode") == "stream" && onState == nil {
			delay = 50 * time.Millisecond
		}
		before, target := newState(ctx, "before", delay), newState(ctx, "target", delay)
		if onState != nil {
			onState(func(group string, i int) {
				if group == "before" {
					steps[i](before)
					return
				}
				steps[i](target)
			})
		}
		return page(rc.PeekPathValue("layout"), before, target)
	})
	return app.New(mux, append([]app.Option{app.WithPortalSlots(PortalID)}, opts...)...)
}

// StepCount is the number of updates of each group.
func StepCount() int { return len(steps) }

// LayoutNames lists the layouts, one page each.
func LayoutNames() []string {
	names := make([]string, len(layouts))
	for i, l := range layouts {
		names[i] = l.name
	}
	return names
}

func page(name string, before, target *state) h.Node {
	var items []h.Item
	for _, l := range layouts {
		if l.name != name {
			continue
		}
		for _, b := range blocks {
			for _, t := range blocks {
				items = append(items, h.Section(h.Data("data-case", b.name+"/"+t.name),
					l.node(target,
						func() h.Node { return b.node(before) },
						func() h.Node { return t.node(target) })))
			}
		}
	}
	return h.Main(items...)
}

// issuePage is the page of issue #223, with the block before the h.Div chosen
// by the path.
func issuePage(_ context.Context, rc *router.Context) h.Node {
	on := rx.New(false)
	first := func(context.Context) h.Node { return h.P(h.T("first")) }
	var before h.Node
	switch rc.PeekPathValue("before") {
	case "div":
		before = h.Div()
	case "key":
		before = h.Key(rx.New(0).Get, func(ctx context.Context, _ int) h.Node { return first(ctx) })
	case "if":
		before = h.If(rx.New(true).Get, first)
	case "wrapped":
		before = h.Div(h.Key(rx.New(0).Get, func(ctx context.Context, _ int) h.Node { return first(ctx) }), h.P(h.T("second")))
	}
	return h.Main(
		h.Button(h.OnClick(func(h.Event) { on.Set(true) }), h.T("draw")),
		before,
		h.Div(h.ID("keyed"), h.Key(on.Get, func(_ context.Context, v bool) h.Node {
			if v {
				return h.P(h.T("NEW"))
			}
			return h.P(h.T("old"))
		})),
	)
}
