package main

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// -----------------------------------------------------------------------------
// Overview (#/): the dial indicator hero, measurements, the 1.3.0 parts list
// and the sheet index of examples.
// -----------------------------------------------------------------------------

// needleSpring is tuned like a damped instrument movement: a visible settle
// (about 6% overshoot) without ringing.
var needleSpring = anim.SpringConfig{Stiffness: 110, Damping: 14, Mass: 1, Precision: 0.01}

// Static dial drawing (viewBox 0 0 400 400). Tick rings are dashed circles:
// 100 minor, 20 mid and 10 major graduations, rotated so zero sits at twelve.
const dialFace = `circle cx=200 cy=200 r=194 fill=var(--fw-dial-face) stroke=var(--fw-fg) stroke-width=4
circle cx=200 cy=200 r=182 fill=none stroke=var(--fw-steel) stroke-width=1
circle cx=200 cy=200 r=164 fill=none stroke=var(--fw-border-strong) stroke-width=14 stroke-dasharray=1.1,9.2044 transform=rotate(-90.192,200,200)
circle cx=200 cy=200 r=161 fill=none stroke=var(--fw-fg) stroke-width=20 stroke-dasharray=1.6,48.9796 transform=rotate(-90.285,200,200)
circle cx=200 cy=200 r=158 fill=none stroke=var(--fw-fg) stroke-width=26 stroke-dasharray=3,96.274 transform=rotate(-90.544,200,200)
circle cx=200 cy=132 r=30 fill=var(--fw-bg) stroke=var(--fw-border-strong) stroke-width=1
circle cx=200 cy=132 r=25 fill=none stroke=var(--fw-fg) stroke-width=6 stroke-dasharray=1,14.708 transform=rotate(-91.146,200,132)
rect x=146 y=256 width=108 height=44 rx=3 fill=var(--fw-bg) stroke=var(--fw-border-strong) stroke-width=1`

