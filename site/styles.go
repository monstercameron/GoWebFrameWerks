package main

import (
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
)

// Design system: "Calibration bench".
//
// The site is drawn like a metrology instrument: cool enamel dial, gauge-steel
// rules, graphite engraving, heat-blued steel for the secondary hand and links,
// and a single signal-red needle. Light is the day dial; dark is the night dial
// with lume-white engraving. Every token is a CSS custom property, so the whole
// page re-themes by flipping one data-theme attribute.

// Semantic token references. tokCyan is the graphite ink of primary controls
// and tokCyanHi the blued steel of live values.
const (
	tokBg           = "var(--fw-bg)"
	tokSurface      = "var(--fw-surface)"
	tokSurfaceAlt   = "var(--fw-surface-alt)"
	tokSurfaceElev  = "var(--fw-surface-elev)"
	tokBorder       = "var(--fw-border)"
	tokBorderStrong = "var(--fw-border-strong)"
	tokFg           = "var(--fw-fg)"
	tokFgSoft       = "var(--fw-fg-soft)"
	tokMuted        = "var(--fw-muted)"
	tokCyan         = "var(--fw-cyan)"
	tokCyanHi       = "var(--fw-cyan-hi)"
	tokCyanInk      = "var(--fw-cyan-ink)"
	tokCobalt       = "var(--fw-cobalt)"
	tokEmerald      = "var(--fw-emerald)"
	tokEmeraldHi    = "var(--fw-emerald-hi)"
	tokAmber        = "var(--fw-amber)"
	tokAmberHi      = "var(--fw-amber-hi)"
	tokRose         = "var(--fw-rose)"
	tokRoseHi       = "var(--fw-rose-hi)"
	tokShadowHero   = "var(--fw-shadow-float)"
	tokAccentTint   = "var(--fw-accent-tint)"
	tokEmeraldTint  = "var(--fw-emerald-tint)"
	tokAmberTint    = "var(--fw-amber-tint)"
	tokRoseTint     = "var(--fw-rose-tint)"
	tokSubtleHover  = "var(--fw-subtle-hover)"
	tokRed          = "var(--fw-red)"
	tokBlue         = "var(--fw-blue)"
)

// Token table: name, day-dial value, night-dial value.
const themeTokens = `--fw-bg|#E8ECEA|#1F2427
--fw-surface|#F2F4F3|#262C30
--fw-surface-alt|#DDE2E0|#2C3337
--fw-surface-elev|#F7F8F7|#30383C
--fw-surface-hover|#D3DAD8|#384146
--fw-code-bg|#1D2327|#171B1E
--fw-code-fg|#DCE3DF|#DCE3DF
--fw-steel|#C2C9CB|#3A4347
--fw-border|#C2C9CB|#3A4347
--fw-border-strong|#5B666C|#8A979D
--fw-fg|#1D2327|#E2E7E1
--fw-fg-soft|#38434A|#C4CDC8
--fw-muted|#59656B|#98A5A9
--fw-cyan|#1D2327|#E2E7E1
--fw-cyan-hi|#2148A0|#8FA9F0
--fw-cyan-ink|#F2F4F3|#1F2427
--fw-blue|#2148A0|#8FA9F0
--fw-cobalt|#2148A0|#8FA9F0
--fw-red|#D2291C|#FF5B45
--fw-emerald|#2D7A4C|#6FBF8A
--fw-emerald-hi|#226239|#93D7AA
--fw-amber|#A86A12|#E0A84A
--fw-amber-hi|#84520B|#F0C27A
--fw-rose|#D2291C|#FF5B45
--fw-rose-hi|#A91F14|#FF8A78
--fw-accent-tint|rgba(33, 72, 160, 0.10)|rgba(143, 169, 240, 0.14)
--fw-emerald-tint|rgba(45, 122, 76, 0.12)|rgba(111, 191, 138, 0.14)
--fw-amber-tint|rgba(168, 106, 18, 0.13)|rgba(224, 168, 74, 0.14)
--fw-rose-tint|rgba(210, 41, 28, 0.10)|rgba(255, 91, 69, 0.14)
--fw-subtle-hover|rgba(29, 35, 39, 0.06)|rgba(226, 231, 225, 0.07)
--fw-shadow-float|0 24px 48px -20px rgba(20, 26, 30, 0.45), 0 2px 6px rgba(20, 26, 30, 0.12)|0 24px 48px -16px rgba(0, 0, 0, 0.6), 0 2px 6px rgba(0, 0, 0, 0.3)
--fw-dial-face|#F4F6F5|#252B2F`

