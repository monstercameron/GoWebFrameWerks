//go:build !js || !wasm

package h_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func ExampleT() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.P(h.T("Hello <world> & friends"))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <p>Hello &lt;world&gt; &amp; friends</p>
}

func ExampleClick() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	clicks := 0
	btn := h.Button(
		h.Click(func() { clicks++ }),
		h.T("Save"),
	)
	html := app.RenderNodeSSR(ctx, btn, nil, nil, nil)
	fmt.Println(strings.Contains(html, "<button"), strings.Contains(html, ">Save</button>"))
	// Output:
	// true true
}

func ExampleSubmit() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	form := h.Form(
		h.Submit(func() {}),
		h.Input(h.Attr("name", "email")),
		h.Button(h.T("Join")),
	)
	html := app.RenderNodeSSR(ctx, form, nil, nil, nil)
	fmt.Println(strings.Contains(html, "<form"), strings.Contains(html, `name="email"`))
	// Output:
	// true true
}

func ExampleOn() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	btn := h.Button(
		h.On("click", func(e h.Event) {
			e.StopPropagation()
		}, h.Stop()),
		h.T("Action"),
	)
	html := app.RenderNodeSSR(ctx, btn, nil, nil, nil)
	fmt.Println(strings.Contains(html, "data-fw="), strings.Contains(html, ">Action</button>"))
	// Output:
	// true true
}

func ExampleBindText() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	msg := rx.New("Ready")
	node := h.Span(h.BindText(msg.Get))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <span><!--$0-->Ready<!--/0--></span>
}

func ExampleTextOf() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	title := rx.New("Dashboard")
	node := h.H1(h.TextOf(title))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <h1><!--$0-->Dashboard<!--/0--></h1>
}

func ExampleTextMap() {
	type user struct{ Name string }

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	u := rx.New(user{Name: "Ada"})
	node := h.Span(h.TextMap(u, func(v user) string { return v.Name }))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <span><!--$0-->Ada<!--/0--></span>
}

func ExampleBindValue() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	name := rx.New("Ada")
	node := h.Input(h.Attr("type", "text"), h.BindValue(name))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <input type="text" value="Ada" data-fw="0">
}

func ExampleBindChecked() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	enabled := rx.New(true)
	node := h.Input(h.Attr("type", "checkbox"), h.BindChecked(enabled))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <input type="checkbox" checked data-fw="0">
}

func ExampleIfElse() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	signedIn := rx.New(false)
	node := h.Div(
		h.IfElse(
			signedIn.Get,
			func(context.Context) h.Node { return h.Span(h.T("Dashboard")) },
			func(context.Context) h.Node { return h.Span(h.T("Sign in")) },
		),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><span>Sign in</span><!--/0--></div>
}

