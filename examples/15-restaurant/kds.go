package restaurant

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// Escalation thresholds in minutes since a ticket was fired.
const (
	warnAfter = 10
	lateAfter = 18
)

var (
	ticketGrid = css.Style(css.Decls("display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: var(--s3); align-items: start"))
	ticketCard = css.Style(css.Decls("display: flex; flex-direction: column; background: var(--paper); color: var(--paper-ink); border-radius: var(--r2); border: 1px solid var(--line-strong); border-top: 8px solid var(--urg); box-shadow: var(--shadow-1); overflow: hidden; --urg: var(--ok)"))
	urgWarn    = css.Style(css.Decls("--urg: var(--warn)"))
	urgLate    = css.Style(css.Decls("--urg: var(--danger)"))
	ticketHead = css.Style(css.Decls("display: flex; flex-wrap: wrap; row-gap: 4px; align-items: center; gap: var(--s2); padding: var(--s3) var(--s4); border-bottom: 1px dashed rgba(0,0,0,0.35)"))
	ticketName = css.Style(css.Decls("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1"))
	ticketTime = css.Style(css.Decls("white-space: nowrap; margin-inline-start: auto; display: inline-flex; align-items: center; gap: 5px; font-weight: 800; font-size: 14px; padding: 2px 9px; border-radius: 999px; background: var(--urg); color: var(--paper)"))
	ticketBody = css.Style(css.Decls("padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s2)"))
	tLine      = css.Style(css.Decls("display: grid; grid-template-columns: 34px 30px minmax(0, 1fr); gap: 0 var(--s2); align-items: baseline; font-size: 16px; font-weight: 700; line-height: 1.25"))
	tLineVoid  = css.Style(css.Decls("text-decoration: line-through; opacity: 0.55"))
	tSub       = css.Style(css.Decls("grid-column: 3; font-size: 13.5px; font-weight: 600; opacity: 0.8"))
	allDay     = css.Style(css.Decls("display: flex; flex-wrap: wrap; gap: var(--s2); padding: var(--s3) var(--s4); background: var(--surface); border: 1px solid var(--line); border-radius: var(--r3); align-items: center"))
	allDayItem = css.Style(appear, css.Decls("display: inline-flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 var(--s3); border-radius: 8px; background: var(--surface-3); font-weight: 700; font-size: 14px"))
	allDayNum  = css.Style(css.Decls("font-family: var(--font-display); font-size: 22px; font-weight: 700; color: var(--accent)"))
	bumpRow    = css.Style(css.Decls("display: flex; padding: var(--s2)"))
	doneRow    = css.Style(css.Decls("display: flex; align-items: center; gap: var(--s3); padding: var(--s2) var(--s3); border: 1px solid var(--line); border-radius: var(--r2); background: var(--surface)"))
	sectionH   = css.Style(css.Decls("font-size: 14px; font-weight: 800; color: var(--ink-2); margin: var(--s5) 0 var(--s2)"))
)

func urgency(mins int64) int {
	switch {
	case mins >= lateAfter:
		return 2
	case mins >= warnAfter:
		return 1
	}
	return 0
}

