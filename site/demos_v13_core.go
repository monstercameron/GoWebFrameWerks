package main

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// -----------------------------------------------------------------------------
// 1.3.0 studio, sheet 12: the reactive core.
// -----------------------------------------------------------------------------

var (
	studioGridStyle = sx("display: grid; grid-template-columns: repeat(auto-fit, minmax(min(300px, 100%), 1fr)); gap: 1rem")
	tallPlateStyle  = css.Style(css.Media("(min-width: 900px)", decl("grid-row: span 2")...))
	plateTitleStyle = sx("margin: 0; font-family: var(--fw-font-display); font-weight: 600; font-size: 1.25rem; line-height: 1.15")
	fieldLabelStyle = sx("display: flex; flex-direction: column; gap: 0.3rem; font-size: 0.875rem; color: var(--fw-fg-soft)")
	readingRowStyle = sx("display: grid; grid-template-columns: 34px minmax(0, 1fr) auto auto; gap: 0.6rem; align-items: center; padding-block: 0.4rem; border-bottom: 1px solid var(--fw-border); background: var(--fw-surface)")
	statusStyle     = sx("margin: 0; font-size: 0.875rem; color: var(--fw-fg-soft); min-height: 1.4rem")
	bigNumStyle     = sx("font-size: 2.5rem; font-weight: 600; line-height: 1", tNum)
	countStyle      = sx("font-size: 1.5rem; font-weight: 600", tNum)
	staleStyle      = sx("opacity: 0.5")
	fadeStyle       = sx("transition: opacity 150ms ease", colTightStyle)
	slotStyle       = sx("padding-block: 0.4rem; border-bottom: 1px solid var(--fw-border)", colTightStyle)
	outBadgeStyle   = sx("background: var(--fw-rose-tint); color: var(--fw-rose-hi)")
)