func ExampleShow() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	open := rx.New(true)
	node := h.Div(
		h.Show(open.Get, func(context.Context) h.Node {
			return h.P(h.T("Visible"))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><p>Visible</p><!--/0--></div>
}

func ExampleUnless() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	hasItems := rx.New(false)
	node := h.Div(
		h.Unless(hasItems.Get, func(context.Context) h.Node {
			return h.P(h.T("Empty"))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><p>Empty</p><!--/0--></div>
}

func ExampleSwitch() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	status := rx.New("loading")
	node := h.Div(
		h.Switch(
			status.Get,
			h.Case("loading", func(context.Context) h.Node { return h.Span(h.T("Loading...")) }),
			h.CaseAny([]string{"ready", "cached"}, func(context.Context) h.Node { return h.Span(h.T("Ready")) }),
			h.Default[string](func(context.Context) h.Node { return h.Span(h.T("Unknown")) }),
		),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><span>Loading...</span><!--/0--></div>
}

func ExampleForEach() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tags := rx.NewKeyedList([]string{"go", "wasm"}, func(s string) string { return s })
	node := h.Ul(
		h.ForEach(tags, func(_ context.Context, item rx.Read[string]) h.Node {
			return h.Li(h.TextOf(item))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <ul><!--$0--><!--$0:K:go--><li><!--$0:K:go.0-->go<!--/0:K:go.0--></li><!--/0:K--><!--$0:K:wasm--><li><!--$0:K:wasm.0-->wasm<!--/0:K:wasm.0--></li><!--/0:K--><!--/0--></ul>
}

func ExampleEach() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	items := rx.NewEqual([]string{"x", "y"}, func(a, b []string) bool { return false })
	node := h.Ul(
		h.Each(items.Get, func(_ context.Context, s string) h.Node {
			return h.Li(h.T(s))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <ul><!--$0--><!--$0:K:1%3A0--><li>x</li><!--/0:K--><!--$0:K:1%3A1--><li>y</li><!--/0:K--><!--/0--></ul>
}

func ExampleMaybe() {
	type user struct{ Name string }

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	current := rx.New[*user](&user{Name: "Grace"})
	node := h.Div(
		h.Maybe(current.Get, func(_ context.Context, u rx.Read[user]) h.Node {
			return h.Span(h.TextMap(u, func(v user) string { return v.Name }))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><span><!--$0.0-->Grace<!--/0.0--></span><!--/0--></div>
}

func ExampleKey() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	id := rx.New(7)
	node := h.Div(
		h.Key(id.Get, func(_ context.Context, k int) h.Node {
			return h.Span(h.Int(k))
		}),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><!--$0.0--><!--$0.0:K:0--><span>7</span><!--/0.0:K--><!--/0.0--><!--/0--></div>
}

func ExampleLoading() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	pending := rx.New(true)
	node := h.Div(
		h.Loading(
			pending.Get,
			h.Span(h.T("Skeleton")),
			func(context.Context) h.Node { return h.Span(h.T("Content")) },
		),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><!--$0--><span>Skeleton</span><!--/0--></div>
}

func ExampleErrorBoundary() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.ErrorBoundary(
		func(err error, _ func()) h.Node {
			return h.P(h.T("error: " + err.Error()))
		},
		func(context.Context) h.Node {
			return h.P(h.T("Healthy"))
		},
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <!--$eb:0--><p>Healthy</p><!--/$eb:0-->
}

func ExampleStatic() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	footer := h.Static(h.Footer(h.T("Copyright")))
	fmt.Println(app.RenderNodeSSR(ctx, footer, nil, nil, nil))
	// Output:
	// <footer data-fw-static="1">Copyright</footer>
}

func ExampleRawHTML() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	safe := sanitize.HTML(`<p onclick="evil()">Trusted <b>markup</b></p>`, sanitize.DefaultPolicy())
	node := h.Div(h.RawHTML(safe))
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><p>Trusted <b>markup</b></p></div>
}

func ExampleImage() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Image("/assets/hero.jpg", "Hero banner", h.ImageSize(1200, 630), h.ImagePriority())
	html := app.RenderNodeSSR(ctx, node, nil, nil, nil)
	fmt.Println(strings.Contains(html, `src="/assets/hero.jpg"`))
	fmt.Println(strings.Contains(html, `alt="Hero banner"`))
	fmt.Println(strings.Contains(html, `width="1200"`), strings.Contains(html, `height="630"`))
	// Output:
	// true
	// true
	// true true
}

func ExampleDefineFont() {
	font := h.DefineFont(
		"Inter",
		"/fonts/inter.woff2",
		h.FontWeight("400 700"),
		h.FontDisplay("swap"),
		h.FontFallback("system-ui", "sans-serif"),
	)
	fmt.Println(font.Stack())
	fmt.Println(strings.Contains(font.CSSRule(), "@font-face"))
	// Output:
	// 'Inter', system-ui, sans-serif
	// true
}

func ExampleFragment() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Div(
		h.Fragment(
			h.Span(h.T("A")),
			h.Span(h.T("B")),
		),
	)
	fmt.Println(app.RenderNodeSSR(ctx, node, nil, nil, nil))
	// Output:
	// <div><span>A</span><span>B</span></div>
}

func ExampleHref() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	bad := h.A(h.Href("javascript:alert(1)"), h.T("Blocked"))
	good := h.A(h.Href("/docs"), h.Aria("label", "Documentation"), h.T("Docs"))
	fmt.Println(app.RenderNodeSSR(ctx, bad, nil, nil, nil))
	fmt.Println(app.RenderNodeSSR(ctx, good, nil, nil, nil))
	// Output:
	// <a href="about:blank">Blocked</a>
	// <a href="/docs" aria-label="Documentation">Docs</a>
}

func ExampleKeyString() {
	fmt.Println(h.KeyString("alpha"))
	fmt.Println(h.KeyString(42))
	fmt.Println(h.KeyString(true))
	// Output:
	// alpha
	// 42
	// true
}
