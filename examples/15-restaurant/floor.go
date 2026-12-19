package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

var (
	statGrid  = sx("display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: var(--s3); margin-bottom: var(--s4)", phone("grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--s2)"))
	statCard  = sx("padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: 2px", card, phone("padding: var(--s2) var(--s3)"))
	statLabel = sx("font-size: 12.5px; font-weight: 600; color: var(--ink-3)")
	statValue = sx("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1.1", phone("font-size: 24px"))
	floorCols = sx("display: grid; grid-template-columns: minmax(0, 1fr) 340px; gap: var(--s4); align-items: start", tablet("grid-template-columns: minmax(0, 1fr)"))
	tabList   = sx("display: inline-flex; background: var(--surface-3); border-radius: var(--r2); padding: 3px; gap: 2px")
	tabBtn    = sx("min-height: 40px; padding: 0 var(--s4); border: 0; border-radius: 8px; background: transparent; color: var(--ink-2); font: inherit; font-weight: 700; cursor: pointer", focusRing,
		ariaSelected("background: var(--surface); color: var(--ink); box-shadow: var(--shadow-1)"))
	// Tiles have a real minimum width, so no label is ever squeezed; large tables
	// take two columns when the grid is wide enough.
	planGrid  = sx("display: grid; grid-template-columns: repeat(auto-fill, minmax(204px, 1fr)); grid-auto-rows: minmax(124px, auto); grid-auto-flow: dense; gap: var(--s3); padding: var(--s3); background: var(--surface-2); border: 1px solid var(--line); border-radius: var(--r3)")
	legend    = sx("display: flex; flex-wrap: wrap; gap: var(--s2) var(--s4); font-size: 12.5px; color: var(--ink-2); font-weight: 600; margin: var(--s3) 0")
	legendKey = sx("display: inline-flex; align-items: center; gap: 6px")
	tileBase  = sx("display: flex; flex-direction: column; gap: 3px; padding: 10px 12px; min-width: 0; text-align: start; border-radius: var(--r2); border: 1px solid var(--line-strong); border-inline-start: 7px solid var(--st); background: color-mix(in srgb, var(--st) 9%, var(--surface)); color: var(--ink); font: inherit; cursor: pointer; overflow: hidden; transition: transform 120ms, box-shadow 120ms",
		hover("box-shadow: var(--shadow-2); transform: translateY(-1px)"), active("transform: none"), focusRing)
	tileName   = sx("white-space: nowrap; font-family: var(--font-display); font-size: 24px; font-weight: 700; line-height: 1")
	tileStatus = sx("white-space: nowrap; display: inline-flex; align-items: center; gap: 5px; font-size: 12.5px; font-weight: 700; color: var(--st)")
	tileMeta   = sx("white-space: nowrap; font-size: 12.5px; color: var(--ink-2); font-weight: 600; display: flex; justify-content: space-between; gap: var(--s2)")
	tileTotal  = sx("font-weight: 800; font-size: 14px")
	tileFree   = sx("border-style: dashed; border-inline-start-style: solid; background: transparent")
	panelHead  = sx("display: flex; align-items: center; gap: var(--s2); padding: var(--s3) var(--s4); border-bottom: 1px solid var(--line); font-weight: 800; font-size: 15px")
	listRow    = sx("display: flex; align-items: center; gap: var(--s2); padding: var(--s3) var(--s4); border-bottom: 1px solid var(--line)")
	listEmpty  = sx("padding: var(--s5) var(--s4); text-align: center; color: var(--ink-3); font-size: 13.5px")
	sideCol    = sx("display: flex; flex-direction: column; gap: var(--s4)")
	partyBadge = sx("display: grid; place-items: center; width: 40px; height: 40px; border-radius: 50%; background: var(--surface-3); font-weight: 800; flex: none")
)

// statusSheets set the --st colour variable for each table status.
var statusSheets = func() [9]cssSheet {
	var out [9]cssSheet
	for i, s := range pos.Statuses {
		out[i] = sx("--st: var(--st-" + s.Key() + ")")
	}
	return out
}()

