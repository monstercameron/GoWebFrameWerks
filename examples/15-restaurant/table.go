package restaurant

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	// pageFit makes the order screen one POS surface that fits the viewport: only the menu and the ticket scroll.
	pageFit     = sx("display: flex; flex-direction: column; height: calc(100dvh - 60px - var(--s4) - var(--s6)); min-height: 560px", phone("height: auto; min-height: 0"))
	tableCols   = sx("display: grid; grid-template-columns: minmax(0, 1fr) 420px; grid-template-rows: minmax(0, 1fr); gap: var(--s4); flex: 1; min-height: 0", css1100("grid-template-columns: minmax(0, 1fr) 360px"), phone("grid-template-columns: minmax(0, 1fr); grid-template-rows: none; height: auto; min-height: 0"))
	colScroll   = sx("min-height: 0")
	orderCol    = sx("display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--surface); border: 1px solid var(--line-strong); border-radius: var(--r3); box-shadow: var(--shadow-1); overflow: hidden", phone("height: auto"))
	orderScroll = sx("--fade-bg: var(--surface); flex: 1; min-height: 140px; padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s3); scroll-snap-type: y proximity; scroll-padding-block: var(--s3)", scrollFade, phone("overflow: visible; background: none"))
	orderFoot   = sx("border-top: 1px solid var(--line); padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s2); background: var(--surface-2)")
	paneHide    = sx("--pane: 0", phone("display: none"))
	paneSwitch  = sx("display: none; margin-bottom: var(--s3)", phone("display: flex"))
	seatRow     = sx("display: flex; gap: var(--s1); flex-wrap: wrap")
	seatBtn     = sx("min-width: var(--tap); min-height: 40px; padding: 0 var(--s3); border-radius: var(--r2); border: 1px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; font-weight: 700; cursor: pointer", focusRing,
		ariaPressed("background: var(--accent); color: var(--accent-ink); border-color: var(--accent)"))
	courseHead = sx("scroll-snap-align: start; display: flex; align-items: center; gap: var(--s2); font-weight: 800; font-size: 13px; color: var(--ink-2); padding-bottom: 4px; border-bottom: 1px solid var(--line)")
	lineRow    = sx("scroll-snap-align: start; display: grid; grid-template-columns: auto minmax(0, 1fr) auto; gap: 2px var(--s3); align-items: center; padding: var(--s2) 0; border-bottom: 1px solid var(--line)")
	lineVoid   = sx("opacity: 0.6")
	lineName   = sx("font-weight: 700; line-height: 1.25")
	lineSub    = sx("font-size: 12.5px; color: var(--ink-2); font-weight: 500; line-height: 1.3")
	lineState  = sx("display: inline-flex; align-items: center; gap: 4px; font-size: 12px; font-weight: 800; padding: 1px 8px; border-radius: 999px; background: var(--surface-3); color: var(--ink-2)")
	totalRow   = sx("display: flex; justify-content: space-between; font-size: 13.5px; color: var(--ink-2); font-weight: 600")
	totalBig   = sx("display: flex; justify-content: space-between; align-items: baseline; font-family: var(--font-display); font-size: 30px; font-weight: 700; color: var(--ink)")
	crumb      = sx("display: inline-flex; align-items: center; gap: var(--s2); color: var(--ink-2); font-weight: 700; text-decoration: none; min-height: var(--tap)", focusRing)
	tableHead  = sx("display: flex; flex: none; align-items: center; gap: var(--s4); flex-wrap: wrap; margin-bottom: var(--s3)")
	tableTitle = sx("font-family: var(--font-display); font-size: 34px; font-weight: 700; line-height: 1")
)

var lineStateIcon = map[pos.LineState]string{pos.LineDraft: "note", pos.LineHeld: "pause", pos.LineFired: "flame", pos.LineReady: "check", pos.LineVoid: "x"}
var lineStateKey = map[pos.LineState]string{pos.LineDraft: "draft", pos.LineHeld: "held", pos.LineFired: "fired", pos.LineReady: "ready", pos.LineVoid: "void"}

