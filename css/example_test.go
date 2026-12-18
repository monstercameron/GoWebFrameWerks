//go:build !js || !wasm

package css_test

import (
	"context"
	"fmt"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleStyle() {
	card := css.Style(
		css.DisplayFlex(),
		css.Padding(css.Px(16)),
		css.Color("#111827"),
	)

	fmt.Println(strings.HasPrefix(card.ClassName(), "fw-"))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Div(card, h.T("Card")), sink, nil, nil)
	fmt.Println(strings.Contains(html, card.ClassName()))
	fmt.Println(strings.Contains(sink.Render(), "padding:16px"))
	// Output:
	// true
	// true
	// true
}

func ExampleWhen() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	active := rx.New(true)
	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Button(
		css.When(active.Get, css.Bg("#2563eb"), css.Color("#ffffff")),
		h.T("Save"),
	), sink, nil, nil)

	fmt.Println(strings.Contains(html, "class=\"fw-"))
	fmt.Println(strings.Contains(sink.Render(), "@layer fw-when"))
	// Output:
	// true
	// true
}

func ExampleBindPx() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	offset := rx.New(24.0)
	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Div(
		css.BindPx("--offset", offset.Get),
		h.T("Sliding panel"),
	), sink, nil, nil)

	fmt.Println(strings.Contains(html, "data-fw="))
	fmt.Println(strings.Contains(sink.Render(), "--offset:24px"))
	// Output:
	// true
	// true
}

func ExampleRootVars() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.RootVars(
			css.VarDecl{Name: "--accent", Value: "#2563eb"},
			css.VarDecl{Name: "--radius", Value: "8px"},
		),
	})

	fmt.Println(strings.Contains(out, "@layer fw-tokens"))
	fmt.Println(strings.Contains(out, "--accent:#2563eb"))
	fmt.Println(strings.Contains(out, "--radius:8px"))
	// Output:
	// true
	// true
	// true
}

func ExampleFontFamily() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	tokens := css.NewTokens("app", css.VarDecl{
		Name:  "font-sans",
		Value: `"Inter", system-ui, sans-serif`,
	})
	bodyStyle := css.Style(
		tokens.Token("font-sans").FontFamily(),
	)
	headingStyle := css.Style(
		css.FontFamily(`"JetBrains Mono", monospace`),
	)

	sink := css.NewSink()
	_ = app.RenderNodeSSR(ctx, h.Div(bodyStyle, h.H1(headingStyle, h.T("Docs"))), sink, nil, nil)
	rendered := sink.Render()

	fmt.Println(strings.Contains(rendered, "font-family:var(--app-font-sans)"))
	fmt.Println(strings.Contains(rendered, `font-family:"JetBrains Mono", monospace`))
	// Output:
	// true
	// true
}