var (
	heroStyle = css.Style(
		css.DisplayGrid(),
		css.GridColsTracks(css.MinMax(css.PxTrack(0), css.Fr(6)), css.MinMax(css.PxTrack(0), css.Fr(5))),
		css.GridTemplateAreas(`"copy dial" "ctrl dial"`),
		sx("grid-template-rows: auto 1fr; gap: 1.5rem clamp(2rem, 5vw, 4.5rem); padding-bottom: 1rem"),
		css.Media("(max-width: 900px)", css.GridCols(1), css.GridTemplateAreas(`"copy" "dial" "ctrl"`)),
	)
	heroCopyStyle  = sx("grid-area: copy; display: flex; flex-direction: column; gap: 1.25rem; padding-top: 1rem")
	heroCtrlStyle  = sx("grid-area: ctrl; display: flex; flex-direction: column; gap: 1.5rem")
	heroTitleStyle = sx("margin: 0; font-family: var(--fw-font-display); font-weight: 600; font-size: clamp(2.75rem, 6.4vw, 4.75rem); line-height: 0.98; letter-spacing: -0.015em; max-width: 13ch; text-wrap: balance")
	dialWrapStyle  = sx("grid-area: dial; display: flex; flex-direction: column; gap: 1rem; align-self: start")
	dialSvgStyle   = sx("width: 100%; height: auto; max-width: 520px; margin-inline: auto")
	dialNumStyle   = sx("font-family: var(--fw-font-display); font-weight: 600; font-size: 22px; fill: var(--fw-fg)")
	readoutStyle   = sx("font-family: var(--fw-font-display); font-weight: 600; font-size: 30px; font-variant-numeric: tabular-nums; fill: var(--fw-fg)")
	dialSmallStyle = sx("font-family: var(--fw-font-display); font-weight: 500; font-size: 13px; fill: var(--fw-muted)")

	// Slider: a graduated gauge rail with a round knob (a11y.Slider underneath).
	sliderRailStyle  = sx("position: relative; flex: 1; min-width: 140px; height: 36px; cursor: pointer; touch-action: none")
	sliderTrackStyle = sx("position: absolute; left: 0; right: 0; top: 15px; height: 6px; background-color: var(--fw-surface-alt); border: 1px solid var(--fw-border-strong); background-image: repeating-linear-gradient(90deg, transparent 0 calc(10% - 1px), var(--fw-border-strong) calc(10% - 1px) 10%)")
	sliderFillStyle  = sx("height: 100%; background: var(--fw-fg); width: var(--v, 0%)")
	sliderThumbStyle = sx("position: absolute; top: 7px; left: calc(var(--v, 0%) - 11px); width: 22px; height: 22px; border-radius: 50%; background: var(--fw-bg); border: 2px solid var(--fw-fg); box-shadow: inset 0 0 0 4px var(--fw-bg), inset 0 0 0 7px var(--fw-red)", focusRing)
	stepBtnStyle     = sx("min-width: 46px; font-size: 0.9375rem", btnSmallStyle, tNum)
	stepGroupStyle   = sx("display: flex; gap: 0.3rem")

	// Reactive-graph strip under the dial.
	stripStyle      = sx("display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)) minmax(0, 1.45fr); gap: 1px; background: var(--fw-border); border: 1px solid var(--fw-fg)", css.Media("(max-width: 1240px)", css.GridCols(2)))
	stripHeadStyle  = sx("display: flex; align-items: center; justify-content: space-between; gap: 0.4rem")
	stripCellStyle  = sx("background: var(--fw-bg); padding: 0.6rem; display: flex; flex-direction: column; gap: 0.1rem")
	stripValueStyle = sx("font-size: 1.375rem; font-weight: 600; line-height: 1.1", tNum)
	stripKindStyle  = sx("font-family: var(--fw-font-code); font-size: 0.75rem; color: var(--fw-muted)")
	lampStyle       = sx("display: inline-block; flex: none; width: 8px; height: 8px; border-radius: 50%; background: var(--fw-red); opacity: 0.18; animation: fw-lamp-a 900ms ease-out")
	lampAltStyle    = sx("animation-name: fw-lamp-b")
	lampOnStyle     = sx("opacity: 1; animation: none")

	installStyle  = sx("display: flex; align-items: center; gap: 0.5rem; padding: 0.35rem; padding-inline-start: 0.85rem; background: var(--fw-code-bg); color: var(--fw-code-fg); border-radius: 3px; max-width: 560px")
	installCode   = sx("flex: 1; min-width: 0; overflow-x: auto; white-space: nowrap; scrollbar-width: none", tCode)
	copyBtnStyle  = sx("background: transparent; color: var(--fw-code-fg); border-color: rgba(220, 227, 223, 0.35)", btnSmallStyle, hover("border-color: var(--fw-code-fg); background: rgba(220, 227, 223, 0.08)"))
	pageStackXL   = sx("display: flex; flex-direction: column; gap: var(--fw-space-xl)")
	resultCell    = sx("font-size: 1.5rem; font-weight: 600; white-space: nowrap; line-height: 1.2", tdStyle, tNum, stackCell)
	rowHeadCell   = sx("font-weight: 500; text-align: start", tdStyle, stackCell)
	softCell      = sx("color: var(--fw-fg-soft)", tdStyle, stackCell)
	itemCell      = sx("color: var(--fw-muted); font-size: 1rem", tdStyle, tNum, css.Media("(max-width: 640px)", decl("display: none")...))
	partCell      = sx("", tdStyle, stackCell)
	nowrapCell    = sx("white-space: nowrap", tdStyle)
	whereCell     = sx("white-space: nowrap", tdStyle, stackCell)
	sheetRowStyle = sx("display: grid; grid-template-columns: 44px minmax(0, 1fr) minmax(0, 0.9fr); gap: 0.25rem 1.25rem; padding: 0.85rem 0.25rem; border-bottom: 1px solid var(--fw-border); color: var(--fw-fg); text-decoration: none",
		hover("background: var(--fw-subtle-hover)"), focusRing, css.Media("(max-width: 720px)", decl("grid-template-columns: 36px minmax(0, 1fr)")...))
	sheetNumStyle   = sx("font-size: 1.375rem; font-weight: 600; color: var(--fw-muted); line-height: 1.2", tNum)
	sheetTitleStyle = sx("font-weight: 600; font-size: 1.0625rem")
	sheetAPIStyle   = sx("display: flex; flex-wrap: wrap; gap: 0.3rem; align-content: start", css.Media("(max-width: 720px)", decl("grid-column: 2")...))
	ruleTop         = sx("border-top: 1px solid var(--fw-fg)")
)

