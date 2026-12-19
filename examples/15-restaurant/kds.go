package restaurant

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Escalation thresholds in minutes since a ticket was fired.
const (
	warnAfter = 10
	lateAfter = 18
)

var (
	ticketGrid = sx("display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: var(--s3); align-items: start")
	ticketCard = sx("display: flex; flex-direction: column; background: var(--paper); color: var(--paper-ink); border-radius: var(--r2); border: 1px solid var(--line-strong); border-top: 8px solid var(--urg); box-shadow: var(--shadow-1); overflow: hidden; --urg: var(--ok)")
	urgWarn    = sx("--urg: var(--warn)")
	urgLate    = sx("--urg: var(--danger)")
	ticketHead = sx("display: flex; flex-wrap: wrap; row-gap: 4px; align-items: center; gap: var(--s2); padding: var(--s3) var(--s4); border-bottom: 1px dashed rgba(0,0,0,0.35)")
	ticketName = sx("font-family: var(--font-display); font-size: 30px; font-weight: 700; line-height: 1")
	ticketTime = sx("white-space: nowrap; margin-inline-start: auto; display: inline-flex; align-items: center; gap: 5px; font-weight: 800; font-size: 14px; padding: 2px 9px; border-radius: 999px; background: var(--urg); color: var(--paper)")
	ticketBody = sx("padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s2)")
	tLine      = sx("display: grid; grid-template-columns: 34px minmax(0, 1fr); gap: 0 var(--s2); align-items: baseline; font-size: 16px; font-weight: 700; line-height: 1.25")
	tLineVoid  = sx("text-decoration: line-through; opacity: 0.55")
	tSub       = sx("grid-column: 2; font-size: 13.5px; font-weight: 600; opacity: 0.8")
	allDay     = sx("display: flex; flex-wrap: wrap; gap: var(--s2); padding: var(--s3) var(--s4); background: var(--surface); border: 1px solid var(--line); border-radius: var(--r3); align-items: center")
	allDayItem = sx("display: inline-flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 var(--s3); border-radius: 8px; background: var(--surface-3); font-weight: 700; font-size: 14px")
	allDayNum  = sx("font-family: var(--font-display); font-size: 22px; font-weight: 700; color: var(--accent)")
	bumpBtn    = sx("margin: 0; border-radius: 0; min-height: 52px; font-size: 16px", btnPrimary)
	doneRow    = sx("display: flex; align-items: center; gap: var(--s3); padding: var(--s2) var(--s3); border: 1px solid var(--line); border-radius: var(--r2); background: var(--surface)")
	sectionH   = sx("font-size: 14px; font-weight: 800; color: var(--ink-2); margin: var(--s5) 0 var(--s2)")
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
	title := "kds.kitchen"
	if station == menu.Bar {
		title = "kds.bar"
	}
	return h.Div(h.TestID("kds-"+string(station)),
		pageHeader(ctx, title, h.Span(chip, h.TestID("kds-open"), h.Text(i18n.BindPlural(ctx, "tickets_open", func(t *rx.Track) float64 { return float64(open.Len(t)) })))),
		allDayStrip(ctx, st, open),
		h.If(func(t *rx.Track) bool { return open.Len(t) == 0 }, func(context.Context) h.Node {
			return h.Div(emptyBox, icon("check", sx("width: 40px; height: 40px")), h.H2(sx("font-size: 20px"), tr(ctx, "kds.clear")), h.P(tr(ctx, "kds.clear_help")))
		}),
		h.Div(ticketGrid, h.TestID("ticket-grid"), anim.ForFLIP(open, flipOpts, func(ctx context.Context, row rx.Read[pos.Ticket], _ rx.Read[int]) h.Node {
			return ticketView(ctx, st, row)
		})),
		h.If(func(t *rx.Track) bool { return done.Len(t) > 0 }, func(context.Context) h.Node {
			return h.Section(h.H2(sectionH, tr(ctx, "kds.recent")),
				h.Div(colFlex, sx("gap: var(--s2)"), h.ForValues(func(t *rx.Track) []pos.Ticket { return firstN(done.All(t), 6) }, func(ctx context.Context, tk pos.Ticket) h.Node {
					return h.Div(doneRow, h.TestID("done-"+strconv.Itoa(tk.ID)),
						h.Span(strong, h.T(tk.TableName)), h.Span(muted, tr(ctx, "course."+strconv.Itoa(tk.Course))), h.Div(spacer),
						h.Button(btnSmall, h.Type("button"), h.TestID("recall-"+strconv.Itoa(tk.ID)), icon("undo"), tr(ctx, "kds.recall"),
							h.Click(func() { st.Do(func(w *pos.World) error { return w.Recall(tk.ID) }) })))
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
	return h.Article(ticketCard, h.TestID("ticket-"+strconv.Itoa(tk.ID)), h.Role("group"),
		h.BindAttr("aria-label", func(t *rx.Track) string {
			return tk.TableName + ", " + tt(ctx, t, "course."+strconv.Itoa(tk.Course)) + ", " + tt(ctx, t, "urgency."+strconv.Itoa(level(t)))
		}),
		css1(func(t *rx.Track) bool { return level(t) == 1 }, urgWarn), css1(func(t *rx.Track) bool { return level(t) == 2 }, urgLate),
		h.Div(ticketHead,
			h.Span(ticketName, h.T(tk.TableName)),
			h.Span(sx("font-size: 13px; font-weight: 800"), tr(ctx, "course."+strconv.Itoa(tk.Course))),
			h.Span(ticketTime, h.TestID("elapsed-"+strconv.Itoa(tk.ID)),
				h.Span(sx("display: inline-flex"), h.Key(level, func(_ context.Context, l int) h.Node {
					return icon([]string{"clock", "hourglass", "alert"}[l], sx("width: 15px; height: 15px"))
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
					h.Span(h.Text(func(t *rx.Track) string { _ = loc(t); return st.ItemName(t, l.Item) })),
					h.If(func(t *rx.Track) bool { return sub(t) != "" }, func(context.Context) h.Node { return h.Span(tSub, h.Text(sub)) }))
			})),
		h.Button(bumpBtn, h.Type("button"), h.TestID("bump-"+strconv.Itoa(tk.ID)), icon("check"), tr(ctx, "kds.bump"),
			h.Click(func() { st.Do(func(w *pos.World) error { return w.Bump(tk.ID) }) })))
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
	return h.Section(card, h.TestID("soldout"), sx("margin-top: var(--s5); padding: var(--s4); display: flex; flex-direction: column; gap: var(--s3)"),
		h.H2(sx("font-size: 15px; font-weight: 800"), tr(ctx, "kds.soldout")),
		h.P(muted, tr(ctx, "kds.soldout_help")),
		h.Div(wrapRow,
			h.Select(input, sx("min-width: 240px"), h.TestID("soldout-pick"), h.BindAttr("aria-label", i18n.BindT(ctx, "kds.soldout_pick")), h.BindSelect(pick),
				h.Option(h.Value(""), tr(ctx, "kds.soldout_choose")),
				h.ForValues(avail, func(_ context.Context, it menu.Item) h.Node {
					return h.Option(h.Value(it.ID), h.Text(func(t *rx.Track) string { return it.Name.In(loc(t)) }))
				})),
			h.Button(btnBase, h.Type("button"), h.TestID("soldout-add"), h.DisabledIf(func(t *rx.Track) bool { return pick.Get(t) == "" }), icon("x"), tr(ctx, "kds.mark_out"),
				h.Click(func() {
					id := pick.Peek()
					st.Do(func(w *pos.World) error { w.SetSoldOut(id, true); return nil })
					pick.Set("")
				}))),
		h.Div(wrapRow, h.ForValues(out, func(ctx context.Context, it menu.Item) h.Node {
			return h.Button(btnSmall, h.Type("button"), h.TestID("restore-"+it.ID), icon("undo"),
				h.Text(func(t *rx.Track) string { return it.Name.In(loc(t)) + " · " + tt(ctx, t, "kds.restore") }),
				h.Click(func() { st.Do(func(w *pos.World) error { w.SetSoldOut(it.ID, false); return nil }) }))
		})))
}
