package main

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// -----------------------------------------------------------------------------
// Studio, sheet 13: headless a11y widgets. Each controller supplies the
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

	drawerRootStyle = sx("position: fixed; inset: 0; z-index: 61")
	drawerScrim     = sx("position: absolute; inset: 0; background: rgba(20, 26, 30, 0.42)")
	logScrollStyle  = sx("max-height: 210px; overflow-y: auto; overscroll-behavior: contain; border-block: 1px solid var(--fw-border-strong)", focusRing)
	logLineStyle    = sx("padding: 0.3rem 0.1rem; border-bottom: 1px solid var(--fw-border); font-size: 0.875rem; color: var(--fw-fg-soft)")
	chipDragStyle   = sx("cursor: grab", attr(`[data-dragging="true"]`, "opacity: 0.45"), attr(`[data-over="true"]`, "box-shadow: inset 3px 0 0 var(--fw-blue)"))
)

// logLine is one line of the instrument log.
type logLine struct {
	ID   int
	Text string
}

var logTexts = []string{"DI-12 zeroed against the 25 mm block.", "Ten readings recorded, largest +9.1 \u00b5m.", "Signed off by the bench supervisor.",
	"MC-3 spindle checked for play.", "Gauge block set returned to the cabinet.", "HG-1 height gauge zeroed on the surface plate.", "Temperature logged at 20.1 \u00b0C."}

var accordionSections = [][2]string{
	{"Zeroing the dial", "Rest the plunger on the reference block, then turn the bezel until the needle sits at 0. Lock the bezel before measuring."},
	{"Reading the revolution counter", "The small hand counts whole turns of the main needle. Add hundreds from the counter to the main scale reading."},
	{"Storing the instrument", "Retract the plunger, fit the cap and store the indicator face up, away from magnetic bases."},
}

