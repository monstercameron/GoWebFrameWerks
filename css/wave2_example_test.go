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

func ExampleBindPercent() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	progress := rx.New(65.0)
	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Div(
		css.BindPercent("--progress", progress.Get),
		h.T("Progress bar"),
	), sink, nil, nil)

	fmt.Println(strings.Contains(html, "data-fw="))
	fmt.Println(strings.Contains(sink.Render(), "--progress:65%"))
	// Output:
	// true
	// true
}

func ExampleBindProp() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	accent := rx.New("#16a34a")
	sink := css.NewSink()
	html := app.RenderNodeSSR(ctx, h.Div(
		css.BindProp("--accent", accent.Get),
		h.T("Themed box"),
	), sink, nil, nil)

	fmt.Println(strings.Contains(html, "data-fw="))
	fmt.Println(strings.Contains(sink.Render(), "--accent:#16a34a"))
	// Output:
	// true
	// true
}

func ExampleEscapeCSS() {
	fmt.Println(css.EscapeCSS(`content:"</style><script>"`))
	// Output:
	// content:"<\/style><script>"
}

func ExampleValidateVarName() {
	fmt.Println(css.ValidateVarName("--brand-color"))
	fmt.Println(css.ValidateVarName("brand-color") != nil)
	// Output:
	// <nil>
	// true
}

func ExampleValidateCSSValue() {
	fmt.Println(css.ValidateCSSValue("16px"))
	fmt.Println(css.ValidateCSSValue("red; background:url(javascript:alert(1))") != nil)
	fmt.Println(css.ValidateCSSValue("</style>") != nil)
	// Output:
	// <nil>
	// true
	// true
}

func ExampleMergeSheets() {
	base := css.Style(css.Padding(css.Px(8)), css.Color("#111827"))
	override := css.Style(css.Color("#2563eb"))

	className, entries := css.MergeSheets(base, override)
	sink := css.NewSink()
	sink.AddEntries(entries)
	rendered := sink.Render()

	fmt.Println(strings.HasPrefix(className, "fw-"))
	fmt.Println(strings.Contains(rendered, "padding:8px"))
	fmt.Println(strings.Contains(rendered, "color:#2563eb"))
	// Output:
	// true
	// true
	// true
}

func ExampleNewTokens() {
	tokens := css.NewTokens("ui",
		css.VarDecl{Name: "fg", Value: "#111827"},
		css.VarDecl{Name: "bg", Value: "#ffffff"},
	)

	fg := tokens.Token("fg")
	fmt.Println(fg.Name(), fg.Ref())
	fmt.Println(fg.WithFallback("#000000").Ref())
	fmt.Println(len(tokens.Decls()))

	globalCSS := css.RenderGlobalCSS([]css.GlobalRule{
		tokens.Global(),
		tokens.Theme("data-theme", "dark", css.VarDecl{Name: "fg", Value: "#f9fafb"}),
	})
	fmt.Println(strings.Contains(globalCSS, "--ui-fg:#111827"))
	fmt.Println(strings.Contains(globalCSS, `[data-theme="dark"]`))
	// Output:
	// --ui-fg var(--ui-fg)
	// var(--ui-fg, #000000)
	// 2
	// true
	// true
}

func ExampleNewSink() {
	sink := css.NewSink(css.RootVars(css.VarDecl{Name: "--gap", Value: "12px"}))
	sheet := css.Style(css.Gap(css.Var("--gap")))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	_ = app.RenderNodeSSR(ctx, h.Div(sheet, h.T("Row")), sink, nil, nil)
	sink.AddVarRule("0", "--accent", "#2563eb")
	rendered := sink.Render()

	fmt.Println(len(sink.Hashes()) > 0)
	fmt.Println(strings.Contains(rendered, "--gap:12px"))
	fmt.Println(strings.Contains(rendered, `[data-fw="0"]{--accent:#2563eb}`))
	// Output:
	// true
	// true
	// true
}

func ExampleReset() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
	})

	fmt.Println(strings.Contains(out, "@layer fw-reset"))
	fmt.Println(strings.Contains(out, "box-sizing:border-box"))
	fmt.Println(strings.Contains(out, "[hidden]{display:none!important}"))
	// Output:
	// true
	// true
	// true
}

