package main

import "github.com/monstercameron/GoWebFrameWerks/css"

// motionGlobals are the site's keyframes and the interaction states of the
// widget library's markup, which the site cannot give a class of its own.
// Every moving rule sits inside prefers-reduced-motion: no-preference, so
// reduced motion gets no transition and no animation at all.
func motionGlobals() []css.GlobalRule {
	const ok = "(prefers-reduced-motion: no-preference)"
	hoverOK := css.MediaAnd(ok, "(hover: hover)")
	return []css.GlobalRule{
		css.Keyframes("fw-page-in",
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Opacity(0), css.RawDecl("transform", "translateY(10px)")}},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.Opacity(1), css.RawDecl("transform", "none")}}),

		// A reading that was just added flashes once; the row clears its marker
		// when h.OnAnimationEnd reports the animation is over.
		css.Keyframes("fw-flash",
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.RawDecl("background-color", "var(--fw-accent-tint)"), css.RawDecl("box-shadow", "inset 3px 0 0 var(--fw-blue)")}},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.RawDecl("background-color", "transparent"), css.RawDecl("box-shadow", "inset 0 0 0 transparent")}}),
		css.GlobalMedia(css.LayerBaseState, ok, "[data-fresh=true]", css.RawDecl("animation", "fw-flash 1100ms ease-out both")),

		// Section reveal: hidden only until the observer has seen the section.
		css.GlobalMedia(css.LayerBaseState, ok, "[data-reveal]",
			css.RawDecl("transition", "opacity 380ms cubic-bezier(0.2, 0, 0, 1), transform 380ms cubic-bezier(0.2, 0, 0, 1)")),
		css.GlobalMedia(css.LayerBaseState, ok, "[data-reveal]:not([data-seen])",
			css.Opacity(0), css.RawDecl("transform", "translateY(14px)")),

		// Press and hover feedback on buttons, the nav and the example cards.
		css.GlobalMedia(css.LayerBaseState, ok, "#app button, #app a[data-size], #app header nav a, #app a[data-numbered]",
			css.RawDecl("transition", "transform 140ms cubic-bezier(0.2, 0, 0, 1), background-color 120ms ease, border-color 120ms ease, color 120ms ease, box-shadow 160ms ease")),
		css.GlobalMedia(css.LayerBaseState, hoverOK, "#app header nav a:hover, #app button:not(:disabled):hover, #app a[data-size]:hover",
			css.RawDecl("transform", "translateY(-1px)")),
		css.GlobalMedia(css.LayerBaseState, hoverOK, "#app a[data-numbered]:hover",
			css.RawDecl("transform", "translateX(4px)")),
		css.GlobalMedia(css.LayerBaseState, ok, "#app button:not(:disabled):active, #app a[data-size]:active",
			css.RawDecl("transform", "translateY(1px) scale(0.98)")),
		css.GlobalMedia(css.LayerBaseState, ok, "#app header nav a:active", css.RawDecl("transform", "translateY(1px)")),

		// Crisp vector text on the dial and chart labels.
		css.Global(css.LayerBase, "svg text", css.RawDecl("text-rendering", "geometricPrecision")),
	}
}