func renderDemo13Widgets(ctx context.Context) h.Node {
	visible := h.ActivityVisible(ctx)
	sheet := rx.New(false)
	toasts := a11y.NewToastManager(ctx, a11y.WithMaxToasts(3), a11y.WithDefaultDuration(4*time.Second))
	notify := func(title, msg string) {
		toasts.Push(a11y.ToastItem{Title: title, Message: msg, Level: a11y.ToastSuccess})
	}

	logTrigger, dlgTrigger := &h.ElRef{}, &h.ElRef{}
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true})
	drawer := a11y.NewDrawer(ctx, a11y.DrawerOptions{Side: a11y.DrawerRight, CloseOnBackdrop: true, Title: "Instrument log",
		OnOpenChange: func(open bool) {
			if !open {
				rx.After(ctx, 0, func() { logTrigger.Focus() })
			}
		}})

	unit := rx.New("µm")
	unitItem := func(u string) a11y.MenuItem {
		return a11y.MenuItem{ID: "unit-" + u, Label: u, CheckedFn: func(t *rx.Track) bool { return unit.Get(t) == u }, OnSelect: func() { unit.Set(u) }}
	}
	menu := a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{unitItem("µm"), unitItem("mm"), unitItem("in")}, PanelAttrs: []h.Item{menuPanel}})

	// ---- The instrument log: a feed that follows its end while you do ---------
	logLines := rx.NewKeyedList([]logLine{{1, logTexts[0]}, {2, logTexts[1]}, {3, logTexts[2]}}, func(l logLine) int { return l.ID })
	nextLog := 4
	follow := rx.New(true)
	unread := rx.New(0)
	scrollNote := rx.New("Following the newest line.")
	logRef := &h.ElRef{}
	toEnd := func() { logRef.SetScrollTop(logRef.ScrollHeight()) }
	atEnd := func() bool { return logRef.ScrollTop()+logRef.ClientHeight() >= logRef.ScrollHeight()-4 }
	var stopFeed func()
	rx.WatchSync(ctx, func(t *rx.Track) {
		open := drawer.OpenSignal().Get(t)
		if stopFeed != nil {
			stopFeed()
			stopFeed = nil
		}
		if !open {
			return
		}
		stopFeed = rx.Every(ctx, 1500*time.Millisecond, func() {
			id := nextLog
			nextLog++
			logLines.Append(logLine{id, logTexts[id%len(logTexts)]})
			if !follow.Peek() {
				unread.Update(func(n int) int { return n + 1 })
			}
		})
	})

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

	// ---- Tags: typed, pasted, copied and dragged into order -------------------
	chips := a11y.NewChipList(ctx, a11y.ChipListOptions{Initial: []string{"bench A", "metric", "audit"}, Max: 6})
	draft := rx.New("")
	chipNote := rx.New("Drag a tag to reorder, paste a comma-separated list, or copy them all.")
	dragTag, overTag := rx.New(""), rx.New("")
	moveTag := func(from, to string) {
		if from == "" || from == to {
			return
		}
		cur := append([]string(nil), chips.ChipsSignal().Peek()...)
		fi, ti := slicesIndex(cur, from), slicesIndex(cur, to)
		if fi < 0 || ti < 0 {
			return
		}
		cur = append(cur[:fi], cur[fi+1:]...)
		cur = append(cur[:ti], append([]string{from}, cur[ti:]...)...)
		chips.ChipsSignal().Set(cur)
		chipNote.Set("Moved “" + from + "” before “" + to + "”.")
	}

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
	progNote := rx.New("Not run yet.")
	var stopTest func()
	runTest := func() {
		if stopTest != nil {
			stopTest()
		}
		progNote.Set("Running…")
		prog.ValueSignal().Set(0)
		stopTest = rx.Every(ctx, 60*time.Millisecond, func() {
			if v := prog.ValueSignal().Peek() + 4; v < 100 {
				prog.ValueSignal().Set(v)
			} else {
				prog.ValueSignal().Set(100)
				stopTest()
				notify("Self-test passed", "All 20 points within ±6 µm.")
			}
		})
	}

	drawerPanel := func(context.Context) h.Node {
		return h.Div(drawerRootStyle, h.TestID("log-drawer"),
			h.Div(drawerScrim, drawer.Backdrop()),
			h.Div(drawerStyle, h.ID(drawer.ID()), h.Role("dialog"), h.Aria("modal", "true"), h.Aria("labelledby", drawer.TitleID()), h.TabIndex(-1),
				replay(func(*rx.Track) int { return 0 }, panelSlide, anim.ReplayOnMount()),
				h.OnMount(func(_ context.Context, el *h.ElRef) { el.Focus() }),
				h.OnKeyDown(func(e h.Event) {
					if drawer.HandleKeyDown(e.Key()) {
						e.PreventDefault()
					}
				}),
				h.H2(specTitleStyle, h.ID(drawer.TitleID()), h.T("Instrument log")),
				el("p", mutedStyle, "New lines arrive while this is open. Scroll up to read; the log stops following until you jump back."),
				h.Ul(logListStyle, logScrollStyle, h.TestID("log-scroll"), h.Ref(logRef), h.TabIndex(0), h.Aria("label", "Instrument log lines"),
					h.OnScroll(func(h.Event) {
						end := atEnd()
						follow.Set(end)
						if end {
							unread.Set(0)
							scrollNote.Set("Following the newest line.")
						} else {
							scrollNote.Set("Paused at " + strconv.Itoa(int(logRef.ScrollTop())) + " px.")
						}
					}, h.Throttle(40*time.Millisecond)),
					h.OnScrollEnd(func(h.Event) {
						if !follow.Peek() {
							scrollNote.Set("Paused, scroll settled at " + strconv.Itoa(int(logRef.ScrollTop())) + " px of " + strconv.Itoa(int(logRef.ScrollHeight())) + ".")
						}
					}),
					h.For(logLines, func(_ context.Context, item rx.Read[logLine], _ rx.Read[int]) h.Node {
						l := item.Peek()
						return h.Li(logLineStyle, h.TestID("log-line"),
							h.OnMount(func(context.Context, *h.ElRef) {
								if follow.Peek() {
									toEnd()
								}
							}),
							h.T(strconv.Itoa(l.ID)+"  "+l.Text))
					})),
				h.Div(rowBetweenStyle,
					h.Span(mutedStyle, h.TestID("log-note"), h.Role("status"), text(scrollNote.Get)),
					h.If(func(t *rx.Track) bool { return !follow.Get(t) }, func(context.Context) h.Node {
						return kbtn(ctx, "Jump to latest", kit.Primary, func() { follow.Set(true); unread.Set(0); toEnd() }, withTestID("log-jump"),
							withAttrs(h.Aria("label", "Jump to the latest line"), h.Data("unread", "")))
					})),
				kbtn(ctx, "Close the log", kit.Outline, drawer.Close)))
	}

	toastFlip := siteFlipOpts
	toastTr := toastTrans
	toastFlip.Enter, toastFlip.Exit = &toastTr, &toastTr

	return h.Div(studioGridStyle,
		shortcutOn(visible, "d", func() { dlg.Show() }),
		shortcutOn(visible, "l", func() { drawer.Toggle() }),
		shortcutOn(visible, "t", runTest),
		shortcutOn(visible, "Escape", func() { drawer.Close() }),
		shortcutOn(visible, "?", func() { sheet.Update(func(v bool) bool { return !v }) }),
		h.Div(hintRowFullStyle,
			kbdHint(ctx, "D", "recalibrate dialog"), kbdHint(ctx, "L", "instrument log"), kbdHint(ctx, "T", "run the self-test"), kbdHint(ctx, "?", "all shortcuts"),
			shortcutsButton(ctx, sheet)),
		plate("Dialog and drawer", "a11y.Dialog traps focus, closes on Escape and returns focus to the button. The log drawer is a11y.Drawer state with its own Presence panel, so it leaves as gracefully as it arrives. Its feed follows the newest line until you scroll away.",
			h.Div(rowWrapStyle,
				kbtn(ctx, "Recalibrate DI-12", kit.Primary, func() {}, withShortcut("D"), withAttrs(dlg.Trigger(), h.Ref(dlgTrigger))),
				kbtn(ctx, "Open the instrument log", kit.Outline, func() {}, withShortcut("L"), withAttrs(drawer.Trigger(), h.Ref(logTrigger)))),
			h.Portal("#modal-root", func(context.Context) h.Node {
				return h.Fragment(
					animIf(dlg.IsOpen, dialogTrans, func(context.Context) h.Node {
						return h.Div(scrimStyle, dlg.Backdrop(), h.Div(dialogStyle, dlg.Dialog(),
							h.H2(specTitleStyle, dlg.Title(), h.T("Recalibrate DI-12?")),
							h.P(proseStyle, dlg.Desc(), h.T("The indicator goes out of service for about ten minutes while you zero it and take readings.")),
							h.Div(rowWrapStyle,
								kbtn(ctx, "Start recalibration", kit.Primary, func() { dlg.Close(); notify("Recalibration started", "DI-12 is out of service.") }),
								kbtn(ctx, "Keep it in service", kit.Outline, dlg.Close))))
					}),
					presence(drawer.OpenSignal().Get, dialogTrans, func(context.Context, rx.Read[anim.Phase]) h.Node { return drawerPanel(ctx) }),
					h.Div(toastRegion, toasts.Region(), flipList(toasts.KeyedItems(), toastFlip, func(_ context.Context, item rx.Read[a11y.ToastItem], _ rx.Read[int]) h.Node {
						it := item.Peek()
						return h.Div(toastStyle, toasts.Toast(it), h.TestID("toast"),
							h.Div(colTightStyle, el("strong", strongStyle, it.Title), el("span", softStyle, it.Message)),
							h.Button(tagXStyle, h.Type("button"), h.Aria("label", "Dismiss"), h.Click(func() { toasts.Dismiss(it.ID) }), h.T("×")))
					})),
					shortcutSheet(ctx, sheet, visible, "Accessible widgets", []shortcutEntry{
						{"D", "Open the recalibrate dialog"}, {"L", "Toggle the instrument log"}, {"T", "Run the self-test"},
						{"Escape", "Close a dialog or the log"}, {"?", "Show or hide this sheet"}}),
				)
			}),
		),
		plate("Menu and tooltip", "a11y.Menu supports arrow keys, Home, End and type-ahead. The tooltip is wired with aria-describedby and opens on hover and focus.",
			h.Div(rowWrapStyle,
				h.Div(menuWrap,
					kit.Button(ctx, kit.ButtonOpts{Common: widgetCommon(nil, menu.Trigger()), Variant: kit.Outline, Flat: true, Label: kit.Fn(func(t *rx.Track) string { return "Units: " + unit.Get(t) })}),
					menu.Panel(nil)),
				h.Span(tipWrap,
					h.Button(btnSmallStyle, h.Type("button"), tip.Trigger(), h.On("mouseenter", func(h.Event) { tip.Show() }), h.On("mouseleave", func(h.Event) { tip.Close() }),
						h.On("focus", func(h.Event) { tip.Show() }), h.On("blur", func(h.Event) { tip.Close() }), h.T("What is µm?")),
					presence(tip.IsOpen, toastTrans, func(context.Context, rx.Read[anim.Phase]) h.Node {
						return h.Span(tipStyle, tip.Tooltip(), h.T("A micrometre: one thousandth of a millimetre."))
					}))),
			el("p", mutedStyle, "a11y.ComputeOverlayPosition is the pure placement solver behind overlays. For a tooltip near the top of a 360 px viewport it returns "+
				place.Placement.String()+" at x "+strconv.Itoa(int(place.X))+", y "+strconv.Itoa(int(place.Y))+", flipped "+strconv.FormatBool(place.Flipped)+"."),
		),
		plate("Accordion", "Arrow keys move between headers. Opening and closing animates with anim.Collapse instead of snapping.", h.Div(accNodes...)),
		plate("Stepper", "A linear a11y.Stepper: steps unlock in order and mark themselves complete.",
			h.Div(rowBetweenStyle,
				widgets.Badge(ctx, widgets.BadgeOpts{Common: widgetCommon(steps.ActiveIndexSignal().Get), Tone: widgets.ToneInfo,
					Label: kit.Fn(func(t *rx.Track) string { return "Step " + strconv.Itoa(steps.ActiveIndex(t)+1) + " of 3" })})),
			h.Ol(stepItems...),
			h.Div(stepPanels...),
			h.Div(rowWrapStyle,
				kbtn(ctx, "Back", kit.Outline, func() { steps.Prev() }),
				kbtn(ctx, "Complete step", kit.Primary, func() {
					steps.CompleteCurrent()
					if !steps.Next() {
						notify("Calibration signed off", "All three steps are complete.")
					}
				}))),
		plate("Tags and tree", "Type a tag and press Enter or comma; Backspace removes the last one. Drag a tag to reorder, paste a comma-separated list, or copy them all. The tree supports arrow keys, Home and End.",
			h.Div(chipBoxStyle, h.TestID("tag-box"),
				h.OnCopy(func(e h.Event) {
					if all := chips.ChipsSignal().Peek(); len(all) > 0 && draft.Peek() == "" {
						if copyText(e, strings.Join(all, ", ")) {
							chipNote.Set("Copied " + strconv.Itoa(len(all)) + " tags.")
						}
					}
				}),
				h.ForValues(func(t *rx.Track) []string { return chips.Chips(t) }, func(_ context.Context, c string) h.Node {
					return h.Span(tagStyle, chipDragStyle, h.TestID("tag"), h.Attr("draggable", "true"), h.Data("tag", c),
						h.BindAttr("data-dragging", func(t *rx.Track) string { return strconv.FormatBool(dragTag.Get(t) == c) }),
						h.BindAttr("data-over", func(t *rx.Track) string { return strconv.FormatBool(overTag.Get(t) == c && dragTag.Get(t) != c) }),
						h.OnDragStart(func(e h.Event) { dragTag.Set(c); beginDrag(e, c) }),
						h.OnDragOver(func(e h.Event) { setDropEffect(e, "move"); overTag.Set(c) }, h.Prevent()),
						h.OnDragLeave(func(h.Event) {
							if overTag.Peek() == c {
								overTag.Set("")
							}
						}),
						h.OnDrop(func(h.Event) { moveTag(dragTag.Peek(), c); dragTag.Set(""); overTag.Set("") }, h.Prevent()),
						h.OnDragEnd(func(h.Event) { dragTag.Set(""); overTag.Set("") }),
						h.T(c), h.Button(tagXStyle, h.Type("button"), h.Aria("label", "Remove "+c), h.Click(func() { chips.RemoveValue(c) }), h.T("×")))
				}),
				h.Input(chipInput, h.Type("text"), h.TestID("tag-input"), h.Aria("label", "Add a tag"), h.Attr("placeholder", "Add a tag"), h.BindValue(draft), chips.Input(draft),
					h.OnPaste(func(e h.Event) {
						parts := strings.FieldsFunc(e.DataText(), func(r rune) bool { return r == ',' || r == '\n' || r == ';' })
						if len(parts) < 2 {
							return
						}
						e.PreventDefault()
						added := 0
						for _, p := range parts {
							if chips.Add(strings.TrimSpace(p)) {
								added++
							}
						}
						chipNote.Set("Pasted " + strconv.Itoa(len(parts)) + " tags, added " + strconv.Itoa(added) + ".")
					}))),
			h.P(statusStyle, h.TestID("tag-note"), h.Role("status"), text(chipNote.Get)),
			h.Ul(css.Style(css.Margin(css.Zero), css.Padding(css.Zero)), tree.Tree(), renderTree(treeNodes)),
		),
		plate("Progress and toast", "a11y.ProgressBar exposes aria-valuenow as it fills. Toasts announce politely, slide in, and leave on a shorter exit.",
			h.Div(progTrack, prog.Bar(), css.BindPercent("--p", prog.Percent),
				h.Div(progFill, h.TestID("prog-fill"), h.OnTransitionEnd(func(e h.Event) {
					if e.PropertyName() == "width" {
						if v := int(prog.Percent(rx.Untracked())); v >= 100 {
							progNote.Set("Self-test finished: the bar reached 100%.")
						}
					}
				}))),
			h.Div(rowWrapStyle,
				kbtn(ctx, "Run self-test", kit.Primary, runTest, withShortcut("T")),
				h.Span(tNum, text(func(t *rx.Track) string { return strconv.Itoa(int(prog.Percent(t))) + "%" })),
				h.Span(mutedStyle, h.TestID("prog-note"), text(progNote.Get)))),
	)
}

func slicesIndex(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}