func eqLine(a, b pos.Line) bool {
	return a.ID == b.ID && a.Qty == b.Qty && a.State == b.State && a.Seat == b.Seat && a.Course == b.Course && a.Note == b.Note && a.Comp == b.Comp && a.Reason == b.Reason && a.Unit == b.Unit
}

// orderScreen holds the state of one open table: the seat being ordered for
// and the dialogs that act on its lines.
type orderScreen struct {
	ctx   context.Context
	st    *Store
	table int
	seat  *rx.Signal[int]
	pane  *rx.Signal[string]
	mods  *modifierDialog
	edit  *lineDialog
	menu  *menuBrowser
}

// tablePage is the ordering screen for one table.
func tablePage(ctx context.Context, rc *router.Context) h.Node {
	st := useStore(ctx)
	id, _ := strconv.Atoi(rc.PeekPathValue("id"))
	return h.IfElse(func(t *rx.Track) bool { _, ok := st.OrderOf(t, id); return ok }, func(ctx context.Context) h.Node {
		return newOrderScreen(ctx, st, id).render(ctx)
	}, func(context.Context) h.Node {
		return h.Div(emptyBox, icon("table", sx("width: 40px; height: 40px")), h.H1(pageTitle, tr(ctx, "order.no_order")), h.P(tr(ctx, "order.no_order_help")),
			router.Link("/floor", btnPrimary, tr(ctx, "order.to_floor")))
	})
}

func newOrderScreen(ctx context.Context, st *Store, table int) *orderScreen {
	o := &orderScreen{ctx: ctx, st: st, table: table, seat: rx.New(0), pane: rx.New("menu")}
	o.mods = newModifierDialog(ctx, st, func(it menu.Item, sel []menu.Sel, qty int, note string) { o.add(it, sel, qty, note) })
	o.edit = newLineDialog(ctx, st, o.orderID)
	o.menu = newMenuBrowser(ctx, st, o.pick)
	return o
}

func (o *orderScreen) orderID() int {
	if t, ok := o.st.W.TableByID(o.table); ok {
		return t.Order
	}
	return 0
}

func (o *orderScreen) pick(it menu.Item) {
	if len(it.Groups) > 0 {
		o.mods.open(it)
		return
	}
	o.add(it, nil, 1, "")
}

func (o *orderScreen) add(it menu.Item, sel []menu.Sel, qty int, note string) {
	oid, seat := o.orderID(), o.seat.Peek()
	if o.st.Undoable(oid, "add", func(w *pos.World) error { _, err := w.AddLine(oid, it.ID, qty, seat, sel, note); return err }) {
		a11y.Announce(o.ctx, i18n.T(o.ctx, "order.added", i18n.Str("item", it.Name.In(o.st.Locale()))), a11y.Polite)
	}
}

func (o *orderScreen) order(t *rx.Track) pos.Order {
	ord, _ := o.st.OrderOf(t, o.table)
	return ord
}

func (o *orderScreen) render(ctx context.Context) h.Node {
	st := o.st
	paneBtn := func(id, key string) h.Node {
		return h.Button(btnSegment, h.Type("button"), h.TestID("pane-"+id), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return o.pane.Get(t) == id })),
			h.Click(func() { o.pane.Set(id) }), tr(ctx, key))
	}
	onPane := func(id string) h.Item {
		return css1(func(t *rx.Track) bool { return o.pane.Get(t) != id }, paneHide)
	}
	tbl := func(t *rx.Track) TableView { v, _ := st.Tables.Get(t, o.table); return v }
	return h.Div(pageFit,
		h.Div(tableHead,
			router.Link("/floor", crumb, h.TestID("back-floor"), backIcon(ctx), tr(ctx, "order.to_floor")),
			h.H1(tableTitle, h.TestID("table-title"), h.Text(func(t *rx.Track) string { return tbl(t).Name })),
			h.Span(chip, h.Text(func(t *rx.Track) string { return i18n.BindT(ctx, "status."+tbl(t).Status.Key())(t) })),
			h.Span(muted, h.Text(func(t *rx.Track) string {
				v := tbl(t)
				return i18n.BindPlural(ctx, "covers", func(*rx.Track) float64 { return float64(v.Covers) })(t) + " · " + st.StaffName(v.Server)
			})),
			h.Div(spacer),
			h.Button(btnBase, h.Type("button"), h.TestID("repeat-round"), icon("redo"), tr(ctx, "order.repeat"), h.Click(o.repeat))),
		h.Div(paneSwitch, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.panes")), paneBtn("menu", "menu.title"), paneBtn("order", "order.title")),
		h.Div(tableCols,
			h.Div(colScroll, onPane("menu"), o.menu.render(ctx)),
			h.Div(sx("min-height: 0"), onPane("order"), o.sidebar(ctx))),
		o.mods.render(ctx), o.edit.render(ctx))
}

