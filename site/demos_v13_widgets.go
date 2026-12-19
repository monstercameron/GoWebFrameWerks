package main

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// -----------------------------------------------------------------------------
// 1.3.0 studio, sheet 13: headless a11y widgets. Each controller supplies the
// keyboard handling, focus management and ARIA wiring; this file only styles.
// -----------------------------------------------------------------------------

var (
	scrimStyle    = sx("position: fixed; inset: 0; background: rgba(20, 26, 30, 0.42); z-index: 60; display: grid; place-items: center; padding: 1rem")
	dialogStyle   = sx("width: min(440px, 100%); background: var(--fw-bg); border: 1px solid var(--fw-fg); border-radius: 4px; box-shadow: var(--fw-shadow-float); padding: 1.25rem; display: flex; flex-direction: column; gap: 0.9rem")
	drawerStyle   = sx("position: fixed; top: 0; bottom: 0; right: 0; width: min(340px, 88vw); background: var(--fw-bg); border-inline-start: 1px solid var(--fw-fg); box-shadow: var(--fw-shadow-float); padding: 1.25rem; z-index: 61; display: flex; flex-direction: column; gap: 0.75rem")
	toastRegion   = sx("position: fixed; right: 1rem; bottom: 1rem; z-index: 70; display: flex; flex-direction: column; gap: 0.5rem; width: min(320px, calc(100vw - 2rem))")
	toastStyle    = sx("display: flex; justify-content: space-between; gap: 0.75rem; align-items: start; box-shadow: var(--fw-shadow-float)", bannerEmeraldStyle)
	accTrigger    = sx("display: flex; width: 100%; justify-content: space-between; align-items: center; padding: 0.6rem 0.2rem; background: none; border: none; border-bottom: 1px solid var(--fw-border); font: inherit; font-weight: 600; color: var(--fw-fg); cursor: pointer; text-align: start", focusRing)
	accMark       = sx("font-family: var(--fw-font-display); font-size: 1.25rem; line-height: 1; transition: transform 160ms ease", css.AttrSel(`[data-open="true"]`, css.Transform("rotate(45deg)")))
	stepListStyle = sx("display: flex; gap: 0.25rem; list-style: none; margin: 0; padding: 0")
	stepStyle     = sx("flex: 1; padding: 0.45rem 0.5rem; border-top: 3px solid var(--fw-border); font-size: 0.8125rem; color: var(--fw-muted); cursor: pointer",
		attr(`[aria-current="step"]`, "border-top-color: var(--fw-red); color: var(--fw-fg); font-weight: 600"),
		attr(`[data-fw-step-completed="true"]`, "border-top-color: var(--fw-fg); color: var(--fw-fg)"))
	chipBoxStyle = sx("display: flex; flex-wrap: wrap; gap: 0.35rem; align-items: center; padding: 0.4rem; border: 1px solid var(--fw-border-strong); border-radius: 3px; background: var(--fw-surface-elev)",
		css.FocusWithin(decl("outline: 2px solid var(--boot-blue); outline-offset: 2px")...))
	tagStyle  = sx("display: inline-flex; align-items: center; gap: 0.3rem; padding: 0.15rem 0.2rem 0.15rem 0.5rem; background: var(--fw-surface-alt); border: 1px solid var(--fw-border); border-radius: 2px; font-size: 0.8125rem")
	tagXStyle = sx("border: none; background: none; color: var(--fw-muted); cursor: pointer; padding: 0 0.25rem; font-size: 1rem; line-height: 1", hover("color: var(--fw-red)"), focusRing)
	chipInput = sx("flex: 1; min-width: 8ch; border: none; background: transparent; outline: none; font-size: 0.875rem; padding: 0.2rem")
	treeItem  = sx("padding: 0.25rem 0.4rem; border-radius: 2px; cursor: pointer; list-style: none; outline: none",
		css.Focus(decl("box-shadow: inset 0 0 0 2px var(--fw-blue)")...), attr(`[aria-selected="true"]`, "background: var(--fw-fg); color: var(--fw-bg)"))
	treeGroup    = sx("margin: 0; padding-inline-start: 1.1rem; border-inline-start: 1px solid var(--fw-border)")
	tipWrap      = sx("position: relative; display: inline-flex")
	tipStyle     = sx("position: absolute; bottom: calc(100% + 8px); left: 50%; transform: translateX(-50%); width: max-content; max-width: 240px; padding: 0.4rem 0.6rem; background: var(--fw-fg); color: var(--fw-bg); font-size: 0.8125rem; border-radius: 3px; pointer-events: none")
	progTrack    = sx("height: 8px; background: var(--fw-surface-alt); border: 1px solid var(--fw-border-strong)")
	progFill     = sx("height: 100%; width: var(--p, 0%); background: var(--fw-fg); transition: width 120ms linear")
	menuPanel    = sx("position: absolute; top: calc(100% + 4px); left: 0; z-index: 20; min-width: 160px; margin: 0; padding: 0.25rem; list-style: none; background: var(--fw-bg); border: 1px solid var(--fw-fg); border-radius: 3px; box-shadow: var(--fw-shadow-float)")
	listNone     = sx("list-style: none")
	logListStyle = sx("list-style: none; margin: 0; padding: 0", colTightStyle)
	menuWrap     = sx("position: relative; display: inline-block")
)

