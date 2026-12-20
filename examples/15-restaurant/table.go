package restaurant

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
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

var (
	blockWide = css.Style(css.Decls("width: 100%"))
	growItem  = css.Style(css.Decls("flex: 1"))
)

var (
	// pageFit makes the order screen one POS surface that fits the viewport: only the menu and the ticket scroll.
	pageFit     = css.Style(css.Decls("display: flex; flex-direction: column; height: calc(100dvh - 68px - var(--s4) - var(--s6)); min-height: 560px"), css.Media(phoneQuery, css.Decls("height: auto; min-height: 0")))
	tableCols   = css.Style(css.Decls("display: grid; grid-template-columns: minmax(0, 1fr) 420px; grid-template-rows: minmax(0, 1fr); gap: var(--s4); flex: 1; min-height: 0"), css.Media(narrowDesktopQuery, css.Decls("grid-template-columns: minmax(0, 1fr) 360px")), css.Media(phoneQuery, css.Decls("grid-template-columns: minmax(0, 1fr); grid-template-rows: none; height: auto; min-height: 0")))
	colScroll   = css.Style(css.Decls("min-height: 0"))
	orderCol    = css.Style(css.Decls("display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--surface); border: 1px solid var(--line-strong); border-radius: var(--r3); box-shadow: var(--shadow-1); overflow: hidden"), css.Media(phoneQuery, css.Decls("height: auto")))
	orderScroll = css.Style(scrollFade, css.Decls("--fade-bg: var(--surface); flex: 1; min-height: 140px; padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s3); scroll-snap-type: y proximity; scroll-padding-block: var(--s3)"), css.Media(phoneQuery, css.Decls("overflow: visible; background: none")))
	orderFoot   = css.Style(css.Decls("border-top: 1px solid var(--line); padding: var(--s3) var(--s4); display: flex; flex-direction: column; gap: var(--s2); background: var(--surface-2)"))
	paneHide    = css.Style(css.Decls("--pane: 0"), css.Media(phoneQuery, css.Decls("display: none")))
	paneSwitch  = css.Style(css.Decls("display: none; margin-bottom: var(--s3)"), css.Media(phoneQuery, css.Decls("display: flex")))
	courseHead  = css.Style(css.Decls("scroll-snap-align: start; display: flex; align-items: center; gap: var(--s2); font-weight: 800; font-size: 13px; color: var(--ink-2); padding-bottom: 4px; border-bottom: 1px solid var(--line)"))
	lineHead    = css.Style(css.Decls("display: flex; align-items: center; gap: var(--s2); min-width: 0"))
	lineRow     = css.Style(css.Decls("scroll-snap-align: start; display: grid; grid-template-columns: auto minmax(0, 1fr) auto; gap: 2px var(--s3); align-items: center; padding: var(--s2) 0; border-bottom: 1px solid var(--line)"))
	lineVoid    = css.Style(css.Decls("opacity: 0.6"))
	lineName    = css.Style(css.Decls("font-weight: 700; line-height: 1.25"))
	lineSub     = css.Style(css.Decls("font-size: 12.5px; color: var(--ink-2); font-weight: 500; line-height: 1.3"))
	totalRow    = css.Style(css.Decls("display: flex; justify-content: space-between; font-size: 13.5px; color: var(--ink-2); font-weight: 600"))
	totalBig    = css.Style(css.Decls("display: flex; justify-content: space-between; align-items: baseline; font-family: var(--font-display); font-size: 30px; font-weight: 700; color: var(--ink)"))
	tableHead   = css.Style(css.Decls("display: flex; flex: none; align-items: center; gap: var(--s4); flex-wrap: wrap; margin-bottom: var(--s3)"))
	tableTitle  = css.Style(css.Decls("font-family: var(--font-display); font-size: 34px; font-weight: 700; line-height: 1"))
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
		return emptyState(ctx, "table", "order.no_order", "order.no_order_help", widgets.Action{ID: "to-floor", Label: msg("order.to_floor"), Href: "/floor"})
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
	onPane := func(id string) h.Item {
		return css1(rx.Not(rx.Eq(o.pane.Get, id)), paneHide)
	}
	tbl := func(t *rx.Track) TableView { v, _ := st.Tables.Get(t, o.table); return v }
	return h.Div(pageFit,
		h.Div(tableHead,
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: testID("back-floor")}, Label: msg("order.to_floor"), Variant: kit.Ghost, Href: "/floor", Leading: func(ctx context.Context) h.Node { return backIcon(ctx) }}),
			h.H1(tableTitle, h.TestID("table-title"), h.Text(func(t *rx.Track) string { return tbl(t).Name })),
			widgets.Badge(ctx, widgets.BadgeOpts{Label: live(func(t *rx.Track) string { return i18n.BindT(ctx, "status."+tbl(t).Status.Key())(t) })}),
			h.Span(muted, h.Text(func(t *rx.Track) string {
				v := tbl(t)
				return i18n.BindPlural(ctx, "covers", func(*rx.Track) float64 { return float64(v.Covers) })(t) + " · " + st.StaffName(v.Server)
			})),
			h.Div(spacer),
			button(ctx, "repeat-round", kit.Secondary, msg("order.repeat"), "redo", o.repeat)),
		h.Div(paneSwitch, kit.Segmented(ctx, kit.SegmentedOpts{Common: kit.Common{Attrs: []h.Item{blockWide}}, Label: msg("order.panes"), Value: o.pane, Options: []kit.Option{
			{Value: "menu", Label: msg("menu.title"), Attrs: testID("pane-menu")},
			{Value: "order", Label: msg("order.title"), Attrs: testID("pane-order")}}})),
		h.Div(tableCols,
			h.Div(colScroll, onPane("menu"), o.menu.render(ctx)),
			h.Div(shrinkable, onPane("order"), o.sidebar(ctx))),
		o.mods.render(ctx), o.edit.render(ctx))
}

