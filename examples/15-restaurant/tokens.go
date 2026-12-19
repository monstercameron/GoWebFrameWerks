package restaurant

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

// Design system: "the pass".
//
// The look comes from a restaurant pass: brushed stainless surfaces, black
// ink, thermal ticket paper and one signal-teal accent used for focus, the
// active destination and live data. Every table status has its own hue, but
// colour is never the only carrier: each status also has an icon and a label.
// Light is the lit dining room, dark is the closed-kitchen night shift.

// themeTokens is name|light|dark. Dark falls back to light when omitted.
const themeTokens = `--bg|#E7ECEF|#0B0F13
--surface|#FFFFFF|#141A20
--surface-2|#F2F5F7|#1A222A
--surface-3|#E1E7EB|#232E37
--line|#C9D2D9|#2A3641
--line-strong|#7C8B97|#62737F
--ink|#10151A|#EAF0F4
--ink-2|#38444F|#BCC8D1
--ink-3|#4F5C67|#97A6B2
--accent|#0A6B66|#4FD6CB
--accent-ink|#FFFFFF|#04211F
--accent-tint|rgba(10,107,102,0.11)|rgba(79,214,203,0.15)
--danger|#B7231B|#FF8277
--danger-tint|rgba(183,35,27,0.10)|rgba(255,130,119,0.15)
--ok|#1B703E|#6BD59C
--ok-tint|rgba(27,112,62,0.11)|rgba(107,213,156,0.14)
--warn|#8F5200|#F6B955
--warn-tint|rgba(143,82,0,0.12)|rgba(246,185,85,0.15)
--st-free|#24693D|#72D39B
--st-reserved|#5645BA|#B0A5FF
--st-seated|#2158C2|#82ADFF
--st-ordering|#7539C0|#C9A0FF
--st-waiting|#8F5200|#F6B955
--st-eating|#0A6A78|#62D5E6
--st-bill|#A91C65|#FF86C0
--st-paid|#3C5B4A|#A3CBB3
--st-cleaning|#566370|#A0ACB6
--paper|#FBFAF4|#F4F1E4
--paper-ink|#1D1A12|#1D1A12
--shadow-1|0 1px 2px rgba(16,21,26,0.10), 0 1px 1px rgba(16,21,26,0.06)|0 1px 2px rgba(0,0,0,0.5)
--shadow-2|0 12px 32px -12px rgba(16,21,26,0.35), 0 2px 6px rgba(16,21,26,0.12)|0 16px 40px -12px rgba(0,0,0,0.7), 0 2px 6px rgba(0,0,0,0.4)
--scrim|rgba(11,15,19,0.5)|rgba(0,0,0,0.62)`

// constTokens are theme independent.
const constTokens = `--font-ui|"Segoe UI Variable Text", "Segoe UI", system-ui, -apple-system, "Noto Sans Arabic", "Helvetica Neue", sans-serif
--font-display|"Bahnschrift SemiCondensed", "Bahnschrift", "DIN Alternate", "Arial Narrow", "Segoe UI", system-ui, sans-serif
--font-mono|"Cascadia Mono", "SF Mono", ui-monospace, Consolas, monospace
--s1|4px
--s2|8px
--s3|12px
--s4|16px
--s5|24px
--s6|32px
--r1|6px
--r2|10px
--r3|16px
--tap|44px`

// themePair is one token with its two values.
type themePair struct{ name, light, dark string }

// parseTokens splits a token table.
func parseTokens(table string) []themePair {
	lines := strings.Split(table, "\n")
	out := make([]themePair, 0, len(lines))
	for _, line := range lines {
		f := strings.Split(line, "|")
		p := themePair{name: f[0], light: f[1], dark: f[1]}
		if len(f) > 2 {
			p.dark = f[2]
		}
		out = append(out, p)
	}
	return out
}

// themeGlobals registers the reset, the light tokens on :root, the dark
// overrides on [data-theme="dark"] and the keyframes used by the app.
func themeGlobals() []css.GlobalRule {
	var light, dark []css.VarDecl
	for _, p := range append(parseTokens(themeTokens), parseTokens(constTokens)...) {
		light = append(light, css.VarDecl{Name: p.name, Value: p.light})
		if p.dark != p.light {
			dark = append(dark, css.VarDecl{Name: p.name, Value: p.dark})
		}
	}
	stop := func(off string, r ...css.Rule) css.KeyframeStop { return css.KeyframeStop{Offset: off, Rules: r} }
	return []css.GlobalRule{
		css.Reset(css.BoxSizing("border-box"), css.Margin(css.Zero)),
		css.RootVars(light...),
		css.Theme(`[data-theme="dark"]`, dark...),
		css.Keyframes("rest-pulse-a", stop("0%", css.Opacity(1), css.Transform("scale(1.7)")), stop("100%", css.Opacity(0.25), css.Transform("scale(1)"))),
		css.Keyframes("rest-pulse-b", stop("0%", css.Opacity(1), css.Transform("scale(1.7)")), stop("100%", css.Opacity(0.25), css.Transform("scale(1)"))),
		css.Keyframes("rest-shimmer", stop("0%", css.RawDecl("background-position", "100% 0")), stop("100%", css.RawDecl("background-position", "-100% 0"))),
	}
}