// kdsPage is the kitchen or bar display. It reads the same ticket list the
// floor and order screens write to, so a sent order shows here at once.
func kdsPage(ctx context.Context, rc *router.Context) h.Node {
	st := useStore(ctx)
	station := menu.Kitchen
	if rc.PeekPathValue("station") == "bar" {
		station = menu.Bar
	}
	open := rx.NewDerivedList(ctx, st.Tickets, rx.DerivedListOptions[pos.Ticket]{
		Filter:  func(t pos.Ticket) bool { return t.Station == station && !t.Done },
		Compare: func(a, b pos.Ticket) int { return cmp.Or(cmp.Compare(a.Fired, b.Fired), cmp.Compare(a.ID, b.ID)) },
	})
	done := rx.NewDerivedList(ctx, st.Tickets, rx.DerivedListOptions[pos.Ticket]{
		Filter:  func(t pos.Ticket) bool { return t.Station == station && t.Done },
		Compare: func(a, b pos.Ticket) int { return cmp.Compare(b.DoneAt, a.DoneAt) },
	})
	follow := newTicketFollow(ctx, open.Len)
	title := "kds.kitchen"
	if station == menu.Bar {
		title = "kds.bar"
	}
	return h.Div(h.TestID("kds-"+string(station)),
		pageHeader(ctx, title, widgets.Badge(ctx, widgets.BadgeOpts{Common: kit.Common{Attrs: append(testID("kds-open"), anim.Replay(open.Len, popTrans))},
			Label: live(i18n.BindPlural(ctx, "tickets_open", func(t *rx.Track) float64 { return float64(open.Len(t)) }))})),
		allDayStrip(ctx, st, open),
		anim.If(rx.Eq(open.Len, 0), riseTrans, func(ctx context.Context) h.Node {
			return h.Div(h.TestID("kds-empty"), emptyState(ctx, "check", "kds.clear", "kds.clear_help"))
		}),
		h.P(muted, tr(ctx, "kds.swipe_hint")),
		follow.scroller(ctx, h.Div(ticketGrid, h.TestID("ticket-grid"), anim.ForFLIP(open, flipOpts, func(ctx context.Context, row rx.Read[pos.Ticket], _ rx.Read[int]) h.Node {
			return ticketView(ctx, st, row)
		}))),
		anim.If(func(t *rx.Track) bool { return done.Len(t) > 0 }, riseTrans, func(context.Context) h.Node {
			return h.Section(h.H2(sectionH, tr(ctx, "kds.recent")),
				// Keyed by ticket: a bump adds one row at the top and drops one at the bottom,
				// and the other rows, with their buttons, stay as they are.
				h.Div(colFlex, gapS2, h.ForSlice(func(t *rx.Track) []pos.Ticket { return firstN(done.All(t), 6) }, func(tk pos.Ticket) int { return tk.ID }, eqTicket,
					func(ctx context.Context, row rx.Read[pos.Ticket], _ rx.Read[int]) h.Node {
						tk := row.Peek()
						return h.Div(doneRow, appear, h.TestID("done-"+strconv.Itoa(tk.ID)),
							h.Span(strong, h.T(tk.TableName)), h.Span(muted, tr(ctx, "course."+strconv.Itoa(tk.Course))), h.Div(spacer),
							kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("recall-" + strconv.Itoa(tk.ID))}, Label: msg("kds.recall"), Variant: kit.Secondary, Leading: glyph("undo"),
								OnClick: func() { st.Do(func(w *pos.World) error { return w.Recall(tk.ID) }) }}))
					})))
		}),
		soldOutPanel(ctx, st))
}

func firstN[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// allDayStrip totals every open item so the cook sees how many of each to make.
func allDayStrip(ctx context.Context, st *Store, open *rx.KeyedList[int, pos.Ticket]) h.Node {
	type count struct {
		Item string
		N    int
	}
	counts := rx.NewMemoEqual(ctx, func(a, b []count) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}, func(t *rx.Track) []count {
		m := map[string]int{}
		for _, tk := range open.All(t) {
			for _, l := range tk.Lines {
				if !l.Void {
					m[l.Item] += l.Qty
				}
			}
		}
		out := make([]count, 0, len(m))
		for k, v := range m {
			out = append(out, count{k, v})
		}
		slices.SortFunc(out, func(a, b count) int {
			if a.N != b.N {
				return cmp.Compare(b.N, a.N)
			}
			return cmp.Compare(a.Item, b.Item)
		})
		return out
	})
	return h.Div(allDay, h.TestID("all-day"), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "kds.all_day")),
		h.Span(strong, tr(ctx, "kds.all_day")),
		h.If(func(t *rx.Track) bool { return len(counts.Get(t)) == 0 }, func(context.Context) h.Node { return h.Span(muted, tr(ctx, "kds.nothing")) }),
		h.ForSlice(counts.Get, func(c count) string { return c.Item }, func(a, b count) bool { return a == b },
			func(ctx context.Context, row rx.Read[count], _ rx.Read[int]) h.Node {
				c := row.Peek()
				return h.Span(allDayItem, h.TestID("allday-"+c.Item),
					h.Span(allDayNum, h.Text(func(t *rx.Track) string { return strconv.Itoa(row.Get(t).N) })),
					h.Text(func(t *rx.Track) string { return st.ItemName(t, c.Item) }))
			}))
}