func (o *orderScreen) repeat() {
	oid := o.orderID()
	if o.st.Undoable(oid, "repeat", func(w *pos.World) error { _, err := w.RepeatRound(oid); return err }) {
		o.st.Notify("order.repeated", "")
	}
}

func (o *orderScreen) sidebar(ctx context.Context) h.Node {
	seatOptions := func() []kit.Option {
		n := o.order(rx.Untracked()).Covers
		out := make([]kit.Option, 0, n+1)
		for i := 0; i <= n; i++ {
			label := msg("order.shared")
			if i > 0 {
				label = kit.Lit(strconv.Itoa(i))
			}
			out = append(out, kit.Option{Value: strconv.Itoa(i), Label: label, Attrs: testID("seat-" + strconv.Itoa(i))})
		}
		return out
	}
	seatSel := mirror(ctx, func(t *rx.Track) string { return strconv.Itoa(o.seat.Get(t)) }, func(v string) { n, _ := strconv.Atoi(v); o.seat.Set(n) })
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
		courses = append(courses, anim.If(func(t *rx.Track) bool { return len(lines(t)) > 0 }, riseTrans, func(ctx context.Context) h.Node {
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
					anim.If(held, popTrans, func(context.Context) h.Node {
						return kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("fire-" + strconv.Itoa(c))}, Label: msg("order.fire"), Variant: kit.Primary, Leading: glyph("fire"), OnClick: func() {
							oid := o.orderID()
							o.st.Undoable(oid, "fire", func(w *pos.World) error { return w.Fire(oid, c) })
						}})
					})),
				h.Div(h.Role("list"), h.ForSlice(lines, func(l pos.Line) int { return l.ID }, eqLine,
					func(ctx context.Context, row rx.Read[pos.Line], _ rx.Read[int]) h.Node { return o.lineRow(ctx, row) })))
		}))
	}
	return h.Section(orderCol, h.TestID("order-panel"), h.BindAttr("aria-label", i18n.BindT(ctx, "order.title")),
		h.Div(paneHead,
			h.Div(paneLabel, tr(ctx, "order.ordering_for")),
			kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("order.seat_pick"), Value: seatSel, Options: seatOptions(), Wrap: true})),
		h.Div(orderScroll, h.TestID("order-lines"),
			anim.If(func(t *rx.Track) bool { return len(o.order(t).Lines) == 0 }, fadeTrans, func(context.Context) h.Node {
				return h.Div(emptyNote, icon("note", emptyGlyph), tr(ctx, "order.empty"))
			}),
			h.Fragment(courses...),
			o.noteField(ctx)),
		h.Div(orderFoot, o.totals(ctx), o.actions(ctx)))
}