// floorPage is the home screen: the plan of the restaurant with live table
// status, the waitlist and the reservations.
func floorPage(ctx context.Context, rc *router.Context) h.Node {
	st := useStore(ctx)
	sections := []pos.Section{pos.Dining, pos.Terrace, pos.BarArea}
	initial := 0
	for i, s := range sections {
		if rc.PeekQuery("s") == string(s) {
			initial = i
		}
	}
	tabItems := make([]a11y.TabItem, len(sections))
	for i, s := range sections {
		tabItems[i] = a11y.TabItem{ID: string(s), Label: string(s)}
	}
	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{Items: tabItems, InitialIndex: initial,
		OnChange: func(i int) { rc.SetQuery("s", string(sections[i]), router.WithReplace()) }})

	d := newFloorDialogs(ctx, st)
	tabButtons := make([]h.Item, 0, len(sections)+2)
	panels := make([]h.Item, 0, len(sections))
	tabButtons = append(tabButtons, tabList, tabs.List(), h.BindAttr("aria-label", i18n.BindT(ctx, "floor.sections")))
	for i, sec := range sections {
		i, sec := i, sec
		view := rx.NewDerivedList(ctx, st.Tables, rx.DerivedListOptions[TableView]{Filter: func(t TableView) bool { return t.Section == sec }})
		tabButtons = append(tabButtons, h.Button(tabBtn, h.Type("button"), tabs.Tab(i), h.TestID("section-"+string(sec)), h.Text(i18n.BindT(ctx, "section."+string(sec)))))
		panels = append(panels, h.Div(tabs.Panel(i), planGrid, h.TestID("plan-"+string(sec)),
			h.ForEach(view, func(ctx context.Context, row rx.Read[TableView]) h.Node { return tableTile(ctx, st, d, row) })))
	}

	return h.Div(
		pageHeader(ctx, "floor.title",
			h.Button(btnBase, h.Type("button"), h.TestID("move-open"), icon("move"), tr(ctx, "floor.move"), h.Click(d.openMove)),
			h.Button(btnBase, h.Type("button"), h.TestID("merge-open"), icon("merge"), tr(ctx, "floor.merge"), h.Click(d.openMerge)),
			h.Button(btnPrimary, h.Type("button"), h.TestID("walkin"), icon("plus"), tr(ctx, "floor.walkin"), h.Click(func() { d.openSeat(0, 2, "", 0, 0) }))),
		floorStats(ctx, st),
		h.Div(floorCols,
			h.Div(
				h.Div(rowFlex, sx("flex-wrap: wrap"), h.Div(tabButtons...), h.Div(spacer), floorLegend(ctx)),
				h.Div(sx("height: var(--s3)")),
				h.Fragment(panels...)),
			h.Div(sideCol, waitlistPanel(ctx, st, d), reservationsPanel(ctx, st, d))),
		d.render(ctx),
	)
}

func floorStats(ctx context.Context, st *Store) h.Node {
	occupied := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, tb := range st.Tables.All(t) {
			if tb.Order != 0 {
				n++
			}
		}
		return n
	})
	guests := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, tb := range st.Tables.All(t) {
			n += tb.Covers
		}
		return n
	})
	open := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, tb := range st.Tables.All(t) {
			if tb.Status == pos.BillRequested {
				n++
			}
		}
		return n
	})
	sales := st.MoneyFn(func(t *rx.Track) moneyAmount {
		st.ClosedRev.Get(t)
		var s moneyAmount
		for _, r := range st.W.Closed {
			s += r.Total
		}
		return s
	})
	stat := func(id, key string, val rx.Getter[string]) h.Node {
		return h.Div(statCard, h.TestID(id), h.Div(statLabel, tr(ctx, key)), h.Div(statValue, h.Text(val)))
	}
	itoa := func(m *rx.Memo[int]) rx.Getter[string] {
		return func(t *rx.Track) string { return strconv.Itoa(m.Get(t)) }
	}
	return h.Div(statGrid,
		stat("stat-tables", "floor.stat_tables", func(t *rx.Track) string {
			// The isolate marks keep "13 / 26" in reading order inside right-to-left text.
			return "\u2066" + strconv.Itoa(occupied.Get(t)) + " / " + strconv.Itoa(len(st.Tables.All(t))) + "\u2069"
		}),
		stat("stat-guests", "floor.stat_guests", itoa(guests)),
		stat("stat-bills", "floor.stat_bills", itoa(open)),
		stat("stat-sales", "floor.stat_sales", sales))
}