func homePage(ctx context.Context, rc *router.Context) h.Node {
	slider := a11y.NewSlider(ctx, a11y.SliderOptions{Min: 0, Max: 999, Step: 1, Value: 0, Label: "Signal value"})
	count := rx.NewMemo(ctx, func(t *rx.Track) int { return int(math.Round(slider.Value(t))) })
	hundreds := rx.NewMemo(ctx, func(t *rx.Track) int { return count.Get(t) / 100 })
	parity := rx.NewMemo(ctx, func(t *rx.Track) string {
		if count.Get(t)%2 == 0 {
			return "even"
		}
		return "odd"
	})
	needle := anim.NewSpringSignal(ctx, needleSpring, func(t *rx.Track) float64 { return float64(count.Get(t)) })
	moving := func(t *rx.Track) bool { return !needle.IsSettled(t) }
	copied := rx.New("") // "", "ok" or "failed"

	steps := func(deltas ...int) h.Node {
		items := []h.Item{stepGroupStyle}
		for _, d := range deltas {
			d := d
			label := "+" + strconv.Itoa(d)
			if d < 0 {
				label = "\u2212" + strconv.Itoa(-d)
			}
			items = append(items, h.Button(stepBtnStyle, h.Type("button"), h.Aria("label", "Change value by "+strconv.Itoa(d)),
				h.Click(func() { slider.SetValue(slider.ValueSignal().Peek() + float64(d)) }), h.T(label)))
		}
		return h.Div(items...)
	}
	intText := func(m *rx.Memo[int]) rx.Getter[string] {
		return func(t *rx.Track) string { return strconv.Itoa(m.Get(t)) }
	}

	return h.Div(pageStackXL,
		head.Title("Web apps in pure Go"),
		h.Section(heroStyle,
			h.Div(heroCopyStyle,
				el("h1", heroTitleStyle, "Web apps in pure Go, updated node by node."),
				el("p", leadStyle, "GoWebFrameWerks compiles your Go to WebAssembly. A signal writes straight to the DOM nodes that read it: no virtual DOM to diff, no JavaScript to maintain. The dial on this page is that runtime, live. Move it."),
			),
			h.Div(heroCtrlStyle,
				h.Div(colTightStyle,
					h.Label(mutedStyle, h.ID("hero-slider-label"), h.T("Signal value, 0 to 999")),
					h.Div(rowWrapStyle, steps(-100, -10, -1), heroSlider(slider), steps(1, 10, 100)),
				),
				h.Div(colTightStyle,
					h.Div(installStyle,
						el("code", installCode, installCmd),
						h.Button(copyBtnStyle, h.Type("button"), h.TestID("hero-copy"),
							h.Click(func() {
								copyToClipboard(installCmd, func(ok bool) {
									if ok {
										copied.Set("ok")
									} else {
										copied.Set("failed")
									}
									rx.After(ctx, 4*time.Second, func() { copied.Set("") })
								})
							}),
							h.Text(func(t *rx.Track) string {
								if copied.Get(t) == "ok" {
									return "Copied"
								}
								return "Copy"
							}),
						),
					),
					animIf(func(t *rx.Track) bool { return copied.Get(t) != "" }, siteFadeTrans, func(context.Context) h.Node {
						return h.P(mutedStyle, h.Role("status"), h.Text(func(t *rx.Track) string {
							if copied.Get(t) == "failed" {
								return "The browser blocked the copy. Select the command and copy it yourself."
							}
							return "Copied. Paste it into a module that targets Go 1.25 or later."
						}))
					}),
				),
				h.Div(rowWrapStyle,
					siteLink(rc, "/demos", btnPrimaryStyle, h.T("Open the demos")),
					siteLink(rc, "/studio", btnSecondaryStyle, h.T("Try the 1.3.0 studio")),
					extLink(docsURL, "Read the docs"),
				),
			),
			h.Div(dialWrapStyle,
				h.OnMount(func(mctx context.Context, _ *h.ElRef) {
					// The site's one unprompted motion: the needle sweeps up to its
					// first reading, turning the dial four times like a real indicator.
					rx.After(mctx, 450*time.Millisecond, func() {
						if slider.ValueSignal().Peek() == 0 {
							slider.SetValue(427)
						}
					})
				}),
				dialSVG(needle, count),
				h.Div(stripStyle, h.Role("group"), h.Aria("label", "What the last change updated"),
					stripCell(ctx, "rx.Signal", "count", intText(count), nil),
					stripCell(ctx, "rx.Memo", "hundreds", intText(hundreds), nil),
					stripCell(ctx, "rx.Memo", "parity", parity.Get, nil),
					stripCell(ctx, "anim.SpringSignal", "needle", func(t *rx.Track) string {
						if moving(t) {
							return "moving"
						}
						return "at rest"
					}, moving),
				),
				el("p", mutedStyle, "A lamp lights only when its value changes. Step by 1 and the hundreds lamp stays dark: nothing that reads it is touched, and nothing re-renders."),
			),
		),
		measuredSection(rc),
		releaseSection(),
		partsListSection(rc),
		specSection("Examples", "Graduated from a forty-line counter to a multi-core workbench. Every one runs in this page.", sheetIndex(rc)),
	)
}