func (o *orderScreen) totals(ctx context.Context) h.Node {
	st := o.st
	tot := rx.NewMemoEqual(ctx, func(a, b pos.Totals) bool { return a == b }, func(t *rx.Track) pos.Totals { return st.Totals(o.order(t)) })
	row := func(key string, f func(pos.Totals) moneyAmount, show func(pos.Totals) bool) h.Node {
		return anim.If(func(t *rx.Track) bool { return show(tot.Get(t)) }, collapseTrans, func(context.Context) h.Node {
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
	return h.Div(colFlex,
		h.Div(wrapRow,
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Attrs: testID("hold-toggle")}, Label: msg("order.hold"), Variant: kit.Secondary, Leading: glyph("pause"), Pressed: held,
				OnClick: func() {
					oid, cur := o.orderID(), o.order(rx.Untracked()).Hold
					st.Undoable(oid, "hold", func(w *pos.World) error { return w.HoldCourses(oid, !cur) })
				}}),
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Disabled: func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }, Attrs: testID("discount-open")},
				Label: msg("order.discount"), Variant: kit.Secondary, Leading: glyph("star"), OnClick: o.edit.openDiscount})),
		h.Div(rowFlex,
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeLg, Disabled: rx.Eq(pending, 0), Attrs: append(testID("send"), growItem)}, Variant: kit.Primary, Leading: glyph("flame"), OnClick: o.send,
				Label: live(func(t *rx.Track) string {
					n := pending(t)
					if n == 0 {
						return tt(ctx, t, "order.nothing_to_send")
					}
					return i18n.BindPlural(ctx, "send_items", func(*rx.Track) float64 { return float64(n) })(t)
				})}),
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeLg, Attrs: testID("to-bill")}, Label: msg("order.bill"), Variant: kit.Secondary, Leading: glyph("receipt"), Href: "/tables/" + strconv.Itoa(o.table) + "/bill"})))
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
		appear, anim.Replay(func(t *rx.Track) pos.LineState { return row.Get(t).State }, flashLine),
		css1(func(t *rx.Track) bool { return row.Get(t).State == pos.LineVoid }, lineVoid),
		h.Div(h.IfElse(draft, func(context.Context) h.Node {
			return qtyControl(ctx, func(t *rx.Track) int { return row.Get(t).Qty }, func(n int) {
				st.Undoable(oid, "qty", func(w *pos.World) error { return w.SetQty(oid, l.ID, n) })
			})
		}, func(context.Context) h.Node {
			return h.Span(qtyCell, h.Text(func(t *rx.Track) string { return strconv.Itoa(row.Get(t).Qty) + "×" }))
		})),
		h.Div(lineHead, dishThumb(st, l.Item, art30, artTile3), h.Div(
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
			widgets.Badge(ctx, widgets.BadgeOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("state-" + strconv.Itoa(l.ID))},
				Label: live(func(t *rx.Track) string { return i18n.BindT(ctx, "line."+lineStateKey[row.Get(t).State])(t) })}))),
		h.Div(endColumn,
			h.Span(mono, weight800, h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return row.Get(t).Unit * moneyAmount(row.Get(t).Qty) }))),
			kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, AriaLabel: msg("order.edit_line"), Attrs: testID("edit-" + strconv.Itoa(l.ID))}, Label: msg("action.edit"), Variant: kit.Ghost,
				Leading: glyph("note"), OnClick: func() { o.edit.open(l.ID) }})))
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

// noteField is the table note. Pasting a list into it adds one entry per line,
// so a typed-up allergy list or a chat message becomes a tidy note; the paste
// is taken over because a text field would flatten the lines into one run.
func (o *orderScreen) noteField(ctx context.Context) h.Node {
	note := mirror(ctx, func(t *rx.Track) string { return o.order(t).Note }, func(v string) {
		oid := o.orderID()
		o.st.Do(func(w *pos.World) error { return w.SetNote(oid, v) })
	})
	paste := h.OnPaste(func(e h.Event) {
		items := parsePastedList(e.DataText())
		if len(items) == 0 {
			return
		}
		note.Set(appendNote(note.Peek(), items, 120))
		a11y.Announce(ctx, i18n.T(ctx, "order.paste_done", i18n.Int("n", len(items))), a11y.Polite)
	}, h.Prevent())
	return h.Div(paste,
		kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "order-note", Attrs: testID("order-note"), Description: msg("order.paste_hint")}, Label: msg("order.table_note"), MaxLength: 120, Autocomplete: "off", Value: note}))
}
