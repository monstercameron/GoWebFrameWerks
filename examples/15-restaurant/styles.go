package restaurant

import (
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// decl compiles "prop: value; prop: value" into typed css rules. Every
// declaration still goes through css.RawDecl validation, so the output is the
// same layered, content-hashed, strict-CSP class as a hand-written css.Style.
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

// sx builds a sheet from a declaration list. Sheets passed in extra act as the
// base and are applied first; other rules (hover, media, ...) are variants.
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

func hover(d string) css.Rule  { return css.Hover(decl(d)...) }
func active(d string) css.Rule { return css.Active(decl(d)...) }
func phone(d string) css.Rule  { return css.Media("(max-width: 760px)", decl(d)...) }
func tablet(d string) css.Rule { return css.Media("(max-width: 900px)", decl(d)...) }
func wide(d string) css.Rule   { return css.Media("(min-width: 1500px)", decl(d)...) }
func reduced(d string) css.Rule {
	return css.Media("(prefers-reduced-motion: reduce)", decl(d)...)
}
func disabledRule(d string) css.Rule { return css.AttrSel("[disabled]", decl(d)...) }
func ariaPressed(d string) css.Rule  { return css.AttrSel(`[aria-pressed="true"]`, decl(d)...) }
func ariaCurrent(d string) css.Rule  { return css.AttrSel(`[aria-current="page"]`, decl(d)...) }
func ariaSelected(d string) css.Rule { return css.AttrSel(`[aria-selected="true"]`, decl(d)...) }
func ariaChecked(d string) css.Rule  { return css.AttrSel(`[aria-checked="true"]`, decl(d)...) }

// focusRing is the one visible focus indicator used by every control.
var focusRing = css.FocusVisible(decl("outline: 3px solid var(--accent); outline-offset: 2px")...)

// Primitives.
var (
	pageReset = sx("min-height: 100vh; background: var(--bg); color: var(--ink); font-family: var(--font-ui); font-size: 15px; line-height: 1.45; font-variant-numeric: tabular-nums; -webkit-font-smoothing: antialiased")

	btnBase = sx("text-decoration: none; white-space: nowrap; display: inline-flex; align-items: center; justify-content: center; gap: var(--s2); min-height: var(--tap); min-width: var(--tap); padding: 0 var(--s4); border-radius: var(--r2); border: 1px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; font-weight: 600; cursor: pointer; white-space: nowrap; transition: background 120ms, border-color 120ms, transform 80ms",
		hover("background: var(--surface-3)"), active("transform: translateY(1px)"), focusRing,
		disabledRule("opacity: 0.45; cursor: not-allowed; transform: none"))
	btnPrimary = sx("background: var(--accent); color: var(--accent-ink); border-color: var(--accent)", btnBase,
		hover("background: var(--accent); filter: brightness(1.08)"))
	btnDanger = sx("background: var(--danger-tint); color: var(--danger); border-color: var(--danger)", btnBase,
		hover("background: var(--danger-tint); filter: brightness(0.96)"))
	btnGhost = sx("background: transparent; border-color: transparent", btnBase,
		hover("background: var(--surface-3)"))
	btnSmall   = sx("min-height: 36px; padding: 0 var(--s3); font-size: 13px", btnBase)
	btnIcon    = sx("padding: 0; width: var(--tap)", btnBase)
	btnSegment = sx("border-radius: 0; border-width: 0; background: transparent; flex: 1", btnBase,
		ariaPressed("background: var(--ink); color: var(--surface)"), ariaSelected("background: var(--ink); color: var(--surface)"), ariaChecked("background: var(--ink); color: var(--surface)"))

	card = sx("background: var(--surface); border: 1px solid var(--line); border-radius: var(--r3); box-shadow: var(--shadow-1)")

	field = sx("display: flex; flex-direction: column; gap: var(--s1); font-size: 13px; font-weight: 600; color: var(--ink-2)")
	input = sx("min-height: var(--tap); padding: 0 var(--s3); border-radius: var(--r2); border: 1px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; font-weight: 500; width: 100%", focusRing,
		css.AttrSel(`[aria-invalid="true"]`, decl("border-color: var(--danger); background: var(--danger-tint)")...))
	fieldError = sx("color: var(--danger); font-size: 13px; font-weight: 600; min-height: 18px")

	chip = sx("display: inline-flex; align-items: center; gap: 6px; min-height: 26px; padding: 0 var(--s3); border-radius: 999px; background: var(--surface-3); color: var(--ink); font-size: 12.5px; font-weight: 600; white-space: nowrap")

	muted   = sx("color: var(--ink-3)")
	strong  = sx("font-weight: 700")
	display = sx("font-family: var(--font-display); letter-spacing: 0.01em")
	srOnly  = sx("position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0,0,0,0); white-space: nowrap; border: 0")
	rowFlex = sx("display: flex; align-items: center; gap: var(--s3)")
	colFlex = sx("display: flex; flex-direction: column; gap: var(--s3)")
	spacer  = sx("flex: 1")
	wrapRow = sx("display: flex; flex-wrap: wrap; align-items: center; gap: var(--s2)")
	mono    = sx("font-family: var(--font-mono); font-variant-numeric: tabular-nums")
	right   = sx("margin-inline-start: auto; text-align: end")
	hscroll = sx("overflow-x: auto; scrollbar-width: thin; scrollbar-color: var(--line-strong) transparent")
	// themedScroll is a thin scrollbar in the theme colours, and fades content
	// at an edge only while more of it is hidden past that edge.
	themedScroll = sx("overflow-y: auto; scrollbar-width: thin; scrollbar-color: var(--line-strong) transparent; overscroll-behavior: contain")
	scrollFade   = sx("background: linear-gradient(var(--fade-bg), var(--fade-bg)) center top / 100% 8px local no-repeat, linear-gradient(var(--fade-bg), var(--fade-bg)) center bottom / 100% 8px local no-repeat, linear-gradient(to bottom, var(--line-strong), transparent) center top / 100% 8px scroll no-repeat, linear-gradient(to top, var(--line-strong), transparent) center bottom / 100% 8px scroll no-repeat", themedScroll)
)

// Motion presets: every transition answers a user action.
var (
	fadeTrans   = anim.Fade(anim.WithDuration(160 * time.Millisecond))
	popTrans    = anim.Scale(anim.WithDuration(180 * time.Millisecond))
	drawerTrans = anim.Slide(anim.SlideLeft, anim.WithDistance(32), anim.WithDuration(220*time.Millisecond))
	toastTrans  = anim.Slide(anim.SlideUp, anim.WithDistance(12), anim.WithDuration(200*time.Millisecond))
	flipOpts    = anim.FLIPOpts{Duration: 260 * time.Millisecond, Easing: "cubic-bezier(0.2, 0, 0, 1)", PopLayout: true}
)

// Aliases keep signatures short.
type (
	cssSheet    = css.Sheet
	moneyAmount = money.Amount
)

// whenStatus applies the status colour variable that matches a table's
// current status. Each status has one precompiled sheet.
func whenStatus(status rx.Getter[pos.Status]) h.Item {
	items := make([]h.Item, 0, len(pos.Statuses))
	for _, s := range pos.Statuses {
		s := s
		items = append(items, css.When(func(t *rx.Track) bool { return status(t) == s }, statusSheets[s]))
	}
	return h.Group(items...)
}

// css1 applies sheet while when is true.
func css1(when rx.Getter[bool], sheet css.Sheet) h.Item { return css.When(when, sheet) }

// css1100 is a media rule for narrow desktops and large tablets.
func css1100(d string) css.Rule { return css.Media("(max-width: 1280px)", decl(d)...) }

// noPrint hides an element on paper, so printing a bill prints only the receipt.
var noPrint = css.Media("print", css.RawDecl("display", "none"))
