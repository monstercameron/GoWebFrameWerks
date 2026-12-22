package app

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// WithBootIndicator shows a token-styled progress bar while the Wasm bundle
// downloads and starts. The loader drives it from data-fw-boot on <html>
// (loading, ready, error) and from the fw:boot-progress event, so the bar
// fills with real download progress when the server reports the decoded
// size (fw-wasm-size). It is hidden once the app reports fw:ready, and it
// appears only after 300ms of loading, so a cached load never flashes it.
// If boot fails it shows a short alert instead.
//
// Styling uses class selectors inside the fw-base cascade layer, so any
// unlayered app CSS overrides it. The custom properties --fw-boot-fill and
// --fw-boot-track set the colors, and --fw-accent is used for the fill when
// --fw-boot-fill is unset. Under prefers-reduced-motion the bar does not
// animate. Without JavaScript nothing is shown.
func WithBootIndicator() Option {
	return optionFunc(func(a *App) { a.bootIndicator = true })
}

// bootIndicatorNode returns the indicator markup, or an empty node when
// WithBootIndicator is not set, so default documents are unchanged.
func (a *App) bootIndicatorNode() h.Node {
	if a == nil || !a.bootIndicator {
		return h.None()
	}
	return h.Div(
		h.Attr("class", "fw-boot"),
		h.Data("fw-boot-indicator", ""),
		h.Div(
			h.Attr("class", "fw-boot-track"),
			h.Role("progressbar"),
			h.Aria("label", "Loading application"),
			h.Attr("aria-valuemin", "0"),
			h.Attr("aria-valuemax", "100"),
			h.Div(h.Attr("class", "fw-boot-bar")),
		),
		h.P(
			h.Attr("class", "fw-boot-error"),
			h.Role("alert"),
			h.T("The application failed. Reload the page to try again."),
		),
	)
}

// bootIndicatorRules returns the indicator's global CSS. It is appended to the
// app's global rules by New when WithBootIndicator is set.
func bootIndicatorRules() []css.GlobalRule {
	const fill = "var(--fw-boot-fill, var(--fw-accent, #2563eb))"
	const track = "var(--fw-boot-track, #d4d4d8)"
	return []css.GlobalRule{
		css.Keyframes("fw-boot-in", css.KeyframeStop{Offset: "to", Rules: []css.Rule{css.Opacity(1)}}),
		css.Keyframes("fw-boot-slide",
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Transform("translateX(-100%)")}},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.Transform("translateX(340%)")}},
		),
		css.Global(css.LayerBase, ".fw-boot",
			css.DisplayNone(),
			css.Position("fixed"),
			css.Top("0"),
			css.Left("0"),
			css.Right("0"),
			css.ZIndex(2147483000),
			css.Opacity(0),
		),
		css.Global(css.LayerBase, "html[data-fw-boot=loading] .fw-boot",
			css.DisplayBlock(),
			css.Animation("fw-boot-in 0.01s linear 0.3s forwards"),
		),
		css.Global(css.LayerBase, "html[data-fw-boot=ready] .fw-boot",
			css.DisplayNone(),
		),
		css.Global(css.LayerBase, "html[data-fw-boot=error] .fw-boot",
			css.DisplayBlock(),
			css.Opacity(1),
			css.Padding("0.75rem 1rem"),
			css.Background(track),
		),
		css.Global(css.LayerBase, ".fw-boot-track",
			css.Height("3px"),
			css.Background(track),
			css.Overflow("hidden"),
		),
		css.Global(css.LayerBase, "html[data-fw-boot=error] .fw-boot-track",
			css.DisplayNone(),
		),
		css.Global(css.LayerBase, ".fw-boot-bar",
			css.Height("100%"),
			css.Width("0"),
			css.Background(fill),
			css.Transition("width 0.2s ease-out"),
		),
		css.Global(css.LayerBase, ".fw-boot-track[data-fw-indeterminate] .fw-boot-bar",
			css.Width("30%"),
			css.Animation("fw-boot-slide 1.2s ease-in-out infinite"),
		),
		css.Global(css.LayerBase, ".fw-boot-error",
			css.DisplayNone(),
			css.Margin("0"),
			css.Color("var(--fw-boot-text, #18181b)"),
		),
		css.Global(css.LayerBase, "html[data-fw-boot=error] .fw-boot-error",
			css.DisplayBlock(),
		),
		css.GlobalMedia(css.LayerBase, "(prefers-reduced-motion: reduce)", ".fw-boot-bar",
			css.Transition("none"),
		),
		css.GlobalMedia(css.LayerBase, "(prefers-reduced-motion: reduce)", ".fw-boot-track[data-fw-indeterminate] .fw-boot-bar",
			css.Animation("none"),
		),
	}
}