func floorLegend(ctx context.Context) h.Node {
	items := make([]h.Item, 0, len(pos.Statuses)+1)
	items = append(items, legend, h.Role("list"), h.BindAttr("aria-label", i18n.BindT(ctx, "floor.legend")))
	for _, s := range pos.Statuses {
		items = append(items, h.Span(legendKey, statusSheets[s], h.Role("listitem"),
			h.Span(sx("color: var(--st); display: inline-flex"), icon(statusIcon[s], sx("width: 16px; height: 16px"))),
			h.Text(i18n.BindT(ctx, "status."+s.Key()))))
	}
	return h.Div(items...)
}

// tablePlacement lets large tables span two columns.
func tablePlacement(t pos.Table) cssSheet {
	if t.W >= 3 {
		return sx("grid-column: span 2", css.Media("(max-width: 640px)", css.RawDecl("grid-column", "span 1")))
	}
	return sx("grid-column: span 1")
}

func tableTile(ctx context.Context, st *Store, d *floorDialogs, row rx.Read[TableView]) h.Node {
	first := row.Peek()
	statusOf := func(t *rx.Track) pos.Status { return row.Get(t).Status }
	minutes := func(t *rx.Track) float64 {
		tb := row.Get(t)
		if tb.SeatedAt == 0 {
			return 0
		}
		return float64(max(st.ClockMin.Get(t)-tb.SeatedAt/60, 0))
	}
	bind := func(f func(TableView) bool) rx.Getter[bool] { return func(t *rx.Track) bool { return f(row.Get(t)) } }
	return h.Button(tablePlacement(first.Table), tileBase, h.Type("button"), h.TestID("table-"+first.Name),
		h.Attr("data-section", string(first.Section)),
		h.BindAttr("data-status", func(t *rx.Track) string { return statusOf(t).Key() }),
		h.BindAttr("aria-label", func(t *rx.Track) string { return tileLabel(ctx, t, st, row.Get(t)) }),
		whenStatus(statusOf),
		h.Click(func() { d.tap(row.Peek()) }),
		h.Div(rowFlex, sx("justify-content: space-between; gap: var(--s2)"),
			h.Span(tileName, h.T(first.Name)),
			h.Span(sx("white-space: nowrap; font-size: 12.5px; color: var(--ink-2); font-weight: 700"), h.Aria("hidden", "true"),
				h.TextIf(bind(func(tb TableView) bool { return tb.SeatedAt != 0 }), i18n.BindPlural(ctx, "minutes", minutes)))),
		h.Span(tileStatus, h.Aria("hidden", "true"),
			h.Span(sx("display: inline-flex"), h.Key(statusOf, func(_ context.Context, s pos.Status) h.Node {
				return icon(statusIcon[s], sx("width: 16px; height: 16px"))
			})),
			h.Text(func(t *rx.Track) string { return i18n.BindT(ctx, "status."+statusOf(t).Key())(t) })),
		h.Div(tileMeta, h.Aria("hidden", "true"),
			h.Span(h.Text(func(t *rx.Track) string {
				tb := row.Get(t)
				switch tb.Status {
				case pos.Free:
					return i18n.BindPlural(ctx, "seats", func(*rx.Track) float64 { return float64(tb.Seats) })(t)
				case pos.Reserved:
					return reservedFor(st, tb)
				}
				covers := i18n.BindPlural(ctx, "covers", func(*rx.Track) float64 { return float64(tb.Covers) })(t)
				if tb.Server == "" {
					return covers
				}
				return covers + " · " + st.W.StaffByID(tb.Server).Name
			}))),
		h.If(bind(func(tb TableView) bool { return tb.Order != 0 && tb.Lines > 0 }), func(context.Context) h.Node {
			return h.Div(tileMeta, h.Aria("hidden", "true"),
				h.Span(h.Text(i18n.BindPlural(ctx, "items", func(t *rx.Track) float64 { return float64(row.Get(t).Lines) }))),
				h.Span(tileTotal, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return row.Get(t).Total }))))
		}))
}

func tileLabel(ctx context.Context, t *rx.Track, st *Store, tb TableView) string {
	s := tb.Name + ", " + tt(ctx, t, "status."+tb.Status.Key())
	if tb.Order != 0 {
		s += ", " + tp(ctx, t, "covers", float64(tb.Covers)) + ", " + st.MoneyAt(t, tb.Total)
	}
	return s
}

func reservedFor(st *Store, tb TableView) string {
	for _, r := range st.W.Res {
		if r.ID == tb.Reservation {
			return r.Name
		}
	}
	return ""
}

