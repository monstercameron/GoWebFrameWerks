package main

import (
	"context"
	"math"
	"slices"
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
// Studio, sheet 12: the reactive core.
// -----------------------------------------------------------------------------

var (
	studioGridStyle = sx("display: grid; grid-template-columns: repeat(auto-fit, minmax(min(300px, 100%), 1fr)); gap: 1rem")
	tallPlateStyle  = css.Style(css.Media("(min-width: 900px)", decl("grid-row: span 2")...))
	plateTitleStyle = sx("margin: 0; font-family: var(--fw-font-display); font-weight: 600; font-size: 1.25rem; line-height: 1.15")
	fieldLabelStyle = sx("display: flex; flex-direction: column; gap: 0.3rem; font-size: 0.875rem; color: var(--fw-fg-soft)")
	readingRowStyle = sx("display: grid; grid-template-columns: 34px minmax(0, 1fr) auto auto; gap: 0.6rem; align-items: center; padding-block: 0.4rem; border-bottom: 1px solid var(--fw-border); background: var(--fw-surface)")
	statusStyle     = sx("margin: 0; font-size: 0.875rem; color: var(--fw-fg-soft); min-height: 1.4rem")
	bigNumStyle     = sx("font-size: 2.5rem; font-weight: 600; line-height: 1", tNum)
	staleStyle      = sx("opacity: 0.5")
	fadeStyle       = sx("transition: opacity 150ms ease", colTightStyle)
	slotStyle       = sx("padding-block: 0.4rem; border-bottom: 1px solid var(--fw-border)", colTightStyle)
	outBadgeStyle   = sx("background: var(--fw-rose-tint); color: var(--fw-rose-hi)")

	plateFocusStyle = sx("", attr(`[data-focus="true"]`, "border-color: var(--fw-blue); box-shadow: 0 0 0 3px var(--fw-accent-tint)"), motionOK("transition: border-color 140ms ease, box-shadow 160ms ease"))
	rowFocusStyle   = sx("border-radius: 2px; outline: none", css.Focus(decl("box-shadow: inset 0 0 0 2px var(--fw-blue)")...))
	ctxMenuStyle    = sx("position: fixed; left: min(var(--cx, 0px), calc(100vw - 214px)); top: min(var(--cy, 0px), calc(100vh - 190px)); z-index: 65; width: 200px; padding: 0.25rem; display: flex; flex-direction: column; background: var(--fw-bg); border: 1px solid var(--fw-fg); border-radius: 3px; box-shadow: var(--fw-shadow-float)")
	ctxItemStyle    = sx("text-align: start; padding: 0.45rem 0.6rem; border: none; border-radius: 2px; background: none; font: inherit; font-size: 0.875rem; color: var(--fw-fg); cursor: pointer",
		attr(`[data-active="true"]`, "background: var(--fw-fg); color: var(--fw-bg)"), css.Focus(decl("outline: none")...))
	nameStyle = sx("cursor: text; overflow-wrap: anywhere", hover("text-decoration: underline dotted"))
	editStyle = sx("padding: 0.2rem 0.4rem; font-size: 0.875rem", inputDarkStyle)
)

// plate renders one titled instrument plate inside a studio sheet. It takes the
// accent border while focus is inside it (h.OnFocusIn and h.OnFocusOut).
func plate(title, note string, body ...h.Item) h.Node {
	focused := rx.New(false)
	head := []h.Item{surfacePanelStyle, colStackStyle, plateFocusStyle,
		h.BindAttr("data-focus", func(t *rx.Track) string { return strconv.FormatBool(focused.Get(t)) }),
		h.OnFocusIn(func(h.Event) { focused.Set(true) }),
		h.OnFocusOut(func(h.Event) { focused.Set(false) }),
		el("h3", plateTitleStyle, title), el("p", mutedStyle, note)}
	return h.Section(append(head, body...)...)
}

func field(label string, input h.Node) h.Node { return h.Label(fieldLabelStyle, h.T(label), input) }

func button(cls css.Sheet, label string, fn func(), extra ...h.Item) h.Node {
	return h.Button(append([]h.Item{cls, h.Type("button"), h.Click(fn), h.T(label)}, extra...)...)
}

func pressed(sig func(t *rx.Track) bool) h.Item {
	return h.BindAttr("aria-pressed", func(t *rx.Track) string { return strconv.FormatBool(sig(t)) })
}

func text(fn func(t *rx.Track) string) h.Node { return h.Text(fn) }

// Readings reuse the order-book row type (ID, Symbol, Side, Price, Size,
// LatencyUs) so the keyed-list generics are shared with demo 09 instead of
// being instantiated again: Symbol holds the gauge, Price the deviation in µm.
type reading = demoGridRow

var gaugeNames = []string{"Block 10 mm", "Block 25 mm", "Ring 40 mm", "Pin 6 mm", "Block 50 mm", "Ring 12 mm"}

func fmtDev(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	if v > 0 {
		s = "+" + s
	}
	return s + " \u00b5m"
}

var partFamilies = []string{"bearing", "bushing", "collet", "dowel", "flange", "gauge", "gear", "nozzle", "shim", "spindle", "spring", "washer"}

func partName(i int) string {
	return partFamilies[(i*7)%len(partFamilies)] + " " + strconv.Itoa(1000+i*37%9000) + "-" + strconv.Itoa(i%97)
}

func renderDemo12Core(ctx context.Context) h.Node {
	// ---- Readings: command history, FLIP reorders, reconcile ---------------
	readings := rx.NewKeyedList([]reading{
		{ID: 1, Symbol: "Block 10 mm", Price: 2.4}, {ID: 2, Symbol: "Ring 40 mm", Price: -7.5},
		{ID: 3, Symbol: "Pin 6 mm", Price: 0.8}, {ID: 4, Symbol: "Block 25 mm", Price: 9.1},
	}, func(r reading) int { return r.ID })
	nextID, syncs := 5, 0
	status := rx.New("Add a reading, then press Ctrl+Z to undo it.")
	hist := rx.NewCommandHistory(ctx, rx.WithMaxHistory(50))
	visible := h.ActivityVisible(ctx)
	editing := rx.New(0) // the reading whose name is being edited, or 0
	fresh := rx.New(0)   // the reading that was just added, until its flash ends
	cursor := rx.New(0)  // the reading that last had keyboard focus
	target := rx.New(0)  // the reading the context menu acts on
	sheet := rx.New(false)
	listRef, searchRef := &h.ElRef{}, &h.ElRef{}

	run := func(label string, do, undo func()) {
		hist.Execute(rx.Command{Label: label, Do: do, Undo: undo})
		status.Set("Did: " + label + ".")
	}
	undo := func() {
		if label := hist.LastLabel(); hist.Undo() {
			status.Set("Undid: " + label + ".")
		}
	}
	redo := func() {
		if hist.Redo() {
			status.Set("Redid: " + hist.LastLabel() + ".")
		}
	}
	add := func() {
		id := nextID
		nextID++
		r := reading{ID: id, Symbol: gaugeNames[id%len(gaugeNames)], Price: math.Round(math.Sin(float64(id)*2.3)*120) / 10}
		run("add reading "+strconv.Itoa(id), func() { fresh.Set(id); readings.Append(r) }, func() { readings.RemoveKey(r.ID) })
	}
	remove := func(id int) {
		idx := readings.IndexOf(rx.Untracked(), id)
		if idx < 0 {
			return
		}
		v := readings.PeekAll()[idx]
		run("remove reading "+strconv.Itoa(id), func() { readings.RemoveKey(id) }, func() { readings.InsertAt(idx, v) })
	}
	duplicate := func(id int) {
		idx := readings.IndexOf(rx.Untracked(), id)
		if idx < 0 {
			return
		}
		src := readings.PeekAll()[idx]
		nid := nextID
		nextID++
		cp := reading{ID: nid, Symbol: src.Symbol + " (copy)", Price: src.Price}
		run("duplicate reading "+strconv.Itoa(id), func() { fresh.Set(nid); readings.InsertAt(idx+1, cp) }, func() { readings.RemoveKey(nid) })
	}
	nudge := func(id int) {
		run("nudge reading "+strconv.Itoa(id)+" by +0.5 µm",
			func() { readings.UpdateKey(id, func(r *reading) { r.Price = math.Round((r.Price+0.5)*10) / 10 }) },
			func() { readings.UpdateKey(id, func(r *reading) { r.Price = math.Round((r.Price-0.5)*10) / 10 }) })
	}
	rename := func(id int, to string) {
		idx := readings.IndexOf(rx.Untracked(), id)
		to = strings.TrimSpace(to)
		if idx < 0 || to == "" || to == readings.PeekAll()[idx].Symbol {
			return
		}
		from := readings.PeekAll()[idx].Symbol
		run("rename reading "+strconv.Itoa(id), func() { readings.UpdateKey(id, func(r *reading) { r.Symbol = to }) },
			func() { readings.UpdateKey(id, func(r *reading) { r.Symbol = from }) })
	}
	sortBy := func(byDev bool) {
		prev := append([]reading(nil), readings.PeekAll()...)
		next := append([]reading(nil), prev...)
		slices.SortStableFunc(next, func(a, b reading) int {
			if da, db := math.Abs(a.Price), math.Abs(b.Price); byDev && da != db {
				if da > db {
					return -1
				}
				return 1
			}
			return a.ID - b.ID
		})
		label := "sort by number"
		if byDev {
			label = "sort by deviation"
		}
		run(label, func() { readings.SetAll(next) }, func() { readings.SetAll(prev) })
	}
	syncServer := func() {
		syncs++
		cur := readings.PeekAll()
		merged := make([]reading, 0, len(cur)+1)
		for i, r := range cur {
			if i == 0 {
				continue // the server deleted the oldest reading
			}
			if i == 1 {
				r.Price = math.Round((r.Price-1.5)*10) / 10 // and re-measured the next one
			}
			merged = append(merged, r)
		}
		merged = append(merged, reading{ID: 900 + syncs, Symbol: "Ring 20 mm (server)", Price: 3.3})
		st := rx.Reconcile(ctx, readings, merged)
		hist.Clear()
		status.Set("Reconciled with the server: " + strconv.Itoa(st.Unchanged) + " unchanged, " + strconv.Itoa(st.Updated) + " updated, " +
			strconv.Itoa(st.Inserted) + " inserted, " + strconv.Itoa(st.Removed) + " removed. History cleared.")
	}
	guard := func(fn func()) func(h.Event) {
		return func(h.Event) {
			if visible(rx.Untracked()) {
				fn()
			}
		}
	}
	flip := siteFlipOpts
	fade := siteFadeTrans
	flip.Enter, flip.Exit = &fade, &fade

	// ---- Context menu: right click, long press and the menu key -------------
	var cm *a11y.ContextMenu
	focusRow := func(id int) {
		if row := listRef.Find(`[data-row="` + strconv.Itoa(id) + `"]`); row != nil {
			row.Focus()
		}
	}
	menuItems := []a11y.MenuItem{
		{ID: "duplicate", Label: "Duplicate reading"}, {ID: "nudge", Label: "Nudge by +0.5 µm"},
		{ID: "rename", Label: "Rename"}, {ID: "remove", Label: "Remove reading"},
	}
	cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
		Items: menuItems,
		OnSelect: func(_ int, it a11y.MenuItem) {
			id := target.Peek()
			switch it.ID {
			case "duplicate":
				duplicate(id)
			case "nudge":
				nudge(id)
			case "rename":
				editing.Set(id)
			case "remove":
				remove(id)
			}
		},
		OnOpenChange: func(open bool) {
			if !open && editing.Peek() == 0 {
				rx.After(ctx, 0, func() { focusRow(target.Peek()) })
			}
		},
	})
	openMenu := func(id int, x, y float64) {
		target.Set(id)
		cm.ShowAt(x, y)
	}

	// ---- Search: deferred query, transition, loading -------------------------
	query := rx.New("")
	size := rx.New(4000)
	deferred := rx.Deferred(ctx, query.Get, rx.DeferredOptions{MaxDelay: 250 * time.Millisecond})
	pending := rx.TransitionPending(ctx)
	ready := rx.New(false)
	results := rx.NewMemo(ctx, func(t *rx.Track) string {
		q := strings.ToLower(strings.TrimSpace(deferred(t)))
		n, count := size.Get(t), 0
		var top []string
		for i := 0; i < n; i++ {
			if p := partName(i); q == "" || strings.Contains(p, q) {
				count++
				if len(top) < 6 {
					top = append(top, p)
				}
			}
		}
		if count == 0 {
			return "No parts match. Clear the search to see everything."
		}
		return strconv.Itoa(count) + " matches: " + strings.Join(top, ", ")
	})
	settled := rx.New("")
	sizeBtn := func(n int, label string) h.Node {
		return button(toggleBtnStyle, label, func() { rx.Transition(ctx, func() { size.Set(n) }) }, pressed(func(t *rx.Track) bool { return size.Get(t) == n }))
	}

	// ---- Optimistic approvals ------------------------------------------------
	server := rx.New(12)
	approvals := rx.Optimistic(ctx, server.Get, func(c, d int) int { return c + d })
	attempts := 0
	saveMsg := rx.New("")
	saveOpen := rx.New(false)
	saveVer := rx.New(0)
	approve := func() {
		attempts++
		n := attempts
		commit, rollback := approvals.Add(1)
		rx.After(ctx, 900*time.Millisecond, func() {
			if n%3 == 0 {
				rollback()
				saveMsg.Set("The server refused approval " + strconv.Itoa(n) + ", so the count went back. Try again.")
			} else {
				server.Set(server.Peek() + 1)
				commit()
				saveMsg.Set("Approval " + strconv.Itoa(n) + " saved.")
			}
			saveVer.Update(func(v int) int { return v + 1 })
			saveOpen.Set(true)
		})
	}

	// ---- Staged report: h.Reveal ---------------------------------------------
	shown := rx.New(true)
	report := []string{"Summary|900|DI-12 passed 18 of 20 points.", "Measurements|350|Largest deviation +9.1 µm at 25 mm.", "Sign-off|1400|Signed by the bench supervisor."}

	// ---- Keyboard on the readings list ----------------------------------------
	listKeys := func(e h.Event) {
		if e.TargetEditable() || e.CtrlKey() || e.MetaKey() || e.AltKey() {
			return
		}
		rows := listRef.FindAll("[data-row]")
		at := -1
		for i, r := range rows {
			if id, _ := r.DataInt("row"); id == cursor.Peek() {
				at = i
			}
		}
		if at < 0 || len(rows) == 0 {
			return
		}
		id := cursor.Peek()
		switch {
		case e.Key() == "ArrowDown":
			at++
		case e.Key() == "ArrowUp":
			at--
		case e.Key() == "Home":
			at = 0
		case e.Key() == "End":
			at = len(rows) - 1
		case e.Key() == "Delete" || e.Key() == "Backspace":
			remove(id)
			if len(rows) > 1 {
				next := rows[max(0, at-1)]
				if at == 0 {
					next = rows[1]
				}
				next.Focus()
			}
			e.PreventDefault()
			return
		case e.Key() == "Enter" || e.Key() == "F2":
			editing.Set(id)
			e.PreventDefault()
			return
		case e.Key() == "ContextMenu" || (e.Key() == "F10" && e.ShiftKey()):
			rc := rows[at].BoundingRect()
			openMenu(id, rc.Left+28, rc.Bottom-6)
			e.PreventDefault()
			return
		default:
			return
		}
		rows[max(0, min(len(rows)-1, at))].Focus()
		e.PreventDefault()
	}

	readingRow := func(rowCtx context.Context, item rx.Read[reading], _ rx.Read[int]) h.Node {
		id := item.Peek().ID
		r := func(t *rx.Track) reading { return item.Get(t) }
		out := func(t *rx.Track) bool { return math.Abs(r(t).Price) > 6 }
		commit := func(draft string) {
			if editing.Peek() == id {
				editing.Set(0)
				rename(id, draft)
				focusRow(id)
			}
		}
		badgeCommon := widgetCommon(func(t *rx.Track) int { return int(math.Round(r(t).Price * 10)) }, css.When(out, outBadgeStyle))
		return h.Div(readingRowStyle, rowFocusStyle, h.TestID("reading-row"), h.TabIndex(0), h.Role("listitem"),
			h.Attr("data-row", strconv.Itoa(id)),
			h.BindAttr("data-fresh", func(t *rx.Track) string { return strconv.FormatBool(fresh.Get(t) == id) }),
			h.OnAnimationEnd(func(e h.Event) {
				if e.AnimationName() == "fw-flash" && fresh.Peek() == id {
					fresh.Set(0)
				}
			}),
			h.OnRightClick(func(e h.Event) { openMenu(id, e.ClientX(), e.ClientY()) }),
			h.LongPress(550*time.Millisecond, func(e h.Event) { openMenu(id, e.ClientX(), e.ClientY()) }, nil),
			h.Span(tNum, text(func(t *rx.Track) string { return strconv.Itoa(r(t).ID) })),
			h.If(func(t *rx.Track) bool { return editing.Get(t) != id }, func(context.Context) h.Node {
				return h.Span(nameStyle, h.TestID("reading-name"), h.Attr("title", "Double-click to rename"),
					h.OnDblClick(func(h.Event) { editing.Set(id) }),
					text(func(t *rx.Track) string { return r(t).Symbol }))
			}),
			h.If(func(t *rx.Track) bool { return editing.Get(t) == id }, func(context.Context) h.Node {
				draft := rx.New(item.Peek().Symbol)
				return h.Input(editStyle, h.TestID("reading-edit"), h.Type("text"), h.Aria("label", "Rename reading "+strconv.Itoa(id)), h.BindValue(draft),
					h.OnMount(func(_ context.Context, el *h.ElRef) { el.Focus(); el.Select() }),
					h.OnKeyDown(func(e h.Event) {
						switch e.Key() {
						case "Enter":
							commit(draft.Peek())
						case "Escape":
							editing.Set(0)
							focusRow(id)
						}
					}),
					h.OnFocusOut(func(h.Event) { commit(draft.Peek()) }))
			}),
			widgets.Badge(rowCtx, widgets.BadgeOpts{Common: badgeCommon, Label: kit.Fn(func(t *rx.Track) string { return fmtDev(r(t).Price) }), Tone: widgets.ToneSuccess}),
			button(btnDangerStyle, "Remove", func() { remove(id) }),
		)
	}

	menuNodes := []h.Item{ctxMenuStyle, cm.List(), h.TestID("ctx-menu"), h.Aria("label", "Reading actions"),
		css.BindPx("--cx", func(t *rx.Track) float64 { return cm.Position(t).X }),
		css.BindPx("--cy", func(t *rx.Track) float64 { return cm.Position(t).Y }),
		// The menu is not a place for the browser's own menu.
		h.OnContextMenu(func(e h.Event) { e.PreventDefault() })}
	for i, it := range menuItems {
		menuNodes = append(menuNodes, h.Button(ctxItemStyle, h.Type("button"), cm.Item(i), h.T(it.Label)))
	}

	return h.Div(studioGridStyle,
		h.Shortcut("Mod+Z", guard(undo)),
		h.Shortcut("Mod+Shift+Z", guard(redo)),
		shortcutOn(visible, "n", add),
		shortcutOn(visible, "/", func() { searchRef.Focus() }),
		shortcutOn(visible, "?", func() { sheet.Update(func(v bool) bool { return !v }) }),
		h.OnMount(func(mctx context.Context, _ *h.ElRef) {
			rx.After(mctx, 700*time.Millisecond, func() { ready.Set(true) })
		}),
		h.Div(hintRowFullStyle,
			kbdHint(ctx, "N", "add a reading"), kbdHint(ctx, "Ctrl+Z", "undo"), kbdHint(ctx, "/", "search the parts"), kbdHint(ctx, "?", "all shortcuts"),
			shortcutsButton(ctx, sheet)),
		plate("Readings with undo", "Adding, renaming, nudging and removing are rx.CommandHistory commands, so Ctrl+Z steps through them. Sorting reorders the keyed list and FLIP glides each row. Right-click or press and hold a row for its menu, double-click a name to edit it, and use the arrow keys to move between rows.",
			h.Div(rowWrapStyle,
				kbtn(ctx, "Add reading", kit.Primary, add, withShortcut("N"), withTestID("demo12-add")),
				kbtn(ctx, "Undo", kit.Outline, undo, withDisabled(rx.Not(hist.CanUndo))),
				kbtn(ctx, "Redo", kit.Outline, redo, withDisabled(rx.Not(hist.CanRedo)))),
			h.Div(rowWrapStyle,
				kbtn(ctx, "Sort by deviation", kit.Outline, func() { sortBy(true) }),
				kbtn(ctx, "Sort by number", kit.Outline, func() { sortBy(false) }),
				kbtn(ctx, "Sync with server", kit.Outline, syncServer)),
			h.Div(ruleTop, h.Ref(listRef), h.Role("list"), h.Aria("label", "Readings"),
				h.Delegate("focusin", "[data-row]", func(e h.Event) {
					if id, ok := e.DataInt("row"); ok {
						cursor.Set(id)
					}
				}),
				h.OnKeyDown(listKeys),
				h.OnContextMenu(func(e h.Event) {
					// Only the empty part of the list: a row has already opened its own menu.
					if e.DefaultPrevented() {
						return
					}
					status.Set("Right-click a reading to open its menu.")
				}),
				flipList(readings, flip, readingRow)),
			h.P(statusStyle, h.Role("status"), text(status.Get)),
			el("p", mutedStyle, "Sync runs rx.Reconcile against a server copy that dropped the oldest reading, re-measured the next and added one. Rows that didn't change keep their DOM nodes."),
		),
		plate("Search 4,000 parts", "The input updates on every keystroke. Results read an rx.Deferred copy of the query and trail behind instead of blocking typing. The size switch runs in rx.Transition.",
			field("Search parts", h.Input(inputDarkStyle, h.Ref(searchRef), h.TestID("demo12-search"), h.Type("search"), h.Aria("label", "Search parts"), h.Attr("placeholder", "Press / then try spindle or 42"), h.BindValueWith(query),
				h.OnKeyDown(func(e h.Event) {
					if e.Key() == "Escape" {
						query.Set("")
						searchRef.Blur()
					}
				}))),
			h.Div(rowWrapStyle, sizeBtn(4000, "4,000 parts"), sizeBtn(400, "400 parts"),
				h.Span(mutedStyle, text(func(t *rx.Track) string {
					if pending(t) {
						return "Update pending"
					}
					return "Up to date"
				}))),
			h.Loading(rx.Not(ready.Get), el("p", mutedStyle, "Loading the parts catalogue…"), func(context.Context) h.Node {
				return h.P(statusStyle, fadeStyle, css.When(func(t *rx.Track) bool { return query.Get(t) != deferred(t) }, staleStyle),
					h.OnTransitionEnd(func(e h.Event) {
						if e.PropertyName() == "opacity" {
							settled.Set(strings.TrimSpace(query.Peek()))
						}
					}),
					text(results.Get))
			}),
			h.Span(mutedStyle, h.TestID("demo12-settled"), text(func(t *rx.Track) string {
				if q := settled.Get(t); q != "" {
					return "Last settled on “" + q + "”."
				}
				return "Esc clears the search."
			})),
		),
		plate("Optimistic approval", "rx.Optimistic shows the new count at once. The simulated server refuses every third request, and that approval rolls back by itself.",
			h.Div(rowWrapStyle,
				h.Span(bigNumStyle, h.TestID("demo12-approvals"), replay(approvals.Get, pulseTrans), h.TextInt(approvals.Get)),
				h.Span(softStyle, text(func(t *rx.Track) string {
					return strconv.Itoa(server.Get(t)) + " saved, " + strconv.Itoa(approvals.PendingCount(t)) + " waiting for the server"
				}))),
			h.Div(kbtn(ctx, "Approve batch", kit.Primary, approve)),
			widgets.Alert(ctx, widgets.AlertOpts{
				Common: kit.Common{Motion: kit.Motion{Preset: kit.MotionDrop, Speed: kit.MotionFast, Replay: saveVer.Get}},
				Tone:   widgets.ToneInfo, Text: kit.Fn(saveMsg.Get), Live: true, Dismissible: true, Open: saveOpen,
			}),
		),
		plate("Staged report", "Three sections arrive at different speeds. h.Reveal shows them strictly in order, so nothing jumps when a later section lands first.",
			h.Div(kbtn(ctx, "Load the report again", kit.Outline, func() {
				shown.Set(false)
				rx.After(ctx, 40*time.Millisecond, func() { shown.Set(true) })
			})),
			h.If(shown.Get, func(kctx context.Context) h.Node {
				slots := make([]h.RevealSlot, len(report))
				for i, line := range report {
					f := splitBar(line)
					done := rx.New(false)
					ms, _ := strconv.Atoi(f[1])
					rx.After(kctx, time.Duration(ms)*time.Millisecond, func() { done.Set(true) })
					body := h.Div(slotStyle, el("strong", strongStyle, f[0]), el("span", softStyle, f[2]+" Arrived after "+f[1]+" ms."))
					slots[i] = h.RevealSlot{Ready: done.Get, Fallback: el("p", mutedStyle, "Waiting for "+f[0]+"…"),
						Render: func(context.Context) h.Node { return body }}
				}
				return h.Div(ruleTop, h.Reveal(h.RevealForwards, slots...))
			}),
		),
		presence(cm.Menu().OpenSignal().Get, toastTrans, func(context.Context, rx.Read[anim.Phase]) h.Node { return h.Div(menuNodes...) }),
		shortcutSheet(ctx, sheet, visible, "Reactive core", []shortcutEntry{
			{"N", "Add a reading"}, {"Ctrl+Z", "Undo"}, {"Ctrl+Shift+Z", "Redo"}, {"/", "Focus the parts search"},
			{"ArrowDown", "Next reading"}, {"ArrowUp", "Previous reading"}, {"Enter", "Rename the reading"}, {"Delete", "Remove the reading"},
			{"Shift+F10", "Open the reading menu"}, {"?", "Show or hide this sheet"}}),
	)
}