func ticketView(ctx context.Context, st *Store, row rx.Read[pos.Ticket]) h.Node {
	tk := row.Peek()
	mins := func(t *rx.Track) int64 { return max(st.ClockMin.Get(t)-row.Get(t).Fired/60, 0) }
	level := func(t *rx.Track) int { return urgency(mins(t)) }
	loc := i18n.Locale(ctx)
	return h.Article(ticketCard, appear, h.TestID("ticket-"+strconv.Itoa(tk.ID)), h.Role("group"), anim.Replay(level, pulseUrgency), swipeItems(ctx, st, tk),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			return tk.TableName + ", " + tt(ctx, t, "course."+strconv.Itoa(tk.Course)) + ", " + tt(ctx, t, "urgency."+strconv.Itoa(level(t)))
		}),
		css1(rx.Eq(level, 1), urgWarn), css1(rx.Eq(level, 2), urgLate),
		h.Div(ticketHead,
			h.Span(ticketName, h.T(tk.TableName)),
			h.Span(courseLabel, tr(ctx, "course."+strconv.Itoa(tk.Course))),
			h.Span(ticketTime, h.TestID("elapsed-"+strconv.Itoa(tk.ID)),
				h.Span(inlineBox, h.Key(level, func(_ context.Context, l int) h.Node {
					return icon([]string{"clock", "hourglass", "alert"}[l], icon15)
				})),
				h.Text(func(t *rx.Track) string {
					m := mins(t)
					s := i18n.BindPlural(ctx, "minutes", func(*rx.Track) float64 { return float64(m) })(t)
					if l := level(t); l > 0 {
						s += " · " + tt(ctx, t, "urgency."+strconv.Itoa(l))
					}
					return s
				}))),
		h.Div(ticketBody, h.ForSlice(func(t *rx.Track) []pos.TLine { return row.Get(t).Lines }, func(l pos.TLine) int { return l.Line },
			func(a, b pos.TLine) bool {
				return a.Line == b.Line && a.Qty == b.Qty && a.Void == b.Void && a.Note == b.Note
			},
			func(ctx context.Context, lr rx.Read[pos.TLine], _ rx.Read[int]) h.Node {
				l := lr.Peek()
				sub := func(t *rx.Track) string {
					s := st.LineModifiers(t, l.Sel)
					if l.Seat > 0 {
						s = join(s, tt(ctx, t, "order.seat_n", i18n.Int("n", l.Seat)))
					}
					if l.Note != "" {
						s = join(s, "“"+l.Note+"”")
					}
					return s
				}
				return h.Div(tLine, css1(func(t *rx.Track) bool { return lr.Get(t).Void }, tLineVoid),
					h.Span(mono, h.Text(func(t *rx.Track) string { return strconv.Itoa(lr.Get(t).Qty) + "×" })),
					dishThumb(st, l.Item, art22, artTile4),
					h.Span(h.Text(func(t *rx.Track) string { _ = loc(t); return st.ItemName(t, l.Item) })),
					h.If(rx.Not(rx.Eq(sub, "")), func(context.Context) h.Node { return h.Span(tSub, h.Text(sub)) }))
			})),
		h.Div(bumpRow, kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeLg, Attrs: testID("bump-" + strconv.Itoa(tk.ID))}, Label: msg("kds.bump"), Variant: kit.Primary, Block: true, Shape: kit.ShapeSquare, Leading: glyph("check"),
			OnClick: func() { st.Do(func(w *pos.World) error { return w.Bump(tk.ID) }) }})))
}

// soldOutPanel lists the items marked sold out, with a control to restore each
// one and a select to mark another. Availability is shared state, so the menu
// on every order screen reacts at once.
func soldOutPanel(ctx context.Context, st *Store) h.Node {
	pick := rx.New("")
	out := func(t *rx.Track) []menu.Item {
		st.SoldOutRev.Get(t)
		var items []menu.Item
		for _, it := range st.Menu.Items {
			if st.W.SoldOut[it.ID] {
				items = append(items, it)
			}
		}
		return items
	}
	avail := func(t *rx.Track) []menu.Item {
		st.SoldOutRev.Get(t)
		var items []menu.Item
		for _, it := range st.Menu.Items {
			if !st.W.SoldOut[it.ID] {
				items = append(items, it)
			}
		}
		return items
	}
	loc := i18n.Locale(ctx)
	options := func(t *rx.Track) []kit.Option {
		items := avail(t)
		out := make([]kit.Option, 0, len(items)+1)
		out = append(out, kit.Option{Value: "", Label: msg("kds.soldout_choose")})
		for _, it := range items {
			out = append(out, kit.Option{Value: it.ID, Label: kit.Lit(it.Name.In(loc(t)))})
		}
		return out
	}
	return widgets.Card(ctx, widgets.CardOpts{Common: kit.Common{Attrs: append(testID("soldout"), topGapS5)},
		Title: msg("kds.soldout"), Text: msg("kds.soldout_help"), HeadingLevel: 2,
		Body: func(ctx context.Context) h.Node {
			return h.Div(colFlex,
				h.Div(wrapRow,
					kit.Select(ctx, kit.SelectOpts{Common: kit.Common{AriaLabel: msg("kds.soldout_pick"), Attrs: append(testID("soldout-pick"), wideSelect)}, Value: pick, OptionsFn: options}),
					kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Disabled: rx.Eq(pick.Get, ""), Attrs: testID("soldout-add")}, Label: msg("kds.mark_out"), Variant: kit.Secondary, Leading: glyph("x"),
						OnClick: func() {
							id := pick.Peek()
							st.Do(func(w *pos.World) error { w.SetSoldOut(id, true); return nil })
							pick.Set("")
						}})),
				h.Div(wrapRow, h.ForValues(out, func(ctx context.Context, it menu.Item) h.Node {
					return kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("restore-" + it.ID)}, Variant: kit.Secondary, Leading: glyph("undo"),
						Label:   live(func(t *rx.Track) string { return it.Name.In(loc(t)) + " · " + tt(ctx, t, "kds.restore") }),
						OnClick: func() { st.Do(func(w *pos.World) error { w.SetSoldOut(it.ID, false); return nil }) }})
				})))
		}})
}