func ExampleTheme() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.Theme(`[data-theme="dark"]`, css.VarDecl{Name: "--surface", Value: "#0f172a"}),
	})

	fmt.Println(strings.Contains(out, "@layer fw-tokens"))
	fmt.Println(strings.Contains(out, `[data-theme="dark"]`))
	fmt.Println(strings.Contains(out, "--surface:#0f172a"))
	// Output:
	// true
	// true
	// true
}

func ExampleKeyframes() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.Keyframes("fade-in",
			css.KeyframeStop{Offset: "from", Rules: []css.Rule{css.Opacity(0)}},
			css.KeyframeStop{Offset: "to", Rules: []css.Rule{css.Opacity(1)}},
		),
	})

	fmt.Println(strings.Contains(out, "@keyframes fade-in"))
	fmt.Println(strings.Contains(out, "from{opacity:0}"))
	fmt.Println(strings.Contains(out, "to{opacity:1}"))
	// Output:
	// true
	// true
	// true
}

func ExampleFontFace() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.FontFace(css.FontFaceDef{
			Family:  "Inter",
			Src:     `url("/fonts/inter.woff2") format("woff2")`,
			Weight:  "400 700",
			Display: "swap",
		}),
	})

	fmt.Println(strings.Contains(out, "@font-face"))
	fmt.Println(strings.Contains(out, "font-family:Inter"))
	fmt.Println(strings.Contains(out, "font-display:swap"))
	// Output:
	// true
	// true
	// true
}

func ExampleImportLayered() {
	out := css.RenderGlobalCSS([]css.GlobalRule{
		css.ImportLayered("/styles/reset.css", css.LayerReset),
	})

	fmt.Println(strings.Contains(out, "@import"))
	fmt.Println(strings.Contains(out, "layer(fw-reset)"))
	// Output:
	// true
	// true
}

func ExampleGridColsTracks() {
	grid := css.Style(
		css.DisplayGrid(),
		css.GridColsTracks(
			css.PxTrack(240),
			css.RepeatAutoFill(css.MinMax(css.PxTrack(160), css.Fr(1)), css.Fr(1)),
		),
		css.Gap(css.Px(16)),
	)

	sink := css.NewSink()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	_ = app.RenderNodeSSR(ctx, h.Div(grid), sink, nil, nil)
	rendered := sink.Render()

	fmt.Println(strings.Contains(rendered, "display:grid"))
	fmt.Println(strings.Contains(rendered, "240px"))
	fmt.Println(strings.Contains(rendered, "repeat(auto-fill"))
	// Output:
	// true
	// true
	// true
}

func ExampleHover() {
	btn := css.Style(
		css.Bg("#2563eb"),
		css.Hover(css.Bg("#1d4ed8")),
		css.FocusVisible(css.Outline("2px solid #93c5fd")),
		css.Disabled(css.CursorNotAllowed()),
	)

	sink := css.NewSink()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	_ = app.RenderNodeSSR(ctx, h.Button(btn, h.T("Go")), sink, nil, nil)
	rendered := sink.Render()

	fmt.Println(strings.Contains(rendered, ":hover"))
	fmt.Println(strings.Contains(rendered, ":focus-visible"))
	fmt.Println(strings.Contains(rendered, "@layer fw-disabled"))
	// Output:
	// true
	// true
	// true
}

func ExampleLayer_String() {
	fmt.Println(css.LayerReset.String())
	fmt.Println(css.LayerTokens.String())
	fmt.Println(css.LayerBase.String())
	fmt.Println(css.LayerWhen.String())
	fmt.Println(css.LayerDisabled.String())
	// Output:
	// fw-reset
	// fw-tokens
	// fw-base
	// fw-when
	// fw-disabled
}

func ExampleUnsafeExternalClass() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	html := app.RenderNodeSSR(ctx, h.Div(css.UnsafeExternalClass("vendor-widget"), h.T("Embed")), nil, nil, nil)
	fmt.Println(html)
	// Output:
	// <div class="vendor-widget">Embed</div>
}
