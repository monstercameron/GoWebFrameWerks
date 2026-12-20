package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

var (
	statsWrap = css.Style(css.Decls("margin-bottom: var(--s4)"))
	floorCols = css.Style(css.Decls("display: grid; grid-template-columns: minmax(0, 1fr) 340px; gap: var(--s4); align-items: start"), css.Media(tabletQuery, css.Decls("grid-template-columns: minmax(0, 1fr)")))
	// Tiles have a real minimum width, so no label is ever squeezed; large tables
	// take two columns when the grid is wide enough.
	planGrid    = css.Style(css.Decls("display: grid; grid-template-columns: repeat(auto-fill, minmax(244px, 1fr)); grid-auto-rows: minmax(124px, auto); grid-auto-flow: dense; gap: var(--s3); padding: var(--s3); background: var(--surface-2); border: 1px solid var(--line); border-radius: var(--r3)"))
	legend      = css.Style(css.Decls("display: flex; flex-wrap: wrap; gap: var(--s2) var(--s4); font-size: 12.5px; color: var(--ink-2); font-weight: 600; margin: var(--s3) 0"))
	legendKey   = css.Style(css.Decls("display: inline-flex; align-items: center; gap: 6px"))
	tileBase    = css.Style(liftOnHover, css.Decls("display: grid; grid-template-columns: minmax(0, 1fr) 64px; align-content: center; gap: 3px 8px; padding: 10px 12px; min-width: 0; text-align: start; border-radius: var(--r2); border: 1px solid var(--line-strong); border-inline-start: 7px solid var(--st); background: color-mix(in srgb, var(--st) 9%, var(--surface)); color: var(--ink); font: inherit; cursor: pointer; overflow: visible; transition: transform 140ms cubic-bezier(0.2, 0, 0, 1), box-shadow 140ms ease-out, background-color 240ms ease-out, border-color 240ms ease-out"), css.Media(reducedQuery, css.Decls("transition: none")), focusRing)
	tileCol     = css.Style(css.Decls("grid-column: 1; min-width: 0"))
	tileName    = css.Style(css.Decls("white-space: nowrap; font-family: var(--font-display); font-size: 24px; font-weight: 700; line-height: 1"))
	tileStatus  = css.Style(css.Decls("white-space: nowrap; display: inline-flex; align-items: center; gap: 5px; font-size: 12.5px; font-weight: 700; color: var(--st)"))
	tileMeta    = css.Style(css.Decls("white-space: nowrap; font-size: 12.5px; color: var(--ink-2); font-weight: 600; display: flex; justify-content: space-between; gap: var(--s2)"))
	tileTotal   = css.Style(css.Decls("font-weight: 800; font-size: 14px"))
	listRow     = css.Style(tintOnHover, css.Decls("display: flex; align-items: center; gap: var(--s2); padding: var(--s3) var(--s4); border-bottom: 1px solid var(--line)"), css.Hover(css.Decls("background: var(--surface-2)")))
	listEmpty   = css.Style(css.Decls("padding: var(--s5) var(--s4); text-align: center; color: var(--ink-3); font-size: 13.5px"))
	placeWide   = css.Style(css.Decls("grid-column: span 2"), css.Media("(max-width: 640px)", css.Decls("grid-column: span 1")))
	placeNarrow = css.Style(css.Decls("grid-column: span 1"))
	legendRow   = css.Style(css.Decls("display: flex; flex-wrap: wrap; align-items: center; margin: 0 0 var(--s2)"))
	listGrow    = css.Style(css.Decls("flex: 1; min-width: 0"))
	listNote    = css.Style(css.Decls("font-size: 12.5px; color: var(--ink-3)"))
	sideCol     = css.Style(css.Decls("display: flex; flex-direction: column; gap: var(--s4)"))
	partyBadge  = css.Style(css.Decls("display: grid; place-items: center; width: 40px; height: 40px; border-radius: 50%; background: var(--surface-3); font-weight: 800; flex: none"))
)

