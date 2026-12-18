//go:build !js || !wasm

package h_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleDiv() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Div(
		h.ID("greeting"),
		h.H1(h.T("Hello, GoWebFrameWerks")),
		h.P(h.T("Typed HTML builders.")),
	)

	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div id="greeting"><h1>Hello, GoWebFrameWerks</h1><p>Typed HTML builders.</p></div>
}

func ExampleFor() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	items := rx.NewKeyedList([]string{"alpha", "beta"}, func(s string) string { return s })
	node := h.Ul(
		h.For(items, func(_ context.Context, item rx.Read[string], idx rx.Read[int]) h.Node {
			return h.Li(
				h.BindInt(idx.Get),
				h.T(": "),
				h.BindText(item.Get),
			)
		}),
	)

	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <ul><!--$0--><!--$0:K:alpha--><li><!--$0:K:alpha.0-->0<!--/0:K:alpha.0-->: <!--$0:K:alpha.1-->alpha<!--/0:K:alpha.1--></li><!--/0:K--><!--$0:K:beta--><li><!--$0:K:beta.0-->1<!--/0:K:beta.0-->: <!--$0:K:beta.1-->beta<!--/0:K:beta.1--></li><!--/0:K--><!--/0--></ul>
}

func ExampleIf() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	loggedIn := rx.New(true)
	node := h.Div(
		h.If(loggedIn.Get, func(_ context.Context) h.Node {
			return h.Span(h.T("Welcome back"))
		}),
	)

	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><span>Welcome back</span><!--/0--></div>
}

func ExampleGroup() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	badge := h.Group(
		h.ID("badge"),
		h.Attr("data-tone", "info"),
		h.Strong(h.T("v1.1")),
	)
	node := h.Div(badge, h.Span(h.T("Ready")))

	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div id="badge" data-tone="info"><strong>v1.1</strong><span>Ready</span></div>
}