func (o *orderScreen) repeat() {
	oid := o.orderID()
	if o.st.Undoable(oid, "repeat", func(w *pos.World) error { _, err := w.RepeatRound(oid); return err }) {
		o.st.Notify("order.repeated", "")
	}
}

func (o *orderScreen) sidebar(ctx context.Context) h.Node {
	st := o.st
	seats := func(t *rx.Track) []int {
		n := o.order(t).Covers
		out := make([]int, 0, n+1)
		for i := 0; i <= n; i++ {
			out = append(out, i)
		}
		return out
	}
	seatLabel := func(i int) rx.Getter[string] {
		if i == 0 {
			return i18n.BindT(ctx, "order.shared")
		}
		return func(*rx.Track) string { return strconv.Itoa(i) }
	}
	var courses []h.Item
	for c := 0; c <= 3; c++ {
		c := c
		lines := func(t *rx.Track) []pos.Line {
			var out []pos.Line
			for _, l := range o.order(t).Lines {
				if l.Course == c {
					out = append(out, l)
				}
			}
			slices.SortStableFunc(out, func(a, b pos.Line) int { return cmp.Compare(a.ID, b.ID) })
			return out
		}
		courses = append(courses, h.If(func(t *rx.Track) bool { return len(lines(t)) > 0 }, func(ctx context.Context) h.Node {
			held := func(t *rx.Track) bool {
				for _, l := range lines(t) {
					if l.State == pos.LineHeld {
						return true
					}
				}
				return false
			}
			return h.Div(h.TestID("course-"+strconv.Itoa(c)),
				h.Div(courseHead, tr(ctx, "course."+strconv.Itoa(c)), h.Div(spacer),
					h.If(held, func(context.Context) h.Node {
						return h.Button(btnSmall, btnPrimary, h.Type("button"), h.TestID("fire-"+strconv.Itoa(c)), icon("fire"), tr(ctx, "order.fire"), h.Click(func() {
							oid := o.orderID()
							o.st.Undoable(oid, "fire", func(w *pos.World) error { return w.Fire(oid, c) })
						}))
					})),
				h.Div(h.Role("list"), h.ForSlice(lines, func(l pos.Line) int { return l.ID }, eqLine,
					func(ctx context.Context, row rx.Read[pos.Line], _ rx.Read[int]) h.Node { return o.lineRow(ctx, row) })))
		}))
	}
	return h.Section(orderCol, h.TestID("order-panel"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.title")),
		h.Div(sx("padding: var(--s3) var(--s4) 0; display: flex; flex-direction: column; gap: var(--s2)"),
			h.Div(sx("font-weight: 800; font-size: 13px; color: var(--ink-2)"), tr(ctx, "order.ordering_for")),
			h.Div(seatRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.seat_pick")),
				h.ForValues(seats, func(ctx context.Context, i int) h.Node {
					return h.Button(seatBtn, h.Type("button"), h.TestID("seat-"+strconv.Itoa(i)), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return o.seat.Get(t) == i })),
						h.Click(func() { o.seat.Set(i) }), h.Text(seatLabel(i)))
				}))),
		h.Div(orderScroll, h.TestID("order-lines"),
			h.If(func(t *rx.Track) bool { return len(o.order(t).Lines) == 0 }, func(context.Context) h.Node {
				return h.Div(sx("text-align: center; color: var(--ink-3); padding: var(--s5) 0"), icon("note", sx("margin: 0 auto var(--s2); width: 28px; height: 28px")), tr(ctx, "order.empty"))
			}),
			h.Fragment(courses...),
			h.Div(field, h.Label(h.HtmlFor("order-note"), tr(ctx, "order.table_note")),
				h.Input(input, h.ID("order-note"), h.Type("text"), h.TestID("order-note"), h.Attr("maxlength", "120"), h.Attr("autocomplete", "off"),
					h.BindValueFn(func(t *rx.Track) string { return o.order(t).Note }, func(v string) {
						oid := o.orderID()
						st.Do(func(w *pos.World) error { return w.SetNote(oid, v) })
					})))),
		h.Div(orderFoot, o.totals(ctx), o.actions(ctx)))
}