// Theme-independent tokens: type stacks, spacing and the radius hierarchy.
const constTokens = `--fw-font-display|"Barlow Condensed", "Bahnschrift SemiCondensed", "Arial Narrow", sans-serif
--fw-font-body|"Barlow", "Bahnschrift", "Segoe UI", system-ui, sans-serif
--fw-font-code|"Cascadia Code", "JetBrains Mono", "SF Mono", ui-monospace, Consolas, monospace
--fw-space-xs|0.375rem
--fw-space-sm|0.625rem
--fw-space-md|1rem
--fw-space-lg|1.5rem
--fw-space-xl|clamp(2.5rem, 6vw, 5rem)
--fw-radius-sm|3px
--fw-radius-md|4px
--fw-radius-lg|4px`

// siteThemeGlobals registers the reset, the day-dial :root tokens, the
// night-dial [data-theme="dark"] overrides and the change-lamp keyframes.
func siteThemeGlobals() []css.GlobalRule {
	var day, night []css.VarDecl
	for _, line := range strings.Split(themeTokens+"\n"+constTokens, "\n") {
		f := strings.Split(line, "|")
		day = append(day, css.VarDecl{Name: f[0], Value: f[1]})
		if len(f) > 2 {
			night = append(night, css.VarDecl{Name: f[0], Value: f[2]})
		}
	}
	lamp := func(name string) css.GlobalRule {
		return css.Keyframes(name,
			css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Opacity(1), css.Transform("scale(1.4)")}},
			css.KeyframeStop{Offset: "100%", Rules: []css.Rule{css.Opacity(0.18), css.Transform("scale(1)")}},
		)
	}
	return []css.GlobalRule{
		css.Reset(css.BoxSizing("border-box")),
		css.RootVars(day...),
		css.Theme(`[data-theme="dark"]`, night...),
		// Two identical keyframes: alternating the name restarts the animation
		// on every change without remounting the element.
		lamp("fw-lamp-a"),
		lamp("fw-lamp-b"),
	}
}

// decl compiles a compact declaration list ("prop: value; prop: value") into
// typed css rules. Every declaration still passes css.RawDecl's validation,
// so the output is the same layered, content-hashed, Strict-CSP class as a
// hand-written css.Style call, at a fraction of the WebAssembly code size.
func decl(decls string) []css.Rule {
	parts := strings.Split(decls, ";")
	out := make([]css.Rule, 0, len(parts))
	for _, d := range parts {
		if i := strings.IndexByte(d, ':'); i > 0 {
			if p, v := strings.TrimSpace(d[:i]), strings.TrimSpace(d[i+1:]); p != "" && v != "" {
				out = append(out, css.RawDecl(p, v))
			}
		}
	}
	return out
}

// sx builds a style sheet from a declaration list plus optional typed rules
// (variants such as css.Hover, css.Media, css.AttrSel or other sheets).
//
// Other sheets passed in extra act as the base: they are applied first, so the
// declaration list can override them.
func sx(decls string, extra ...css.Rule) css.Sheet {
	rules := make([]css.Rule, 0, len(extra)+8)
	var variants []css.Rule
	for _, r := range extra {
		if base, ok := r.(css.Sheet); ok {
			rules = append(rules, base)
		} else {
			variants = append(variants, r)
		}
	}
	rules = append(rules, decl(decls)...)
	return css.Style(append(rules, variants...)...)
}

func hover(d string) css.Rule            { return css.Hover(decl(d)...) }
func narrow(d string) css.Rule           { return css.Media("(max-width: 900px)", decl(d)...) }
func attr(sel string, d string) css.Rule { return css.AttrSel(sel, decl(d)...) }