// statusSheets set the --st colour variable for each table status.
var statusSheets = func() [9]cssSheet {
	var out [9]cssSheet
	for i, s := range pos.Statuses {
		out[i] = css.Style(css.Decls("--st: var(--st-" + s.Key() + ")"))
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
	d := newFloorDialogs(ctx, st)
	fx := newFloorFX(ctx, st, d)
	// "n" and the context menus ask for a walk-in through the store, so the
	// request survives the trip from another screen to the floor.
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		if st.Intent.Get(t) == "walkin" {
			st.Intent.Set("")
			d.openSeat(0, 2, "", 0, 0)
		}
	})
	section := rx.New(string(sections[initial]))
	tabs := make([]widgets.Tab, 0, len(sections))
	for _, sec := range sections {
		sec := sec
		firstID := 0
		for _, tb := range st.Tables.All(rx.Untracked()) {
			if tb.Section == sec {
				firstID = tb.ID
				break
			}
		}
		view := rx.NewDerivedList(ctx, st.Tables, rx.DerivedListOptions[TableView]{Filter: func(t TableView) bool { return t.Section == sec }})
		tabs = append(tabs, widgets.Tab{ID: string(sec), Label: msg("section." + string(sec)), Attrs: testID("section-" + string(sec)),
			Body: func(context.Context) h.Node {
				return h.Div(planGrid, appear, h.TestID("plan-"+string(sec)), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "floor.plan_label")), fx.gridKeys(),
					h.ForEach(view, func(ctx context.Context, row rx.Read[TableView]) h.Node {
						return tableTile(ctx, st, d, fx, firstID, row)
					}))
			}})
	}
	return h.Div(
		pageHeader(ctx, "floor.title",
			button(ctx, "move-open", kit.Secondary, msg("floor.move"), "move", d.openMove),
			button(ctx, "merge-open", kit.Secondary, msg("floor.merge"), "merge", d.openMerge),
			button(ctx, "walkin", kit.Primary, msg("floor.walkin"), "plus", func() { d.openSeat(0, 2, "", 0, 0) })),
		floorStats(ctx, st),
		h.Div(floorCols,
			h.Div(h.ID(fx.menu.TriggerID()), fx.panelAttrs("plan"),
				h.Div(legendRow, floorLegend(ctx)),
				widgets.Tabs(ctx, widgets.TabsOpts{Common: kit.Common{Motion: stillMotion}, Label: msg("floor.sections"), Tabs: tabs, Value: section,
					OnChange: func(id string) { fx.cur.Set(0); rc.SetQuery("s", id, router.WithReplace()) }})),
			h.Div(sideCol, waitlistPanel(ctx, st, d, fx), reservationsPanel(ctx, st, d, fx))),
		d.render(ctx), fx.renderMenu(ctx),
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
	tweenOcc, tweenGuests, tweenBills := countTween(ctx, occupied.Get), countTween(ctx, guests.Get), countTween(ctx, open.Get)
	sales := st.countingMoney(ctx, func(t *rx.Track) moneyAmount {
		st.ClosedRev.Get(t)
		var s moneyAmount
		for _, r := range st.W.Closed {
			s += r.Total
		}
		return s
	})
	stat := func(id, key string, val rx.Getter[string]) widgets.StatItem {
		return widgets.StatItem{Label: msg(key), Value: live(val), Attrs: testID(id)}
	}
	itoa := func(m rx.Getter[int]) rx.Getter[string] { return rx.View(m, strconv.Itoa) }
	return h.Div(statsWrap, widgets.StatGrid(ctx, widgets.StatGridOpts{Label: msg("floor.title"), Items: []widgets.StatItem{
		stat("stat-tables", "floor.stat_tables", func(t *rx.Track) string {
			// The isolate marks keep "13 / 26" in reading order inside right-to-left text.
			return "\u2066" + strconv.Itoa(tweenOcc(t)) + " / " + strconv.Itoa(len(st.Tables.All(t))) + "\u2069"
		}),
		stat("stat-guests", "floor.stat_guests", itoa(tweenGuests)),
		stat("stat-bills", "floor.stat_bills", itoa(tweenBills)),
		stat("stat-sales", "floor.stat_sales", sales)}}))
}

func floorLegend(ctx context.Context) h.Node {
	items := make([]h.Item, 0, len(pos.Statuses)+1)
	items = append(items, legend, h.Role("list"), h.BindAttr("aria-label", i18n.BindT(ctx, "floor.legend")))
	for _, s := range pos.Statuses {
		items = append(items, h.Span(legendKey, statusSheets[s], h.Role("listitem"),
			h.Span(statusGlyph, icon(statusIcon[s], icon16)),
			h.Text(i18n.BindT(ctx, "status."+s.Key()))))
	}
	return h.Div(items...)
}

// tablePlacement lets large tables span two columns.
func tablePlacement(t pos.Table) cssSheet {
	if t.W >= 3 {
		return placeWide
	}
	return placeNarrow
}