// plate renders one titled instrument plate inside a studio sheet.
func plate(title, note string, body ...h.Item) h.Node {
	return h.Section(append([]h.Item{surfacePanelStyle, colStackStyle, el("h3", plateTitleStyle, title), el("p", mutedStyle, note)}, body...)...)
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
		run("add reading "+strconv.Itoa(id), func() { readings.Append(r) }, func() { readings.RemoveKey(r.ID) })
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
		fresh := make([]reading, 0, len(cur)+1)
		for i, r := range cur {
			if i == 0 {
				continue // the server deleted the oldest reading
			}
			if i == 1 {
				r.Price = math.Round((r.Price-1.5)*10) / 10 // and re-measured the next one
			}
			fresh = append(fresh, r)
		}
		fresh = append(fresh, reading{ID: 900 + syncs, Symbol: "Ring 20 mm (server)", Price: 3.3})
		st := rx.Reconcile(ctx, readings, fresh)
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
	sizeBtn := func(n int, label string) h.Node {
		return button(toggleBtnStyle, label, func() { rx.Transition(ctx, func() { size.Set(n) }) }, pressed(func(t *rx.Track) bool { return size.Get(t) == n }))
	}

	// ---- Optimistic approvals ------------------------------------------------
	server := rx.New(12)
	approvals := rx.Optimistic(ctx, server.Get, func(c, d int) int { return c + d })
	attempts := 0
	saveMsg := rx.New("")
	approve := func() {
		attempts++
		n := attempts
		commit, rollback := approvals.Add(1)
		rx.After(ctx, 900*time.Millisecond, func() {
			if n%3 == 0 {
				rollback()
				saveMsg.Set("The server refused approval " + strconv.Itoa(n) + ", so the count went back. Try again.")
				return
			}
			server.Set(server.Peek() + 1)
			commit()
			saveMsg.Set("Approval " + strconv.Itoa(n) + " saved.")
		})
	}

	// ---- Staged report: h.Reveal ---------------------------------------------
	shown := rx.New(true)
	report := []string{"Summary|900|DI-12 passed 18 of 20 points.", "Measurements|350|Largest deviation +9.1 \u00b5m at 25 mm.", "Sign-off|1400|Signed by the bench supervisor."}

	return h.Div(studioGridStyle,
		h.Shortcut("Mod+Z", guard(undo)),
		h.Shortcut("Mod+Shift+Z", guard(redo)),
		h.OnMount(func(mctx context.Context, _ *h.ElRef) {
			rx.After(mctx, 700*time.Millisecond, func() { ready.Set(true) })
		}),
		plate("Readings with undo", "Adding, removing and sorting are rx.CommandHistory commands, so Ctrl+Z and Ctrl+Shift+Z step through them. Sorting reorders the keyed list and FLIP glides each row to its new place.",
			h.Div(rowWrapStyle,
				button(btnPrimarySmallStyle, "Add reading", add, h.TestID("demo12-add")),
				button(btnSmallStyle, "Undo", undo, h.DisabledIf(rx.Not(hist.CanUndo))),
				button(btnSmallStyle, "Redo", redo, h.DisabledIf(rx.Not(hist.CanRedo)))),
			h.Div(rowWrapStyle,
				button(btnSmallStyle, "Sort by deviation", func() { sortBy(true) }),
				button(btnSmallStyle, "Sort by number", func() { sortBy(false) }),
				button(btnSmallStyle, "Sync with server", syncServer)),
			h.Div(ruleTop, flipList(readings, flip, func(_ context.Context, item rx.Read[reading], _ rx.Read[int]) h.Node {
				r := func(t *rx.Track) reading { return item.Get(t) }
				return h.Div(readingRowStyle,
					h.Span(tNum, text(func(t *rx.Track) string { return strconv.Itoa(r(t).ID) })),
					h.Span(text(func(t *rx.Track) string { return r(t).Symbol })),
					h.Span(badgeEmeraldStyle, css.When(func(t *rx.Track) bool { return math.Abs(r(t).Price) > 6 }, outBadgeStyle),
						text(func(t *rx.Track) string { return fmtDev(r(t).Price) })),
					button(btnDangerStyle, "Remove", func() {
						v := item.Peek()
						idx := readings.IndexOf(rx.Untracked(), v.ID)
						run("remove reading "+strconv.Itoa(v.ID), func() { readings.RemoveKey(v.ID) }, func() { readings.InsertAt(idx, v) })
					}),
				)
			})),
			h.P(statusStyle, h.Role("status"), text(status.Get)),
			el("p", mutedStyle, "Sync runs rx.Reconcile against a server copy that dropped the oldest reading, re-measured the next and added one. Rows that didn't change keep their DOM nodes."),
		),
		plate("Search 4,000 parts", "The input updates on every keystroke. Results read an rx.Deferred copy of the query and trail behind instead of blocking typing. The size switch runs in rx.Transition.",
			field("Search parts", h.Input(inputDarkStyle, h.Type("search"), h.Aria("label", "Search parts"), h.Attr("placeholder", "Try spindle or 42"), h.BindValueWith(query))),
			h.Div(rowWrapStyle, sizeBtn(4000, "4,000 parts"), sizeBtn(400, "400 parts"),
				h.Span(mutedStyle, text(func(t *rx.Track) string {
					if pending(t) {
						return "Update pending"
					}
					return "Up to date"
				}))),
			h.Loading(rx.Not(ready.Get), el("p", mutedStyle, "Loading the parts catalogue\u2026"), func(context.Context) h.Node {
				return h.P(statusStyle, fadeStyle, css.When(func(t *rx.Track) bool { return query.Get(t) != deferred(t) }, staleStyle), text(results.Get))
			}),
		),
		plate("Optimistic approval", "rx.Optimistic shows the new count at once. The simulated server refuses every third request, and that approval rolls back by itself.",
			h.Div(rowWrapStyle,
				h.Span(bigNumStyle, h.TestID("demo12-approvals"), h.TextInt(approvals.Get)),
				h.Span(softStyle, text(func(t *rx.Track) string {
					return strconv.Itoa(server.Get(t)) + " saved, " + strconv.Itoa(approvals.PendingCount(t)) + " waiting for the server"
				}))),
			h.Div(button(btnPrimaryStyle, "Approve batch", approve)),
			animIf(func(t *rx.Track) bool { return saveMsg.Get(t) != "" }, siteBannerTrans, func(context.Context) h.Node {
				return h.P(bannerInfoStyle, h.Role("status"), text(saveMsg.Get))
			}),
		),
		plate("Staged report", "Three sections arrive at different speeds. h.Reveal shows them strictly in order, so nothing jumps when a later section lands first.",
			h.Div(button(btnSecondaryStyle, "Load the report again", func() {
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
					slots[i] = h.RevealSlot{Ready: done.Get, Fallback: el("p", mutedStyle, "Waiting for "+f[0]+"\u2026"),
						Render: func(context.Context) h.Node { return body }}
				}
				return h.Div(ruleTop, h.Reveal(h.RevealForwards, slots...))
			}),
		),
	)
}