// stripCell shows one node of the dial's reactive graph. Its lamp replays a
// one-shot CSS animation each time the value changes by alternating between
// two identical keyframe names; no element is remounted. When steady is set,
// the lamp stays lit while it reports true instead.
func stripCell(ctx context.Context, kind, name string, value rx.Getter[string], steady rx.Getter[bool]) h.Node {
	lamp := []h.Item{lampStyle, h.Aria("hidden", "true")}
	if steady != nil {
		lamp = append(lamp, css.When(steady, lampOnStyle))
	} else {
		prev, flips, first := "", 0, true
		alt := rx.NewMemo(ctx, func(t *rx.Track) int {
			v := value(t)
			if !first && v != prev {
				flips++
			}
			first, prev = false, v
			return flips
		})
		lamp = append(lamp, css.When(func(t *rx.Track) bool { return alt.Get(t)%2 == 1 }, lampAltStyle))
	}
	return h.Div(stripCellStyle,
		h.Div(stripHeadStyle, el("code", stripKindStyle, kind), h.Span(lamp...)),
		h.Span(stripValueStyle, h.Text(value)),
		el("span", softStyle, name),
	)
}

func heroSlider(s *a11y.Slider) h.Node {
	var rail h.ElRef
	dragging := false
	setFromX := func(x float64) {
		if r := rail.BoundingRect(); r.Width > 0 {
			s.SetValue(math.Round((x - r.Left) / r.Width * 999))
		}
	}
	return h.Div(sliderRailStyle, h.Ref(&rail), css.BindPercent("--v", s.Percent),
		h.On("pointerdown", func(e h.Event) {
			e.PreventDefault()
			dragging = true
			setFromX(e.ClientX())
		}),
		h.OnWindow("pointermove", func(e h.Event) {
			if dragging {
				setFromX(e.ClientX())
			}
		}),
		h.OnWindow("pointerup", func(h.Event) { dragging = false }),
		h.Div(sliderTrackStyle, h.Div(sliderFillStyle)),
		h.Div(sliderThumbStyle, s.Thumb(), h.TestID("hero-slider"), h.Aria("labelledby", "hero-slider-label")),
	)
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func rotate(deg float64, c string) string { return "rotate(" + ftoa(deg) + " " + c + ")" }

// dialSVG draws the dial indicator: a 0–100 main scale whose red needle turns
// once per hundred, a blued-steel revolution counter for the hundreds, and a
// digital readout bound to the signal itself (no spring) for comparison.
func dialSVG(needle *anim.SpringSignal, count *rx.Memo[int]) h.Node {
	items := append([]h.Item{dialSvgStyle, h.Attr("viewBox", "0 0 400 400"), h.Role("img"),
		h.BindAttr("aria-label", func(t *rx.Track) string { return "Dial indicator reading " + strconv.Itoa(count.Get(t)) }),
	}, svgDraw(dialFace)...)
	for i := 0; i < 10; i++ {
		a := float64(i) * math.Pi / 5
		items = append(items, sv("text", "x="+ftoa(200+126*math.Sin(a))+" y="+ftoa(200-126*math.Cos(a))+" text-anchor=middle dominant-baseline=central",
			dialNumStyle, h.T(strconv.Itoa(i*10))))
	}
	items = append(items,
		sv("g", "", h.BindAttr("transform", func(t *rx.Track) string { return rotate(needle.Get(t)*0.36, "200 132") }),
			sv("line", "x1=200 y1=137 x2=200 y2=110 stroke=var(--fw-blue) stroke-width=3 stroke-linecap=round")),
		sv("circle", "cx=200 cy=132 r=3.5 fill=var(--fw-blue)"),
		sv("text", "x=200 y=176 text-anchor=middle", dialSmallStyle, h.T("\u00d7100")),
		sv("text", "x=200 y=279 text-anchor=middle dominant-baseline=central", readoutStyle, h.TestID("hero-counter-val"),
			h.Text(func(t *rx.Track) string {
				v := strconv.Itoa(count.Get(t))
				for len(v) < 3 {
					v = "0" + v
				}
				return v
			})),
		sv("text", "x=200 y=247 text-anchor=middle", dialSmallStyle, h.T("GoWebFrameWerks")),
		sv("g", "", h.BindAttr("transform", func(t *rx.Track) string { return rotate(needle.Get(t)*3.6, "200 200") }),
			sv("line", "x1=200 y1=236 x2=200 y2=42 stroke=var(--fw-red) stroke-width=3 stroke-linecap=round"),
			sv("circle", "cx=200 cy=228 r=7 fill=var(--fw-red)")),
		sv("circle", "cx=200 cy=200 r=11 fill=var(--fw-fg)"),
		sv("circle", "cx=200 cy=200 r=3 fill=var(--fw-red)"),
	)
	return h.Elem("svg", items...)
}

// table renders a ruled inspection table from a header and rows of cells.
func table(head []string, rows ...h.Item) h.Node {
	ths := make([]h.Item, len(head))
	for i, c := range head {
		ths[i] = h.Th(thStyle, h.Attr("scope", "col"), h.T(c))
	}
	return h.Div(tableWrapStyle, h.Table(tableStyle, h.Thead(h.Tr(ths...)), h.Tbody(rows...)))
}

// stackTable is table for prose rows: it stacks into records on phones. Rows
// use stackRow and cells built on stackCell.
func stackTable(head []string, rows ...h.Item) h.Node {
	ths := make([]h.Item, len(head))
	for i, c := range head {
		ths[i] = h.Th(thStyle, h.Attr("scope", "col"), h.T(c))
	}
	return h.Div(tableWrapStyle, h.Table(tableStyle, h.Thead(css.Style(stackHead), h.Tr(ths...)), h.Tbody(rows...)))
}

const measured = `Fine-grained updates, 16 scenarios|3.15× React|Geometric mean. Swapping two rows in 1,000 is 13.23× faster because only two rows move.
Mount and first paint, 7 scenarios|1.03× React|Level with React on first render. Use virtual.List for lists above 1,000 rows.
DOM parity|23 of 23|A TreeWalker checksum of tags, classes, data attributes and text matches across all three.`

func measuredSection(rc *router.Context) h.Node {
	var rows []h.Item
	for _, ln := range splitLines(measured) {
		f := splitBar(ln)
		rows = append(rows, h.Tr(stackRow, h.Th(rowHeadCell, h.Attr("scope", "row"), h.T(f[0])), el("td", resultCell, f[1]), el("td", softCell, f[2])))
	}
	return specSection("Measured", "Headless Chromium against vanilla JS and React 19.2.4 with React.memo. Recorded on Linux CI with the 1.3.0 build; every scenario verifies an identical DOM.",
		stackTable([]string{"Measure", "Result", "Detail"}, rows...),
		h.Div(siteLink(rc, "/benchmarks", textLinkStyle, h.T("See all 23 scenarios with p95 timings"))),
	)
}

// The 1.3.0 parts list: part | what it gives you | demo id | link label.
const partsList = `rx.CommandHistory, h.Shortcut|Undo and redo labelled commands, bound to Ctrl+Z and Ctrl+Shift+Z.|12-v13-reactive-core|Reactive core
rx.Reconcile|Merge fresh server data into a keyed list in one batch; unchanged rows keep their DOM nodes.|12-v13-reactive-core|Reactive core
rx.Deferred, rx.Transition|Keep typing responsive while an expensive update catches up in the background.|12-v13-reactive-core|Reactive core
rx.Optimistic|Show a save straight away and roll it back if the server refuses it.|12-v13-reactive-core|Reactive core
h.Loading, h.Reveal, h.Activity|Load without flashing, reveal sections in order, and keep hidden tabs alive.|12-v13-reactive-core|Reactive core
a11y widgets|Dialog, Drawer, Menu, Accordion, Stepper, ChipList, TreeView, Tooltip, Toast, ProgressBar, Slider and the overlay placement solver.|13-v13-a11y-widgets|Accessible widgets
anim.Fade, Slide, Scale, Collapse|Preset transitions for Presence and anim.If, used by every opening and closing on this site.|13-v13-a11y-widgets|Accessible widgets
h.BindValueWith, h.BindNumber|Input modifiers: Trim, Lazy and number parsing that never clobbers half-typed input.|14-v13-forms-tables-locale|Forms, tables, locales
virtual.TableSort, virtual.Paginator, h.Delegate|Sortable, paginated tables that handle every row with one listener.|14-v13-forms-tables-locale|Forms, tables, locales
i18n.Select, i18n.Ordinal, i18n.WithLocale|ICU select and ordinal messages in a scoped locale, with Arabic and Hebrew right-to-left.|14-v13-forms-tables-locale|Forms, tables, locales
storage.LocalSignal, observers.MatchMedia, rc.NavTiming(t)|This site's saved theme, its system-theme fallback and the footer's navigation timing.||This page`

func partsListSection(rc *router.Context) h.Node {
	var rows []h.Item
	for i, ln := range splitLines(partsList) {
		f := splitBar(ln)
		where := h.T(f[3])
		if f[2] != "" {
			where = siteLink(rc, "/demos/"+f[2], textLinkStyle, h.T(f[3]))
		}
		rows = append(rows, h.Tr(stackRow, el("td", itemCell, strconv.Itoa(i+1)), h.Td(partCell, el("code", codeNameStyle, f[0])), el("td", softCell, f[1]), h.Td(whereCell, where)))
	}
	return specSection("Added in 1.3.0", "The parts list from that release. Each part has a live sheet in the studio.",
		stackTable([]string{"Item", "Part", "What it gives you", "Try it"}, rows...),
		h.Div(siteLink(rc, "/studio", btnSecondaryStyle, h.T("Open the 1.3.0 studio"))),
	)
}

func sheetIndex(rc *router.Context) h.Node {
	rows := []h.Item{ruleTop}
	for _, d := range demoCatalog {
		chips := []h.Item{sheetAPIStyle}
		for _, api := range d.APIs {
			chips = append(chips, el("span", chipStyle, api))
		}
		rows = append(rows, siteLink(rc, "/demos/"+d.ID, sheetRowStyle,
			el("span", sheetNumStyle, d.Num),
			h.Span(colTightStyle, el("span", sheetTitleStyle, d.Title), el("span", proseStyle, d.Summary)),
			h.Span(chips...),
		))
	}
	return h.Div(rows...)
}