// Motion presets. Every transition answers a user action; the site has exactly
// one unprompted motion (the hero needle sweep on load).
var (
	siteBannerTrans = anim.Slide(anim.SlideDown, anim.WithDistance(6), anim.WithDuration(180*time.Millisecond))
	sitePillTrans   = anim.Scale(anim.WithDuration(160 * time.Millisecond))
	siteDrawerTrans = anim.Slide(anim.SlideLeft, anim.WithDistance(28), anim.WithDuration(220*time.Millisecond))
	siteFadeTrans   = anim.Fade(anim.WithDuration(160 * time.Millisecond))
	siteFlipOpts    = anim.FLIPOpts{Duration: 240 * time.Millisecond, Easing: "cubic-bezier(0.2, 0, 0, 1)", PopLayout: true}
)

// focusRing is the one keyboard focus treatment: a blued-steel ring offset
// from the control so it reads on any fill. Written with the typed API.
var focusRing = css.FocusVisible(css.Outline("2px solid var(--fw-blue)"), css.RawDecl("outline-offset", "2px"))

var (
	tNum  = sx("font-family: var(--fw-font-display); font-variant-numeric: tabular-nums; letter-spacing: 0.01em")
	tCode = sx("font-family: var(--fw-font-code); font-size: 0.8125rem")

	shellWrapStyle = sx("min-height: 100vh; background: var(--fw-bg); color: var(--fw-fg); font-family: var(--fw-font-body); line-height: 1.55; display: flex; flex-direction: column; transition: background-color 240ms ease, color 240ms ease")
	pageColumn     = sx("width: 100%; max-width: 1280px; margin-inline: auto; padding-inline: clamp(1rem, 4vw, 2.5rem)")
	navLinksStyle  = sx("display: flex; align-items: center; gap: 0.25rem; margin-inline-start: auto", narrow("order: 3; width: 100%; margin-inline: 0; gap: 0; overflow-x: auto; padding: 3px 3px 0.5rem"))
	themeSlotStyle = sx("margin-inline-start: 0.5rem", narrow("margin-inline-start: auto"))
	navLinkStyle   = sx("padding: 0.4rem 0.7rem; color: var(--fw-fg-soft); text-decoration: none; font-size: 0.9375rem; font-weight: 500; border-radius: 3px; white-space: nowrap",
		css.Media("(max-width: 520px)", decl("flex: 1 0 auto; padding-inline: 0.3rem; text-align: center; font-size: 0.875rem")...),
		hover("color: var(--fw-fg); background: var(--fw-subtle-hover)"),
		attr(`[aria-current="page"]`, "color: var(--fw-fg); box-shadow: inset 0 -2px 0 var(--fw-red)"), focusRing)
	iconBtnStyle = sx("display: inline-flex; align-items: center; gap: 0.45rem; height: 34px; padding-inline: 0.7rem; background: transparent; color: var(--fw-fg-soft); border: 1px solid var(--fw-border); border-radius: 3px; font-size: 0.875rem; font-weight: 500; cursor: pointer",
		hover("border-color: var(--fw-border-strong); color: var(--fw-fg)"), focusRing)

	// Spec-sheet section: margin column for the title, body column for content.
	specSectionStyle = css.Style(
		css.DisplayGrid(),
		css.GridColsTracks(css.MinMax(css.PxTrack(0), css.Fr(3)), css.MinMax(css.PxTrack(0), css.Fr(9))),
		sx("gap: 1rem clamp(1.5rem, 4vw, 3rem); padding-top: 1.25rem; border-top: 1px solid var(--fw-fg)"),
		css.Media("(max-width: 900px)", css.GridCols(1)),
	)
	specTitleStyle = sx("margin: 0; font-family: var(--fw-font-display); font-weight: 600; font-size: 1.5rem; line-height: 1.1")
	specNoteStyle  = sx("margin: 0; padding-top: 0.5rem; font-size: 0.875rem; color: var(--fw-muted); max-width: 34ch")
	pageTitleStyle = sx("margin: 0; font-family: var(--fw-font-display); font-weight: 600; font-size: clamp(2.25rem, 5vw, 3.5rem); line-height: 1.02; letter-spacing: -0.01em; max-width: 22ch; text-wrap: balance")
	leadStyle      = sx("margin: 0; font-size: 1.125rem; line-height: 1.55; color: var(--fw-fg-soft); max-width: 62ch; text-wrap: pretty")
	proseStyle     = sx("margin: 0; font-size: 0.9375rem; color: var(--fw-fg-soft); max-width: 64ch")
	mutedStyle     = sx("margin: 0; font-size: 0.875rem; color: var(--fw-muted)")
	softStyle      = sx("font-size: 0.875rem; color: var(--fw-fg-soft)")
	textLinkStyle  = sx("color: var(--fw-fg); text-decoration-line: underline; text-decoration-color: var(--fw-steel); text-underline-offset: 0.22em; text-decoration-thickness: 1px; border-radius: 2px",
		hover("color: var(--fw-blue); text-decoration-color: var(--fw-blue)"), focusRing)
	codeNameStyle = sx("font-family: var(--fw-font-code); font-size: 0.8125rem")

	// Plates: flat steel panels with a hairline edge and no shadow.
	surfacePanelStyle = sx("background: var(--fw-surface); border: 1px solid var(--fw-border); border-radius: 4px; padding: 1rem")

	// Shared spring meter: a gauge track with graduations every 10%.
	meterTrackStyle = sx("width: 100%; height: 10px; background-color: var(--fw-surface-alt); background-image: repeating-linear-gradient(90deg, transparent 0 calc(10% - 1px), var(--fw-steel) calc(10% - 1px) 10%); border: 1px solid var(--fw-border); border-radius: 1px; overflow: hidden")
	meterFillStyle  = sx("width: var(--meter, 0%); height: 100%; background: var(--fw-fg); box-shadow: inset -2px 0 0 var(--fw-red)")

	// Presence banners: a left index mark carries the status colour.
	bannerBase         = "padding: 0.6rem 0.8rem; background: var(--fw-surface); border: 1px solid var(--fw-border); border-radius: 3px; font-size: 0.875rem; color: var(--fw-fg); border-inline-start: 4px solid "
	bannerInfoStyle    = sx(bannerBase + "var(--fw-blue)")
	bannerEmeraldStyle = sx(bannerBase + "var(--fw-emerald)")
	bannerAmberStyle   = sx(bannerBase + "var(--fw-amber)")
	bannerRoseStyle    = sx(bannerBase + "var(--fw-red)")

	// Buttons: machined switches with a 3px chamfer. Primary is an inverted
	// graphite switch; red is never spent on a primary action.
	btnBase         = "display: inline-flex; align-items: center; justify-content: center; gap: 0.4rem; border-radius: 3px; font-family: var(--fw-font-body); font-weight: 500; line-height: 1.2; text-decoration: none; max-width: 100%; flex-shrink: 0; cursor: pointer; transition: background-color 120ms ease, border-color 120ms ease, color 120ms ease; "
	btnDisabled     = css.Disabled(css.Opacity(0.45), css.CursorNotAllowed())
	btnPrimaryStyle = sx(btnBase+"padding: 0.62rem 1.1rem; font-size: 0.9375rem; background: var(--fw-cyan); color: var(--fw-cyan-ink); border: 1px solid var(--fw-cyan)",
		hover("background: var(--fw-blue); border-color: var(--fw-blue)"), btnDisabled, focusRing)
	btnSecondaryStyle = sx(btnBase+"padding: 0.62rem 1.05rem; font-size: 0.9375rem; background: transparent; color: var(--fw-fg); border: 1px solid var(--fw-border-strong)",
		hover("background: var(--fw-subtle-hover); border-color: var(--fw-fg)"), btnDisabled, focusRing)
	btnSmallStyle = sx(btnBase+"padding: 0.38rem 0.65rem; font-size: 0.8125rem; background: var(--fw-surface-elev); color: var(--fw-fg); border: 1px solid var(--fw-border)",
		hover("border-color: var(--fw-border-strong); background: var(--fw-surface)"), btnDisabled, focusRing)
	// The main action in a toolbar of small buttons.
	btnPrimarySmallStyle = sx("background: var(--fw-cyan); color: var(--fw-cyan-ink); border-color: var(--fw-cyan)", btnSmallStyle,
		hover("background: var(--fw-blue); border-color: var(--fw-blue)"))
	// Removal stays quiet until you reach for it: lists repeat it on every row.
	btnDangerStyle = sx("color: var(--fw-fg-soft)", btnSmallStyle, hover("color: var(--fw-rose-hi); background: var(--fw-rose-tint); border-color: var(--fw-red)"))
	pressedStyle   = attr(`[aria-pressed="true"]`, "background: var(--fw-fg); color: var(--fw-bg); border-color: var(--fw-fg)")
	toggleBtnStyle = sx("", btnSmallStyle, pressedStyle)

	// Chips name code (package or API identifiers), so they use the code face.
	chipStyle         = sx("display: inline-flex; align-items: center; padding: 0.08rem 0.4rem; border-radius: 2px; font-family: var(--fw-font-code); font-size: 0.75rem; background: var(--fw-surface-alt); color: var(--fw-fg-soft); border: 1px solid var(--fw-border)")
	badgeBase         = "display: inline-flex; align-items: center; gap: 0.35rem; padding: 0.1rem 0.5rem; border-radius: 2px; font-family: var(--fw-font-display); font-variant-numeric: tabular-nums; font-size: 0.875rem; font-weight: 500; "
	badgeEmeraldStyle = sx(badgeBase + "background: var(--fw-emerald-tint); color: var(--fw-emerald-hi)")
	badgeAmberStyle   = sx(badgeBase + "background: var(--fw-amber-tint); color: var(--fw-amber-hi)")
	badgeRoseStyle    = sx(badgeBase + "background: var(--fw-rose-tint); color: var(--fw-rose-hi)")

	// Layout helpers shared with the demos.
	grid3Style      = css.Style(css.DisplayGrid(), css.GridColsTracks(css.RepeatAutoFit(css.PxTrack(220), css.Fr(1))), css.Gap(css.Var("--fw-space-md")))
	grid2Style      = sx("display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--fw-space-md)", css.Media("(max-width: 780px)", css.GridCols(1)))
	colStackStyle   = sx("display: flex; flex-direction: column; gap: var(--fw-space-md)")
	colTightStyle   = sx("display: flex; flex-direction: column; gap: var(--fw-space-xs)")
	rowWrapStyle    = sx("display: flex; flex-wrap: wrap; align-items: center; gap: var(--fw-space-sm)")
	rowBetweenStyle = sx("justify-content: space-between", rowWrapStyle)

	// Inputs: recessed steel wells.
	inputDarkStyle = sx("width: 100%; padding: 0.5rem 0.7rem; border-radius: 3px; background: var(--fw-surface-elev); color: var(--fw-fg); border: 1px solid var(--fw-border-strong); font-family: var(--fw-font-body); font-size: 0.9375rem; outline: none",
		css.Focus(decl("border-color: var(--fw-blue); box-shadow: 0 0 0 3px var(--fw-accent-tint)")...),
		attr(`[aria-invalid="true"]`, "border-color: var(--fw-red)"))

	// Inspection-report tables: ruled, no zebra, tabular figures.
	tableWrapStyle = sx("overflow-x: auto; border-top: 1px solid var(--fw-fg)")
	tableStyle     = sx("width: 100%; border-collapse: collapse; font-size: 0.875rem; font-variant-numeric: tabular-nums")
	thStyle        = sx("text-align: start; padding: 0.55rem 0.6rem; font-weight: 600; color: var(--fw-muted); font-size: 0.8125rem; border-bottom: 1px solid var(--fw-border-strong); white-space: nowrap")
	tdStyle        = sx("padding: 0.5rem 0.6rem; border-bottom: 1px solid var(--fw-border); vertical-align: top")
	stickyThStyle  = sx("position: sticky; top: 0; background: var(--fw-bg)", thStyle)

	// Stacked tables: on phones each row becomes a short record instead of a
	// clipped strip of columns.
	stackHead = css.Media("(max-width: 640px)", decl("display: none")...)
	stackRow  = css.Style(css.Media("(max-width: 640px)", decl("display: block; padding-block: 0.8rem; border-bottom: 1px solid var(--fw-border)")...))
	stackCell = css.Media("(max-width: 640px)", decl("display: block; padding: 0.1rem 0; border-bottom: none")...)
)
