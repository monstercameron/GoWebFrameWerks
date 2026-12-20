package restaurant

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Breakpoints and attribute states the sheets below share.
const (
	phoneQuery         = "(max-width: 760px)"
	tabletQuery        = "(max-width: 900px)"
	narrowDesktopQuery = "(max-width: 1280px)"
	wideQuery          = "(min-width: 1500px)"
	reducedQuery       = "(prefers-reduced-motion: reduce)"

	selDisabled = "[disabled]"
	selPressed  = `[aria-pressed="true"]`
	selCurrent  = `[aria-current="page"]`
	selSelected = `[aria-selected="true"]`
	selChecked  = `[aria-checked="true"]`
)

// focusRing is the one visible focus indicator used by every control.
var focusRing = css.FocusVisible(css.Decls("outline: 3px solid var(--accent); outline-offset: 2px"))

// Primitives.
var (
	pageReset = css.Style(css.Decls("min-height: 100vh; background: var(--bg); color: var(--ink); font-family: var(--font-ui); font-size: 15px; line-height: 1.45; font-variant-numeric: tabular-nums; -webkit-font-smoothing: antialiased"))

	card = css.Style(css.Decls("background: var(--surface); border: 1px solid var(--line); border-radius: var(--r3); box-shadow: var(--shadow-1)"))

	field      = css.Style(css.Decls("display: flex; flex-direction: column; gap: var(--s1); font-size: 13px; font-weight: 600; color: var(--ink-2)"))
	input      = css.Style(css.Decls("min-height: var(--tap); padding: 0 var(--s3); border-radius: var(--r2); border: 1px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; font-weight: 500; width: 100%"), focusRing, css.AttrSel(`[aria-invalid="true"]`, css.Decls("border-color: var(--danger); background: var(--danger-tint)")))
	fieldError = css.Style(css.Decls("color: var(--danger); font-size: 13px; font-weight: 600; min-height: 18px"))

	muted   = css.Style(css.Decls("color: var(--ink-3)"))
	strong  = css.Style(css.Decls("font-weight: 700"))
	display = css.Style(css.Decls("font-family: var(--font-display); letter-spacing: 0.01em"))
	srOnly  = css.Style(css.Decls("position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0,0,0,0); white-space: nowrap; border: 0"))
	rowFlex = css.Style(css.Decls("display: flex; align-items: center; gap: var(--s3)"))
	colFlex = css.Style(css.Decls("display: flex; flex-direction: column; gap: var(--s3)"))
	spacer  = css.Style(css.Decls("flex: 1"))
	wrapRow = css.Style(css.Decls("display: flex; flex-wrap: wrap; align-items: center; gap: var(--s2)"))
	mono    = css.Style(css.Decls("font-family: var(--font-mono); font-variant-numeric: tabular-nums"))
	right   = css.Style(css.Decls("margin-inline-start: auto; text-align: end"))
	// themedScroll is a thin scrollbar in the theme colours, and fades content
	// at an edge only while more of it is hidden past that edge.
	themedScroll = css.Style(css.Decls("overflow-y: auto; scrollbar-width: thin; scrollbar-color: var(--line-strong) transparent; overscroll-behavior: contain"))
	scrollFade   = css.Style(themedScroll, css.Decls("background: linear-gradient(var(--fade-bg), var(--fade-bg)) center top / 100% 8px local no-repeat, linear-gradient(var(--fade-bg), var(--fade-bg)) center bottom / 100% 8px local no-repeat, linear-gradient(to bottom, var(--line-strong), transparent) center top / 100% 8px scroll no-repeat, linear-gradient(to top, var(--line-strong), transparent) center bottom / 100% 8px scroll no-repeat"))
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
		items = append(items, css.When(rx.Eq(status, s), statusSheets[s]))
	}
	return h.Group(items...)
}

// css1 applies sheet while when is true.
func css1(when rx.Getter[bool], sheet css.Sheet) h.Item { return css.When(when, sheet) }

// noPrint hides an element on paper, so printing a bill prints only the receipt.
var noPrint = css.Media("print", css.Decls("display: none"))
