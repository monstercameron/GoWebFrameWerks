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

	"github.com/monstercameron/GoWebFrameWidgets/charts"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// -----------------------------------------------------------------------------
// Overview (#/): the dial indicator hero, measurements, the parts list
// and the sheet index of examples.
// -----------------------------------------------------------------------------

// needleSpring is tuned like a damped instrument movement: a visible settle
// (about 6% overshoot) without ringing. It matches the spring of charts.Gauge,
// so the strip below the dial reports the needle the dial draws.
var needleSpring = anim.SpringConfig{Stiffness: 110, Damping: 14, Mass: 1, Precision: 0.01}

var (
	// Slider: a graduated gauge rail with a round knob (a11y.Slider underneath).
	sliderRailStyle  = sx("position: relative; flex: 1; min-width: 140px; height: 36px; cursor: pointer; touch-action: none")
	sliderTrackStyle = sx("position: absolute; left: 0; right: 0; top: 15px; height: 6px; background-color: var(--fw-surface-alt); border: 1px solid var(--fw-border-strong); background-image: repeating-linear-gradient(90deg, transparent 0 calc(10% - 1px), var(--fw-border-strong) calc(10% - 1px) 10%)")
	sliderFillStyle  = sx("height: 100%; background: var(--fw-fg); width: var(--v, 0%)")
	stepBtnStyle     = sx("min-width: 46px; font-size: 0.9375rem", btnSmallStyle, tNum)
	stepGroupStyle   = sx("display: flex; gap: 0.3rem")
	sliderThumbStyle = sx("position: absolute; top: 7px; left: calc(var(--v, 0%) - 11px); width: 22px; height: 22px; border-radius: 50%; background: var(--fw-bg); border: 2px solid var(--fw-fg); box-shadow: inset 0 0 0 4px var(--fw-bg), inset 0 0 0 7px var(--fw-red)", focusRing)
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

	steps := func(deltas ...int) func(context.Context) h.Node {
		return func(context.Context) h.Node {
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
	}
	intText := func(m *rx.Memo[int]) kit.Text {
		return kit.Fn(func(t *rx.Track) string { return strconv.Itoa(m.Get(t)) })
	}

	return widgets.Stack(ctx, widgets.StackOpts{Gap: widgets.GapXL, Items: []func(context.Context) h.Node{
		func(ctx context.Context) h.Node {
			return h.Fragment(head.Title("Web apps in pure Go"), widgets.Hero(ctx, widgets.HeroOpts{
				Title: kit.Lit("Web apps in pure Go, updated node by node."),
				Lead:  kit.Lit("GoWebFrameWerks compiles your Go to WebAssembly. A signal writes straight to the DOM nodes that read it: no virtual DOM to diff, no JavaScript to maintain. The dial on this page is that runtime, live. Move it."),
				Controls: func(ctx context.Context) h.Node {
					return h.Fragment(
						widgets.Stack(ctx, widgets.StackOpts{Gap: widgets.GapXS, Items: []func(context.Context) h.Node{
							func(context.Context) h.Node {
								return h.Label(mutedStyle, h.ID("hero-slider-label"), h.T("Signal value, 0 to 999"))
							},
							func(ctx context.Context) h.Node {
								return widgets.Stack(ctx, widgets.StackOpts{Row: true, Wrap: true, Gap: widgets.GapSM, Items: []func(context.Context) h.Node{
									steps(-100, -10, -1), func(context.Context) h.Node { return heroSlider(slider) }, steps(1, 10, 100)}})
							},
						}}),
						widgets.CopyField(ctx, widgets.CopyFieldOpts{Value: installCmd, NoSigil: true, Label: kit.Lit("Install command"),
							CopyLabel: kit.Lit("Copy"), CopiedLabel: kit.Lit("Copied"), Note: kit.Lit("Copied. Paste it into a module that targets Go 1.25 or later.")}),
						widgets.Stack(ctx, widgets.StackOpts{Row: true, Wrap: true, Gap: widgets.GapSM, Items: []func(context.Context) h.Node{
							func(ctx context.Context) h.Node { return btn(ctx, "/demos", kit.Primary, "Open the demos") },
							func(ctx context.Context) h.Node { return btn(ctx, "/studio", kit.Outline, "Try the studio") },
							func(ctx context.Context) h.Node { return extLink(ctx, docsURL, "Read the docs") },
						}}),
					)
				},
				Visual: func(ctx context.Context) h.Node {
					return widgets.Stack(ctx, widgets.StackOpts{
						Common: kit.Common{Attrs: []h.Item{h.OnMount(func(mctx context.Context, _ *h.ElRef) {
							// The site's one unprompted motion: the needle sweeps up to its
							// first reading, turning the dial four times like a real indicator.
							rx.After(mctx, 450*time.Millisecond, func() {
								if slider.ValueSignal().Peek() == 0 {
									slider.SetValue(427)
								}
							})
						})}},
						Items: []func(context.Context) h.Node{
							func(ctx context.Context) h.Node {
								return charts.Gauge(ctx, charts.GaugeOpts{
									Common:    kit.Common{AriaLabel: kit.Lit("Dial indicator")},
									Value:     func(t *rx.Track) float64 { return float64(count.Get(t)) },
									Engraving: kit.Lit("GoWebFrameWerks"),
								})
							},
							func(ctx context.Context) h.Node {
								return widgets.StatGrid(ctx, widgets.StatGridOpts{Label: kit.Lit("What the last change updated"), Strip: true, Items: []widgets.StatItem{
									{Kind: kit.Lit("rx.Signal"), Label: kit.Lit("count"), Value: intText(count), Lamp: true},
									{Kind: kit.Lit("rx.Memo"), Label: kit.Lit("hundreds"), Value: intText(hundreds), Lamp: true},
									{Kind: kit.Lit("rx.Memo"), Label: kit.Lit("parity"), Value: kit.Fn(parity.Get), Lamp: true},
									{Kind: kit.Lit("anim.SpringSignal"), Label: kit.Lit("needle"), Lamp: true, Lit: moving, Value: kit.Fn(func(t *rx.Track) string {
										if moving(t) {
											return "moving"
										}
										return "at rest"
									})},
								}})
							},
							func(context.Context) h.Node {
								return h.P(mutedStyle, h.T("A lamp lights only when its value changes. Step by 1 and the hundreds lamp stays dark: nothing that reads it is touched, and nothing re-renders."))
							},
						}})
				},
			}))
		},
		func(ctx context.Context) h.Node { return measuredSection(ctx) },
		func(ctx context.Context) h.Node { return releaseSection(ctx) },
		func(ctx context.Context) h.Node { return partsListSection(ctx) },
		func(ctx context.Context) h.Node {
			return specSection(ctx, "Examples", "Graduated from a forty-line counter to a multi-core workbench. Every one runs in this page.", sheetIndex(ctx))
		},
	}})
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

// ruledTable is a ruled inspection table over rows of text.
func ruledTable[T any](ctx context.Context, name string, stack bool, cols []widgets.Column[T], rows []T) h.Node {
	return widgets.Table(ctx, widgets.TableOpts[T]{Common: kit.Common{AriaLabel: kit.Lit(name)}, Columns: cols, Rows: staticRows(rows), Ruled: true, Stack: stack})
}

// staticRows holds rows that never change.
func staticRows[T any](rows []T) *rx.Signal[[]T] {
	return rx.NewEqual(rows, func(a, b []T) bool { return len(a) == len(b) })
}

// col is a column whose cells read one field of a text row.
func col(id, title string, field int, c widgets.Column[[]string]) widgets.Column[[]string] {
	c.ID, c.Title = id, kit.Lit(title)
	c.Value = func(r []string) string { return r[field] }
	return c
}

const measured = `Fine-grained updates, 16 scenarios|3.2 ms to swap two rows|The median for swapping two rows in a 1,000-row list was 3.2 ms in Werks and 38.8 ms in React.
Mount and first paint, 7 scenarios|1.18× React|Geometric mean: six wins and one tie. Use virtual.List for lists above 1,000 rows.
DOM parity|23 of 23|A TreeWalker checksum of tags, classes, data attributes and text matches across all three.`

func textRows(data string) [][]string {
	var rows [][]string
	for _, ln := range splitLines(data) {
		rows = append(rows, splitBar(ln))
	}
	return rows
}

func measuredSection(ctx context.Context) h.Node {
	return specSection(ctx, "Measured", "Headless Chromium against vanilla JS and React 19.2.4 with React.memo. Recorded on Linux CI with the "+benchBuild+" build, median of five runs; every scenario verifies an identical DOM. That run failed its regression gate and passed when it was repeated; see the benchmarks page.",
		ruledTable(ctx, "Measured results", true, []widgets.Column[[]string]{
			col("measure", "Measure", 0, widgets.Column[[]string]{RowHeader: true}),
			col("result", "Result", 1, widgets.Column[[]string]{Look: widgets.LookFigure}),
			col("detail", "Detail", 2, widgets.Column[[]string]{Look: widgets.LookSoft}),
		}, textRows(measured)),
		h.Div(textLink(ctx, "/benchmarks", "See all 23 scenarios with p95 timings")),
	)
}

// The parts list: part | what it gives you | demo id | link label.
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

func partsListSection(ctx context.Context) h.Node {
	rows := textRows(partsList)
	for i, r := range rows {
		rows[i] = append([]string{strconv.Itoa(i + 1)}, r...)
	}
	return specSection(ctx, "Parts to try", "The reactive, accessible and form parts that have a live sheet in the studio.",
		ruledTable(ctx, "Parts to try", true, []widgets.Column[[]string]{
			col("item", "Item", 0, widgets.Column[[]string]{Look: widgets.LookIndex}),
			col("part", "Part", 1, widgets.Column[[]string]{Look: widgets.LookCode}),
			col("gives", "What it gives you", 2, widgets.Column[[]string]{Look: widgets.LookSoft}),
			col("try", "Try it", 4, widgets.Column[[]string]{NoWrap: true, Cell: func(ctx context.Context, r []string) h.Node {
				if r[3] == "" {
					return h.T(r[4])
				}
				return textLink(ctx, "/demos/"+r[3], r[4])
			}}),
		}, rows),
		h.Div(btn(ctx, "/studio", kit.Outline, "Open the studio")),
	)
}

func sheetIndex(ctx context.Context) h.Node {
	items := make([]widgets.IndexItem, len(demoCatalog))
	for i, d := range demoCatalog {
		items[i] = widgets.IndexItem{Number: kit.Lit(d.Num), Title: kit.Lit(d.Title), Text: kit.Lit(d.Summary), Tags: d.APIs, Href: "/demos/" + d.ID}
	}
	return widgets.IndexList(ctx, widgets.IndexListOpts{Label: kit.Lit("Examples"), Items: items})
}