// ---- waitlist and reservations ----

func waitlistPanel(ctx context.Context, st *Store, d *floorDialogs) h.Node {
	return h.Section(card, h.TestID("waitlist"), h.Aria("labelledby", "wl-h"),
		h.Div(panelHead, icon("list"), h.H2(sx("font-size: 15px; flex: 1"), h.ID("wl-h"), tr(ctx, "wait.title")),
			h.Button(btnSmall, h.Type("button"), h.TestID("wait-add"), icon("plus"), tr(ctx, "action.add"), h.Click(d.openWait))),
		h.If(func(t *rx.Track) bool { return st.Wait.Len(t) == 0 }, func(context.Context) h.Node {
			return h.Div(listEmpty, tr(ctx, "wait.empty"))
		}),
		h.Div(h.Role("list"), anim.ForFLIP(st.Wait, flipOpts, func(ctx context.Context, row rx.Read[pos.WaitEntry], _ rx.Read[int]) h.Node {
			e := row.Peek()
			return h.Div(listRow, h.Role("listitem"),
				h.Span(partyBadge, h.T(strconv.Itoa(e.Size))),
				h.Div(sx("flex: 1; min-width: 0"), h.Div(strong, h.T(e.Name)),
					h.Div(sx("font-size: 12.5px; color: var(--ink-3)"), h.Text(i18n.BindPlural(ctx, "minutes", func(t *rx.Track) float64 {
						return float64(max(st.ClockMin.Get(t)-e.Since/60, 0))
					})))),
				h.Button(btnSmall, h.Type("button"), h.TestID("wait-seat"), h.Click(func() { d.openSeat(0, e.Size, e.Name, e.ID, 0) }), tr(ctx, "floor.seat")),
				h.Button(btnSmall, btnGhost, h.Type("button"), btnIcon, h.BindAttr("aria-label", i18n.BindT(ctx, "action.remove")), icon("x"),
					h.Click(func() { st.Do(func(w *pos.World) error { w.RemoveWait(e.ID); return nil }) })))
		})))
}

func reservationsPanel(ctx context.Context, st *Store, d *floorDialogs) h.Node {
	timeOpts := intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"}
	return h.Section(card, h.TestID("reservations"), h.Aria("labelledby", "rs-h"),
		h.Div(panelHead, icon("clock"), h.H2(sx("font-size: 15px; flex: 1"), h.ID("rs-h"), tr(ctx, "res.title")),
			h.Button(btnSmall, h.Type("button"), h.TestID("res-add"), icon("plus"), tr(ctx, "action.add"), h.Click(d.openRes))),
		h.If(func(t *rx.Track) bool { return st.Res.Len(t) == 0 }, func(context.Context) h.Node {
			return h.Div(listEmpty, tr(ctx, "res.empty"))
		}),
		h.Div(h.Role("list"), anim.ForFLIP(st.Res, flipOpts, func(ctx context.Context, row rx.Read[pos.Reservation], _ rx.Read[int]) h.Node {
			r := row.Peek()
			at := time.Unix(r.At, 0).UTC()
			return h.Div(listRow, h.Role("listitem"),
				h.Span(partyBadge, h.T(strconv.Itoa(r.Size))),
				h.Div(sx("flex: 1; min-width: 0"), h.Div(strong, h.T(r.Name)),
					h.Div(sx("font-size: 12.5px; color: var(--ink-3)"),
						h.Text(i18n.BindDateTime(ctx, func(*rx.Track) time.Time { return at }, timeOpts)),
						h.Text(func(t *rx.Track) string {
							if tb, ok := st.Tables.Get(t, firstHeld(st, r.ID)); ok && tb.Reservation == r.ID {
								return " · " + tb.Name
							}
							return ""
						}))),
				h.Button(btnSmall, h.Type("button"), h.Click(func() { d.openSeat(0, r.Size, r.Name, 0, r.ID) }), tr(ctx, "res.arrived")),
				h.Button(btnSmall, btnGhost, h.Type("button"), btnIcon, h.BindAttr("aria-label", i18n.BindT(ctx, "action.remove")), icon("x"),
					h.Click(func() { st.Do(func(w *pos.World) error { w.CancelReservation(r.ID); return nil }) })))
		})))
}

func firstHeld(st *Store, resID int) int {
	for _, t := range st.W.Tables {
		if t.Reservation == resID {
			return t.ID
		}
	}
	return 0
}