func tableTile(ctx context.Context, st *Store, d *floorDialogs, fx *floorFX, firstID int, row rx.Read[TableView]) h.Node {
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
	seatsOf := func(t *rx.Track) int { return row.Get(t).Seats }
	coversOf := func(t *rx.Track) int { return row.Get(t).Covers }
	return h.Button(tablePlacement(first.Table), tileBase, h.Type("button"), h.TestID("table-"+first.Name),
		anim.Replay(statusOf, pulseStatus),
		h.Span(tableArtSlot, h.Aria("hidden", "true"), h.Key(seatsOf, func(_ context.Context, seats int) h.Node { return tableArt(first.Shape, seats, coversOf) })),
		h.Attr("data-section", string(first.Section)),
		h.BindAttr("data-status", func(t *rx.Track) string { return statusOf(t).Key() }),
		h.BindAttr("aria-label", func(t *rx.Track) string { return tileLabel(ctx, t, st, row.Get(t)) }),
		whenStatus(statusOf),
		fx.tileItems(row, firstID),
		h.Div(rowFlex, spreadGapRow, tileCol,
			h.Span(tileName, h.T(first.Name)),
			h.Span(elapsedLabel, h.Aria("hidden", "true"),
				h.TextIf(bind(func(tb TableView) bool { return tb.SeatedAt != 0 }), i18n.BindPlural(ctx, "minutes", minutes)))),
		h.Span(tileStatus, tileCol, h.Aria("hidden", "true"),
			h.Span(inlineBox, h.Key(statusOf, func(_ context.Context, s pos.Status) h.Node {
				return icon(statusIcon[s], icon16)
			})),
			h.Text(func(t *rx.Track) string { return i18n.BindT(ctx, "status."+statusOf(t).Key())(t) })),
		h.Div(tileMeta, tileCol, h.Aria("hidden", "true"),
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
			return h.Div(tileMeta, tileCol, h.Aria("hidden", "true"),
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

func waitlistPanel(ctx context.Context, st *Store, d *floorDialogs, fx *floorFX) h.Node {
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: append(testID("waitlist"), fx.panelAttrs("waitlist"))}, Title: msg("wait.title"), HeadingLevel: 2,
		HeaderActions: []widgets.Action{{ID: "wait-add", Label: msg("action.add"), Variant: kit.Secondary, Leading: glyph("plus"), Keep: true, Attrs: testID("wait-add"), OnClick: d.openWait}},
		Body: func(ctx context.Context) h.Node {
			return h.Div(
				anim.If(rx.Eq(st.Wait.Len, 0), fadeTrans, func(context.Context) h.Node { return h.Div(listEmpty, tr(ctx, "wait.empty")) }),
				h.Div(h.Role("list"), anim.ForFLIP(st.Wait, flipOpts, func(ctx context.Context, row rx.Read[pos.WaitEntry], _ rx.Read[int]) h.Node {
					e := row.Peek()
					drag, grip := fx.waitRow(ctx, e)
					return h.Div(listRow, appear, h.Role("listitem"), h.TestID("wait-row-"+strconv.Itoa(e.ID)), drag,
						grip(partyBadge, h.T(strconv.Itoa(e.Size))),
						h.Div(listGrow, h.Div(strong, h.T(e.Name)),
							h.Div(listNote, h.Text(i18n.BindPlural(ctx, "minutes", func(t *rx.Track) float64 {
								return float64(max(st.ClockMin.Get(t)-e.Since/60, 0))
							})))),
						kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("wait-seat")}, Label: msg("floor.seat"), Variant: kit.Secondary,
							OnClick: func() { d.openSeat(0, e.Size, e.Name, e.ID, 0) }}),
						iconButton(ctx, "", "x", msg("action.remove"), func() { st.Do(func(w *pos.World) error { w.RemoveWait(e.ID); return nil }) }, nil))
				})),
				h.If(func(t *rx.Track) bool { return st.Wait.Len(t) > 0 }, func(context.Context) h.Node {
					return h.Div(dropHint, h.TestID("wait-hint"), tr(ctx, "wait.drag_hint"))
				}))
		}})
}

func reservationsPanel(ctx context.Context, st *Store, d *floorDialogs, fx *floorFX) h.Node {
	timeOpts := intl.DateTimeOptions{TimeStyle: "short", TimeZone: "UTC"}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: append(testID("reservations"), fx.panelAttrs("reservations"))}, Title: msg("res.title"), HeadingLevel: 2,
		HeaderActions: []widgets.Action{{ID: "res-add", Label: msg("action.add"), Variant: kit.Secondary, Leading: glyph("plus"), Keep: true, Attrs: testID("res-add"), OnClick: d.openRes}},
		Body: func(ctx context.Context) h.Node {
			return h.Div(
				anim.If(rx.Eq(st.Res.Len, 0), fadeTrans, func(context.Context) h.Node { return h.Div(listEmpty, tr(ctx, "res.empty")) }),
				h.Div(h.Role("list"), anim.ForFLIP(st.Res, flipOpts, func(ctx context.Context, row rx.Read[pos.Reservation], _ rx.Read[int]) h.Node {
					r := row.Peek()
					at := time.Unix(r.At, 0).UTC()
					return h.Div(listRow, appear, h.Role("listitem"),
						h.Span(partyBadge, h.T(strconv.Itoa(r.Size))),
						h.Div(listGrow, h.Div(strong, h.T(r.Name)),
							h.Div(listNote,
								h.Text(i18n.BindDateTime(ctx, func(*rx.Track) time.Time { return at }, timeOpts)),
								h.Text(func(t *rx.Track) string {
									if tb, ok := st.Tables.Get(t, firstHeld(st, r.ID)); ok && tb.Reservation == r.ID {
										return " · " + tb.Name
									}
									return ""
								}))),
						kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm}, Label: msg("res.arrived"), Variant: kit.Secondary,
							OnClick: func() { d.openSeat(0, r.Size, r.Name, 0, r.ID) }}),
						iconButton(ctx, "", "x", msg("action.remove"), func() { st.Do(func(w *pos.World) error { w.CancelReservation(r.ID); return nil }) }, nil))
				})))
		}})
}

func firstHeld(st *Store, resID int) int {
	for _, t := range st.W.Tables {
		if t.Reservation == resID {
			return t.ID
		}
	}
	return 0
}