func (o *orderScreen) totals(ctx context.Context) h.Node {
	st := o.st
	tot := rx.NewMemoEqual(ctx, func(a, b pos.Totals) bool { return a == b }, func(t *rx.Track) pos.Totals { return st.Totals(o.order(t)) })
	row := func(key string, f func(pos.Totals) moneyAmount, show func(pos.Totals) bool) h.Node {
		return h.If(func(t *rx.Track) bool { return show(tot.Get(t)) }, func(context.Context) h.Node {
			return h.Div(totalRow, tr(ctx, key), h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return f(tot.Get(t)) }))))
		})
	}
	always := func(pos.Totals) bool { return true }
	return h.Div(h.TestID("totals"),
		row("bill.items", func(t pos.Totals) moneyAmount { return t.Items }, always),
		row("bill.discount", func(t pos.Totals) moneyAmount { return -t.Discount }, func(t pos.Totals) bool { return t.Discount != 0 }),
		row("bill.service", func(t pos.Totals) moneyAmount { return t.Service }, func(t pos.Totals) bool { return t.Service != 0 }),
		h.Div(totalRow, h.Text(func(t *rx.Track) string {
			if st.Settings.Get(t).TaxInclusive {
				return i18n.BindT(ctx, "bill.tax_incl")(t)
			}
			return i18n.BindT(ctx, "bill.tax")(t)
		}), h.Span(mono, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return tot.Get(t).Tax })))),
		h.Div(totalBig, tr(ctx, "bill.total"), h.Span(h.TestID("order-total"), h.Text(st.countingMoney(ctx, func(t *rx.Track) moneyAmount { return tot.Get(t).Total })))))
}

func (o *orderScreen) actions(ctx context.Context) h.Node {
	st := o.st
	pending := func(t *rx.Track) int {
		n := 0
		for _, l := range o.order(t).Lines {
			if l.State == pos.LineDraft {
				n++
			}
		}
		return n
	}
	held := func(t *rx.Track) bool { return o.order(t).Hold }
	return h.Div(colFlex, sx("gap: var(--s2)"),
		h.Div(rowFlex, sx("gap: var(--s2); flex-wrap: wrap"),
			h.Button(btnToggle, h.Type("button"), h.TestID("hold-toggle"), h.BindAttr("aria-pressed", boolStr(held)), icon("pause"), tr(ctx, "order.hold"), h.Click(func() {
				oid, cur := o.orderID(), o.order(rx.Untracked()).Hold
				st.Undoable(oid, "hold", func(w *pos.World) error { return w.HoldCourses(oid, !cur) })
			})),
			h.Button(btnBase, h.Type("button"), h.TestID("discount-open"), h.DisabledIf(func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }), icon("star"), tr(ctx, "order.discount"), h.Click(o.edit.openDiscount))),
		h.Div(rowFlex, sx("gap: var(--s2)"),
			h.Button(btnPrimary, sx("flex: 1"), h.Type("button"), h.TestID("send"), h.DisabledIf(func(t *rx.Track) bool { return pending(t) == 0 }), icon("flame"),
				h.Text(func(t *rx.Track) string {
					n := pending(t)
					if n == 0 {
						return tt(ctx, t, "order.nothing_to_send")
					}
					return i18n.BindPlural(ctx, "send_items", func(*rx.Track) float64 { return float64(n) })(t)
				}), h.Click(o.send)),
			router.Link("/tables/"+strconv.Itoa(o.table)+"/bill", btnBase, h.TestID("to-bill"), icon("receipt"), tr(ctx, "order.bill"))))
}