var accordionSections = [][2]string{
	{"Zeroing the dial", "Rest the plunger on the reference block, then turn the bezel until the needle sits at 0. Lock the bezel before measuring."},
	{"Reading the revolution counter", "The small hand counts whole turns of the main needle. Add hundreds from the counter to the main scale reading."},
	{"Storing the instrument", "Retract the plunger, fit the cap and store the indicator face up, away from magnetic bases."},
}

func renderDemo13Widgets(ctx context.Context) h.Node {
	toasts := a11y.NewToastManager(ctx, a11y.WithMaxToasts(3), a11y.WithDefaultDuration(4*time.Second))
	notify := func(title, msg string) {
		toasts.Push(a11y.ToastItem{Title: title, Message: msg, Level: a11y.ToastSuccess})
	}

	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true})
	drawer := a11y.NewDrawer(ctx, a11y.DrawerOptions{Side: a11y.DrawerRight, CloseOnBackdrop: true, Title: "Instrument log", PanelAttrs: []h.Item{drawerStyle}})

	unit := rx.New("\u00b5m")
	unitItem := func(u string) a11y.MenuItem {
		return a11y.MenuItem{ID: "unit-" + u, Label: u, CheckedFn: func(t *rx.Track) bool { return unit.Get(t) == u }, OnSelect: func() { unit.Set(u) }}
	}
	menu := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{unitItem("\u00b5m"), unitItem("mm"), unitItem("in")}, PanelAttrs: []h.Item{menuPanel}})

	acc := a11y.NewAccordion(ctx, len(accordionSections), a11y.AccordionOptions{InitialOpen: []int{0}})
	accNodes := []h.Item{ruleTop}
	for i, s := range accordionSections {
		i, body := i, s[1]
		open := rx.At(acc.IsExpanded, i)
		accNodes = append(accNodes, h.Div(
			h.Button(accTrigger, h.Type("button"), acc.Trigger(i), h.T(s[0]),
				h.Span(accMark, h.Aria("hidden", "true"), h.BindAttr("data-open", func(t *rx.Track) string { return strconv.FormatBool(open(t)) }), h.T("+"))),
			// The panel keeps its region semantics; anim.Collapse animates the content.
			h.Div(h.ID(acc.PanelID(i)), h.Role("region"), h.Aria("labelledby", acc.TriggerID(i)),
				animIf(open, anim.Collapse(anim.WithDistance(160)), func(context.Context) h.Node {
					return h.P(statusStyle, css.Style(css.PaddingY(css.Rem(0.6))), h.T(body))
				})),
		))
	}

	steps := a11y.NewStepper(ctx, a11y.StepperOptions{Linear: true, Steps: []a11y.StepDef{{ID: "zero", Label: "Zero the dial"}, {ID: "read", Label: "Take readings"}, {ID: "sign", Label: "Sign off"}}})
	stepNotes := []string{"Turn the bezel until the needle rests on 0, then lock it.", "Record ten readings across the travel of the plunger.", "Check the readings against tolerance and sign the record."}
	stepItems := []h.Item{stepListStyle, h.Aria("label", "Calibration steps")}
	stepPanels := []h.Item{}
	for i, s := range []string{"Zero the dial", "Take readings", "Sign off"} {
		stepItems = append(stepItems, h.Li(stepStyle, steps.Step(i), h.T(strconv.Itoa(i+1)+". "+s)))
		stepPanels = append(stepPanels, steps.Panel(i, el("p", statusStyle, stepNotes[i])))
	}

	chips := a11y.NewChipList(ctx, a11y.ChipListOptions{Initial: []string{"bench A", "metric"}, Max: 6})
	draft := rx.New("")

	treeNodes := []a11y.TreeNode{
		{ID: "lab", Label: "Metrology lab", Children: []a11y.TreeNode{
			{ID: "a", Label: "Bench A", Children: []a11y.TreeNode{{ID: "di12", Label: "Dial indicator DI-12"}, {ID: "mc3", Label: "Micrometer MC-3"}}},
			{ID: "b", Label: "Bench B", Children: []a11y.TreeNode{{ID: "gb", Label: "Gauge block set"}, {ID: "hg", Label: "Height gauge HG-1"}}},
		}},
	}
	tree := a11y.NewTreeView(ctx, a11y.TreeOptions{Label: "Instruments", InitialExpanded: []string{"lab", "a"}, Nodes: treeNodes, OnSelect: func(id string, sel bool) {
		if sel {
			notify("Selected", "Instrument "+id+" selected in the tree.")
		}
	}})
	var renderTree func(nodes []a11y.TreeNode) h.Node
	renderTree = func(nodes []a11y.TreeNode) h.Node {
		items := []h.Item{}
		for _, n := range nodes {
			n := n
			li := []h.Item{h.Div(treeItem, tree.Item(n.ID), h.T(n.Label))}
			if len(n.Children) > 0 {
				li = append(li, h.If(func(t *rx.Track) bool { return tree.IsExpanded(t, n.ID) }, func(context.Context) h.Node {
					return h.Ul(treeGroup, h.Role("group"), renderTree(n.Children))
				}))
			}
			items = append(items, h.Li(append([]h.Item{listNone}, li...)...))
		}
		return h.Fragment(items...)
	}

	tip := a11y.NewTooltip(ctx, a11y.TooltipOptions{})
	place := a11y.ComputeOverlayPosition(a11y.Rect{X: 20, Y: 8, Width: 120, Height: 32}, a11y.Rect{Width: 220, Height: 40}, a11y.Rect{Width: 360, Height: 400},
		a11y.PositionOptions{Placement: a11y.Top, Offset: 8, Padding: 8, Flip: true, Shift: true})

	prog := a11y.NewProgressBar(ctx, a11y.ProgressOptions{Max: 100, Label: "Self-test progress"})
	var stopTest func()
	runTest := func() {
		if stopTest != nil {
			stopTest()
		}
		prog.ValueSignal().Set(0)
		stopTest = rx.Every(ctx, 60*time.Millisecond, func() {
			if v := prog.ValueSignal().Peek() + 4; v < 100 {
				prog.ValueSignal().Set(v)
			} else {
				prog.ValueSignal().Set(100)
				stopTest()
				notify("Self-test passed", "All 20 points within \u00b16 \u00b5m.")
			}
		})
	}

	return h.Div(studioGridStyle,
		plate("Dialog and drawer", "a11y.Dialog traps focus, closes on Escape and returns focus to the button. The drawer is the same controller anchored to an edge.",
			h.Div(rowWrapStyle,
				h.Button(btnPrimaryStyle, h.Type("button"), dlg.Trigger(), h.T("Recalibrate DI-12")),
				h.Button(btnSecondaryStyle, h.Type("button"), drawer.Trigger(), h.T("Open the instrument log"))),
			h.Portal("#modal-root", func(context.Context) h.Node {
				return h.Fragment(
					animIf(dlg.IsOpen, siteFadeTrans, func(context.Context) h.Node {
						return h.Div(scrimStyle, dlg.Backdrop(), h.Div(dialogStyle, dlg.Dialog(),
							h.H2(specTitleStyle, dlg.Title(), h.T("Recalibrate DI-12?")),
							h.P(proseStyle, dlg.Desc(), h.T("The indicator goes out of service for about ten minutes while you zero it and take readings.")),
							h.Div(rowWrapStyle,
								button(btnPrimaryStyle, "Start recalibration", func() { dlg.Close(); notify("Recalibration started", "DI-12 is out of service.") }),
								button(btnSecondaryStyle, "Keep it in service", dlg.Close))))
					}),
					drawer.Panel("", func(context.Context) h.Node {
						return h.Fragment(
							h.Ul(logListStyle, el("li", softStyle, "09:12 DI-12 zeroed against the 25 mm block."), el("li", softStyle, "09:20 Ten readings recorded, largest +9.1 µm."), el("li", softStyle, "09:31 Signed off by the bench supervisor.")),
							button(btnSmallStyle, "Close the log", drawer.Close))
					}),
					h.Div(toastRegion, toasts.Region(), h.ForValues(toasts.Items, func(_ context.Context, it a11y.ToastItem) h.Node {
						return h.Div(toastStyle, toasts.Toast(it),
							h.Div(colTightStyle, el("strong", strongStyle, it.Title), el("span", softStyle, it.Message)),
							h.Button(tagXStyle, h.Type("button"), h.Aria("label", "Dismiss"), h.Click(func() { toasts.Dismiss(it.ID) }), h.T("\u00d7")))
					})),
				)
			}),
		),
		plate("Menu and tooltip", "a11y.Menu supports arrow keys, Home, End and type-ahead. The tooltip is wired with aria-describedby and opens on hover and focus.",
			h.Div(rowWrapStyle,
				h.Div(menuWrap,
					h.Button(btnSmallStyle, h.Type("button"), menu.Trigger(), text(func(t *rx.Track) string { return "Units: " + unit.Get(t) })),
					menu.Panel(nil)),
				h.Span(tipWrap,
					h.Button(btnSmallStyle, h.Type("button"), tip.Trigger(), h.On("mouseenter", func(h.Event) { tip.Show() }), h.On("mouseleave", func(h.Event) { tip.Close() }),
						h.On("focus", func(h.Event) { tip.Show() }), h.On("blur", func(h.Event) { tip.Close() }), h.T("What is \u00b5m?")),
					h.If(tip.IsOpen, func(context.Context) h.Node {
						return h.Span(tipStyle, tip.Tooltip(), h.T("A micrometre: one thousandth of a millimetre."))
					}))),
			el("p", mutedStyle, "a11y.ComputeOverlayPosition is the pure placement solver behind overlays. For a tooltip near the top of a 360 px viewport it returns "+
				place.Placement.String()+" at x "+strconv.Itoa(int(place.X))+", y "+strconv.Itoa(int(place.Y))+", flipped "+strconv.FormatBool(place.Flipped)+"."),
		),
		plate("Accordion", "Arrow keys move between headers. Opening and closing animates with anim.Collapse instead of snapping.", h.Div(accNodes...)),
		plate("Stepper", "A linear a11y.Stepper: steps unlock in order and mark themselves complete.",
			h.Ol(stepItems...),
			h.Div(stepPanels...),
			h.Div(rowWrapStyle,
				button(btnSecondaryStyle, "Back", func() { steps.Prev() }),
				button(btnPrimaryStyle, "Complete step", func() {
					steps.CompleteCurrent()
					if !steps.Next() {
						notify("Calibration signed off", "All three steps are complete.")
					}
				}))),
		plate("Tags and tree", "Type a tag and press Enter or comma; Backspace removes the last one. The tree supports arrow keys, Home and End.",
			h.Div(chipBoxStyle,
				h.ForValues(func(t *rx.Track) []string { return chips.Chips(t) }, func(_ context.Context, c string) h.Node {
					return h.Span(tagStyle, h.T(c), h.Button(tagXStyle, h.Type("button"), h.Aria("label", "Remove "+c), h.Click(func() { chips.RemoveValue(c) }), h.T("\u00d7")))
				}),
				h.Input(chipInput, h.Type("text"), h.Aria("label", "Add a tag"), h.Attr("placeholder", "Add a tag"), h.BindValue(draft), chips.Input(draft))),
			h.Ul(css.Style(css.Margin(css.Zero), css.Padding(css.Zero)), tree.Tree(), renderTree(treeNodes)),
		),
		plate("Progress and toast", "a11y.ProgressBar exposes aria-valuenow as it fills. Toasts announce politely and dismiss themselves.",
			h.Div(progTrack, prog.Bar(), css.BindPercent("--p", prog.Percent), h.Div(progFill)),
			h.Div(rowWrapStyle,
				button(btnPrimaryStyle, "Run self-test", runTest),
				h.Span(tNum, text(func(t *rx.Track) string { return strconv.Itoa(int(prog.Percent(t))) + "%" })))),
	)
}
