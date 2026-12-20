package restaurant

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"

	"github.com/monstercameron/GoWebFrameWidgets/ds"
)

// Design system: "the pass".
//
// The look comes from a restaurant pass: brushed stainless surfaces, black
// ink, thermal ticket paper and one signal-teal accent used for focus, the
// active destination and live data. The widget library draws every control, so
// the palette, type and corners are one ds.Config; only what is particular to a
// restaurant (a table's status colours, the ticket paper) is the app's own.
// Light is the lit dining room, dark is the closed-kitchen night shift, and
// contrast is the library's own high-contrast mode.

// uiConfig tunes the widget library's tokens to the restaurant's palette. The
// library's contrast mode keeps its own colours, so it stays legible whatever
// is chosen here.
var uiConfig = ds.Config{
	Accent:  ds.Pair{Light: "#0A6B66", Dark: "#4FD6CB"},
	Signal:  ds.Pair{Light: "#B7231B", Dark: "#FF8277"},
	Corners: ds.CornersSoft,
	// A terminal is used with a finger across a counter: every control is at
	// least 44 px tall, whatever pointer the device reports.
	Density: ds.DensityTouch,
	Fonts: ds.Fonts{
		Display: `"Bahnschrift SemiCondensed", "Bahnschrift", "DIN Alternate", "Arial Narrow", "Segoe UI", system-ui, sans-serif`,
		Body:    `"Segoe UI Variable Text", "Segoe UI", system-ui, -apple-system, "Noto Sans Arabic", "Helvetica Neue", sans-serif`,
		Code:    `"Cascadia Mono", "SF Mono", ui-monospace, Consolas, monospace`,
	},
	Tokens: []ds.Token{
		{Name: "--fw-bg", Light: "#E7ECEF", Dark: "#0B0F13"},
		{Name: "--fw-surface", Light: "#FFFFFF", Dark: "#141A20"},
		{Name: "--fw-surface-elev", Light: "#FFFFFF", Dark: "#1A222A"},
		{Name: "--fw-surface-alt", Light: "#E1E7EB", Dark: "#232E37"},
		{Name: "--fw-surface-hover", Light: "#D3DAE0", Dark: "#2C3944"},
		{Name: "--fw-border", Light: "#C9D2D9", Dark: "#2A3641"},
		{Name: "--fw-border-strong", Light: "#7C8B97", Dark: "#62737F"},
		{Name: "--fw-fg", Light: "#10151A", Dark: "#EAF0F4"},
		{Name: "--fw-fg-soft", Light: "#38444F", Dark: "#BCC8D1"},
		{Name: "--fw-muted", Light: "#4F5C67", Dark: "#97A6B2"},
		{Name: "--fw-emerald", Light: "#1B703E", Dark: "#6BD59C"},
		{Name: "--fw-emerald-hi", Light: "#1B703E", Dark: "#6BD59C"},
		{Name: "--fw-emerald-tint", Light: "rgba(27,112,62,0.11)", Dark: "rgba(107,213,156,0.14)"},
		{Name: "--fw-amber", Light: "#8F5200", Dark: "#F6B955"},
		{Name: "--fw-amber-hi", Light: "#8F5200", Dark: "#F6B955"},
		{Name: "--fw-amber-tint", Light: "rgba(143,82,0,0.12)", Dark: "rgba(246,185,85,0.15)"},
		{Name: "--fw-rose", Light: "#B7231B", Dark: "#FF8277"},
		{Name: "--fw-rose-hi", Light: "#B7231B", Dark: "#FF8277"},
		{Name: "--fw-rose-tint", Light: "rgba(183,35,27,0.10)", Dark: "rgba(255,130,119,0.15)"},
		{Name: "--fw-red-ink", Light: "#FFFFFF", Dark: "#04211F"},
		{Name: "--fw-cyan-ink", Light: "#FFFFFF", Dark: "#04211F"},
		{Name: "--fw-shadow-float", Light: "0 12px 32px -12px rgba(16,21,26,0.35), 0 2px 6px rgba(16,21,26,0.12)", Dark: "0 16px 40px -12px rgba(0,0,0,0.7), 0 2px 6px rgba(0,0,0,0.4)"},
		{Name: "--fw-scrim", Light: "rgba(11,15,19,0.5)", Dark: "rgba(0,0,0,0.62)"},
	},
}