func (o *orderScreen) send() {
	oid := o.orderID()
	var n int
	if o.st.Undoable(oid, "send", func(w *pos.World) (err error) { n, err = w.Send(oid); return }) {
		o.st.Notify("order.sent", i18n.Plural(o.st.ctx, "items", float64(n)))
		o.seat.Set(0)
	}
}

func (o *orderScreen) lineRow(ctx context.Context, row rx.Read[pos.Line]) h.Node {
	st := o.st
	l := row.Peek()
	loc := i18n.Locale(ctx)
	draft := func(t *rx.Track) bool { return row.Get(t).State == pos.LineDraft }
	oid := o.orderID()
	return h.Div(lineRow, h.Role("listitem"), h.TestID("line-"+strconv.Itoa(l.ID)),
		css1(func(t *rx.Track) bool { return row.Get(t).State == pos.LineVoid }, lineVoid),
		h.Div(h.IfElse(draft, func(context.Context) h.Node {
			return qtyControl(ctx, func(t *rx.Track) int { return row.Get(t).Qty }, func(n int) {
				st.Undoable(oid, "qty", func(w *pos.World) error { return w.SetQty(oid, l.ID, n) })
			})
		}, func(context.Context) h.Node {
			return h.Span(sx("font-weight: 800; min-width: 32px; display: inline-block; text-align: center"), h.Text(func(t *rx.Track) string { return strconv.Itoa(row.Get(t).Qty) + "×" }))
		})),
		h.Div(
			h.Div(lineName, h.Text(func(t *rx.Track) string { return st.ItemName(t, l.Item) })),
			h.Div(lineSub, h.Text(func(t *rx.Track) string {
				v := row.Get(t)
				s := st.LineModifiers(t, v.Sel)
				if v.Seat > 0 {
					s = join(s, tt(ctx, t, "order.seat_n", i18n.Int("n", v.Seat)))
				}
				if v.Note != "" {
					s = join(s, "“"+v.Note+"”")
				}
				if v.Comp {
					s = join(s, tt(ctx, t, "order.comped")+": "+reasonLabel(ctx, t, v.Reason))
				}
				if v.State == pos.LineVoid {
					s = join(s, tt(ctx, t, "order.voided")+": "+reasonLabel(ctx, t, v.Reason))
				}
				_ = loc(t)
				return s
			})),
			h.Span(lineState, h.TestID("state-"+strconv.Itoa(l.ID)),
				h.Span(sx("display: inline-flex"), h.Key(func(t *rx.Track) pos.LineState { return row.Get(t).State }, func(_ context.Context, s pos.LineState) h.Node {
					return icon(lineStateIcon[s], sx("width: 13px; height: 13px"))
				})),
				h.Text(func(t *rx.Track) string { return i18n.BindT(ctx, "line."+lineStateKey[row.Get(t).State])(t) }))),
		h.Div(sx("display: flex; flex-direction: column; align-items: flex-end; gap: 4px"),
			h.Span(mono, sx("font-weight: 800"), h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return row.Get(t).Unit * moneyAmount(row.Get(t).Qty) }))),
			h.Button(btnSmall, btnGhost, h.Type("button"), h.TestID("edit-"+strconv.Itoa(l.ID)), h.BindAttr("aria-label", i18n.BindT(ctx, "order.edit_line")),
				h.Click(func() { o.edit.open(l.ID) }), icon("note"), tr(ctx, "action.edit"))))
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}