// domainTokens are the colours only this application has: a status colour for
// each table state, and the thermal ticket paper. They are name|light|dark|
// contrast. In contrast every status is a bright hue that reads on black, and
// the paper is white on black ink, so a ticket keeps its edge.
const domainTokens = `--surface-2|#F2F5F7|#1A222A|#0B0B0B
--st-free|#24693D|#72D39B|#4DFF9A
--st-reserved|#5645BA|#B0A5FF|#B8B0FF
--st-seated|#2158C2|#82ADFF|#8FB8FF
--st-ordering|#7539C0|#C9A0FF|#D4B0FF
--st-waiting|#8F5200|#F6B955|#FFD60A
--st-eating|#0A6A78|#62D5E6|#6BE6F5
--st-bill|#A91C65|#FF86C0|#FF8AC8
--st-paid|#3C5B4A|#A3CBB3|#B5E0C5
--st-cleaning|#566370|#A0ACB6|#D9D9D9
--paper|#FBFAF4|#F4F1E4|#FFFFFF
--paper-ink|#1D1A12|#1D1A12|#000000
--art-plate|#FFFFFF|#33414D|#000000
--art-rim|#CBD4DB|#52626F|#FFFFFF
--art-ink|#4A5661|#B4C1CC|#FFFFFF
--art-dark|#5A3B27|#8A5E42|#C98F63
--art-bg|#EEF2F5|#1E2831|#000000
--art-red|#D0513A|#F0765E|#FF8A75
--art-brown|#A06A45|#C98F63|#E3A778
--art-gold|#E0A93F|#F2C060|#FFD60A
--art-green|#4F9455|#77C27B|#6BFF9A
--art-cream|#F6E8C8|#EBDDB6|#FFF2C8
--art-pink|#EE8CA0|#FF9FB2|#FFA6C0
--art-plum|#7A3350|#B35C7E|#E58AB0
--art-ice|#CBE7F0|#6FB0C4|#BFE9FF
--art-orange|#EB8F34|#F4A04A|#FFB347`

// aliases name the library's tokens the way the screens' own sheets read them.
// A token that is only a name for a library token is declared once, on the
// root, and follows the colour mode through the library's own value.
const aliases = `--bg|var(--fw-bg)
--surface|var(--fw-surface)
--surface-3|var(--fw-surface-alt)
--line|var(--fw-border)
--line-strong|var(--fw-border-strong)
--ink|var(--fw-fg)
--ink-2|var(--fw-fg-soft)
--ink-3|var(--fw-muted)
--accent|var(--fw-blue)
--accent-ink|var(--fw-cyan-ink)
--accent-tint|var(--fw-accent-tint)
--danger|var(--fw-rose)
--danger-tint|var(--fw-rose-tint)
--ok|var(--fw-emerald)
--ok-tint|var(--fw-emerald-tint)
--warn|var(--fw-amber)
--warn-tint|var(--fw-amber-tint)
--shadow-1|var(--fw-shadow-sm)
--shadow-2|var(--fw-shadow-float)
--font-ui|var(--fw-font-body)
--font-display|var(--fw-font-display)
--font-mono|var(--fw-font-code)
--s1|4px
--s2|8px
--s3|12px
--s4|16px
--s5|24px
--s6|32px
--r1|var(--fw-radius-sm)
--r2|var(--fw-radius-md)
--r3|var(--fw-radius-lg)
--tap|var(--fw-touch-target)`

// themeGlobals registers the library's tokens tuned by uiConfig, the app's own
// colours for each mode, and the keyframes the screens use.
func themeGlobals() []css.GlobalRule {
	var root, light, dark, high []css.VarDecl
	for _, row := range splitRows(aliases) {
		root = append(root, css.VarDecl{Name: row[0], Value: row[1]})
	}
	for _, row := range splitRows(domainTokens) {
		light = append(light, css.VarDecl{Name: row[0], Value: row[1]})
		dark = append(dark, css.VarDecl{Name: row[0], Value: row[2]})
		high = append(high, css.VarDecl{Name: row[0], Value: row[3]})
	}
	stop := func(off string, r ...css.Rule) css.KeyframeStop { return css.KeyframeStop{Offset: off, Rules: r} }
	rules := uiConfig.Globals()
	// The page owns the whole viewport, so the browser margin on body goes.
	rules = append(rules, css.Reset(css.Margin(css.Zero)))
	return append(rules,
		css.RootVars(append(root, light...)...),
		css.Theme(`[data-theme="dark"]`, dark...),
		css.Theme(`[data-theme="contrast"]`, high...),
		css.Keyframes("rest-pulse-a", stop("0%", css.Opacity(1), css.Transform("scale(1.7)")), stop("100%", css.Opacity(0.25), css.Transform("scale(1)"))),
		css.Keyframes("rest-shimmer", stop("0%", shimmerFrom), stop("100%", shimmerTo)),
		css.Keyframes("rest-landed", stop("0%", css.Decls("box-shadow: 0 0 0 0 color-mix(in srgb, var(--ok) 70%, transparent)")), stop("100%", css.Decls("box-shadow: 0 0 0 18px color-mix(in srgb, var(--ok) 0%, transparent)"))),
		css.Keyframes("rest-appear", stop("0%", css.Opacity(0), css.Transform("translateY(6px) scale(0.98)")), stop("100%", css.Opacity(1), css.Transform("none"))),
		// Reduced motion: whatever the app or the library still moves by CSS finishes at once.
		css.GlobalMedia(css.LayerDisabled, reducedQuery, "*, *::before, *::after",
			css.Decls("animation-duration: 0.01ms !important; animation-iteration-count: 1 !important; transition-duration: 0.01ms !important; scroll-behavior: auto !important")))
}

// The shimmer keyframes move a gradient across a skeleton.
var (
	shimmerFrom = css.Decls("background-position: 100% 0")
	shimmerTo   = css.Decls("background-position: -100% 0")
)

// splitRows reads a name|value|... table, one row a line.
func splitRows(table string) [][]string {
	lines := strings.Split(table, "\n")
	rows := make([][]string, 0, len(lines))
	for _, line := range lines {
		rows = append(rows, strings.Split(line, "|"))
	}
	return rows
}
