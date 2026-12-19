package restaurant

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

var (
	warnBox   = sx("display: flex; gap: var(--s3); align-items: flex-start; padding: var(--s3) var(--s4); border-radius: var(--r2); background: var(--warn-tint); border: 1px solid var(--warn); color: var(--ink); font-weight: 600")
	billCols  = sx("display: grid; grid-template-columns: minmax(0, 380px) minmax(0, 1fr); gap: var(--s5); align-items: start", tablet("grid-template-columns: minmax(0, 1fr)"))
	receipt   = sx("background: var(--paper); color: var(--paper-ink); border-radius: 4px; padding: var(--s5) var(--s4); box-shadow: var(--shadow-2); font-family: var(--font-mono); font-size: 13.5px; line-height: 1.45; display: flex; flex-direction: column; gap: var(--s3)", css.Media("print", css.RawDecl("box-shadow", "none")))
	rcHead    = sx("text-align: center; border-bottom: 2px dashed rgba(0,0,0,0.45); padding-bottom: var(--s3)")
	rcBrand   = sx("font-family: var(--font-display); font-size: 26px; font-weight: 700; letter-spacing: 0.04em")
	rcLine    = sx("display: grid; grid-template-columns: 30px minmax(0, 1fr) auto; gap: 0 var(--s2); align-items: baseline")
	rcSub     = sx("grid-column: 2 / -1; font-size: 12px; opacity: 0.75")
	rcTotals  = sx("border-top: 2px dashed rgba(0,0,0,0.45); padding-top: var(--s3); display: flex; flex-direction: column; gap: 2px")
	rcRow     = sx("display: flex; justify-content: space-between; gap: var(--s3)")
	rcTotal   = sx("display: flex; justify-content: space-between; font-size: 20px; font-weight: 800; padding-top: 4px")
	payPanel  = sx("display: flex; flex-direction: column; gap: var(--s4)", css.Media("print", css.RawDecl("display", "none")))
	checkCard = sx("display: flex; align-items: center; gap: var(--s3); text-align: start; padding: var(--s3) var(--s4); border-radius: var(--r3); border: 1.5px solid var(--line-strong); background: var(--surface); color: var(--ink); font: inherit; cursor: pointer; width: 100%", focusRing,
		ariaPressed("border-color: var(--accent); box-shadow: inset 0 0 0 1px var(--accent); background: var(--accent-tint)"))
	checkPaid = sx("opacity: 0.7")
	panelBox  = sx("padding: var(--s4); display: flex; flex-direction: column; gap: var(--s3)", card)
	boxTitle  = sx("font-size: 14px; font-weight: 800; color: var(--ink-2)")
	bigFigure = sx("font-family: var(--font-display); font-size: 34px; font-weight: 700; line-height: 1.05")
	statusBox = sx("display: flex; gap: var(--s3); align-items: center; padding: var(--s3) var(--s4); border-radius: var(--r2); border: 1.5px solid var(--line-strong); font-weight: 700; background: var(--surface-2)")
	statusOK  = sx("border-color: var(--ok); background: var(--ok-tint); color: var(--ok)")
	statusBad = sx("border-color: var(--danger); background: var(--danger-tint); color: var(--danger)")
)

// billScreen is the billing and payment flow for one table.
type billScreen struct {
	ctx   context.Context
	st    *Store
	table int
	bill  *rx.Memo[pos.Bill]
	order func(t *rx.Track) pos.Order

	active   *rx.Signal[int]
	tipPct   *rx.Signal[int]
	tipOther *rx.Signal[string]
	applied  *rx.Signal[string]
	tender   *rx.Signal[string]
	tendered *rx.Signal[string]
	evenN    *rx.Signal[int]
	groupOf  *rx.Signal[map[int]int]
	groupK   *rx.Signal[int]
	reason   *rx.Signal[string]

	term    *rx.Action[termReq, termResult]
	attempt int
	outcome *rx.Signal[string]

	itemsDlg, reopenDlg *a11y.Dialog
}

// billPage is the billing screen: itemised receipt on one side, splitting,
// tips and tenders on the other.
func billPage(ctx context.Context, rc *router.Context) h.Node {
	st := useStore(ctx)
	id, _ := strconv.Atoi(rc.PeekPathValue("id"))
	return h.IfElse(func(t *rx.Track) bool { _, ok := st.OrderOf(t, id); return ok }, func(ctx context.Context) h.Node {
		return newBillScreen(ctx, st, id).render(ctx)
	}, func(context.Context) h.Node {
		return h.Div(emptyBox, icon("receipt", sx("width: 40px; height: 40px")), h.H1(pageTitle, tr(ctx, "order.no_order")),
			router.Link("/floor", btnPrimary, tr(ctx, "order.to_floor")))
	})
}

func newBillScreen(ctx context.Context, st *Store, table int) *billScreen {
	b := &billScreen{ctx: ctx, st: st, table: table,
		active: rx.New(0), tipPct: rx.New(-1), tipOther: rx.New(""), applied: rx.New(""), tender: rx.New("cash"), tendered: rx.New(""),
		evenN: rx.New(2), groupOf: newValue(map[int]int{}), groupK: rx.New(2), reason: rx.New(""), outcome: rx.New("auto"),
		itemsDlg:  a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		reopenDlg: a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true})}
	b.order = func(t *rx.Track) pos.Order { o, _ := st.OrderOf(t, table); return o }
	b.bill = rx.NewMemoEqual(ctx, func(pos.Bill, pos.Bill) bool { return false }, func(t *rx.Track) pos.Bill {
		st.Settings.Get(t)
		o := b.order(t)
		if o.ID == 0 {
			return pos.Bill{}
		}
		return st.W.Bill(o.ID)
	})
	b.initTerminal(ctx)
	return b
}

func (b *billScreen) check(t *rx.Track) (pos.Check, bool) {
	bill := b.bill.Get(t)
	want := b.active.Get(t)
	for _, c := range bill.Checks {
		if c.ID == want {
			return c, true
		}
	}
	for _, c := range bill.Checks {
		if c.Left() > 0 {
			return c, true
		}
	}
	return pos.Check{}, false
}

func (b *billScreen) render(ctx context.Context) h.Node {
	paid := func(t *rx.Track) bool { return b.order(t).Paid }
	billing := func(t *rx.Track) bool { return b.order(t).Billing }
	return h.Div(h.TestID("bill-page"),
		router.Link("/tables/"+strconv.Itoa(b.table), crumb, noPrint, backIcon(ctx), tr(ctx, "bill.back_order")),
		h.Div(tableHead, noPrint,
			h.H1(tableTitle, h.Text(func(t *rx.Track) string { return b.order(t).TableName })),
			h.Span(chip, h.Text(func(t *rx.Track) string {
				if paid(t) {
					return i18n.BindT(ctx, "status.paid")(t)
				}
				if !billing(t) {
					if tb, ok := b.st.Tables.Get(t, b.table); ok {
						return tt(ctx, t, "status."+tb.Status.Key())
					}
				}
				return tt(ctx, t, "status.bill")
			}))),
		h.Div(billCols,
			b.receipt(ctx),
			h.IfElse(billing, func(ctx context.Context) h.Node {
				return h.IfElse(paid, func(ctx context.Context) h.Node { return b.settled(ctx) }, func(ctx context.Context) h.Node { return b.payment(ctx) })
			}, func(context.Context) h.Node {
				return b.requestPanel(ctx)
			})),
		b.itemsDialog(ctx), b.reopenDialog(ctx))
}

// ---- receipt ----

func (b *billScreen) receipt(ctx context.Context) h.Node {
	st := b.st
	opts := intl.DateTimeOptions{DateStyle: "medium", TimeStyle: "short", TimeZone: "UTC"}
	lines := func(t *rx.Track) []pos.Line {
		var out []pos.Line
		for _, l := range b.order(t).Lines {
			if l.State != pos.LineVoid {
				out = append(out, l)
			}
		}
		return out
	}
	tot := func(t *rx.Track) pos.Totals { return b.bill.Get(t).Totals }
	row := func(key string, f func(pos.Totals) moneyAmount, show func(pos.Totals) bool, id string) h.Node {
		return h.If(func(t *rx.Track) bool { return show(tot(t)) }, func(context.Context) h.Node {
			return h.Div(rcRow, h.TestID(id), tr(ctx, key), h.Span(h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return f(tot(t)) }))))
		})
	}
	return h.Section(receipt, h.TestID("receipt"), h.BindAttr("aria-label", i18n.BindT(ctx, "bill.receipt")),
		h.Div(rcHead, h.Div(rcBrand, tr(ctx, "app.restaurant")),
			h.Div(h.Text(func(t *rx.Track) string {
				o := b.order(t)
				return tt(ctx, t, "bill.receipt_for", i18n.Str("table", o.TableName), i18n.Str("server", st.StaffName(o.Server)))
			})),
			h.Div(h.Text(i18n.BindDateTime(ctx, func(t *rx.Track) time.Time { return time.Unix(st.Clock.Get(t), 0).UTC() }, opts)), h.Text(func(t *rx.Track) string { return " · " + i18n.BindT(ctx, "bill.sim_time")(t) }))),
		h.Div(colFlex, sx("gap: var(--s2)"), h.ForSlice(lines, func(l pos.Line) int { return l.ID }, eqLine,
			func(ctx context.Context, row rx.Read[pos.Line], _ rx.Read[int]) h.Node {
				l := row.Peek()
				return h.Div(rcLine, h.Span(h.Text(func(t *rx.Track) string { return strconv.Itoa(row.Get(t).Qty) + "×" })),
					h.Span(h.Text(func(t *rx.Track) string { return st.ItemName(t, l.Item) })),
					h.Span(h.Text(func(t *rx.Track) string {
						v := row.Get(t)
						if v.Comp {
							return tt(ctx, t, "order.comped")
						}
						return st.MoneyAt(t, v.Unit*moneyAmount(v.Qty))
					})),
					h.If(func(t *rx.Track) bool { return st.LineModifiers(t, row.Get(t).Sel) != "" }, func(context.Context) h.Node {
						return h.Span(rcSub, h.Text(func(t *rx.Track) string { return st.LineModifiers(t, row.Get(t).Sel) }))
					}))
			})),
		h.Div(rcTotals,
			row("bill.items", func(t pos.Totals) moneyAmount { return t.Items }, func(pos.Totals) bool { return true }, "rc-items"),
			row("bill.discount", func(t pos.Totals) moneyAmount { return -t.Discount }, func(t pos.Totals) bool { return t.Discount != 0 }, "rc-discount"),
			row("bill.service", func(t pos.Totals) moneyAmount { return t.Service }, func(t pos.Totals) bool { return t.Service != 0 }, "rc-service"),
			h.Div(rcRow, h.TestID("rc-tax"), h.Text(func(t *rx.Track) string {
				if st.Settings.Get(t).TaxInclusive {
					return i18n.BindT(ctx, "bill.tax_incl")(t)
				}
				return i18n.BindT(ctx, "bill.tax")(t)
			}), h.Span(h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return tot(t).Tax })))),
			h.Div(rcTotal, tr(ctx, "bill.total"), h.Span(h.TestID("bill-total"), h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return tot(t).Total })))),
			h.Div(sx("text-align: center; margin-top: var(--s3); font-size: 12px; opacity: 0.75"), tr(ctx, "bill.thanks"))),
		h.Div(noPrint, wrapRow, sx("justify-content: center"),
			h.Button(btnBase, h.Type("button"), h.TestID("print"), icon("print"), tr(ctx, "bill.print"), h.Click(printPage))))
}

// ---- splitting and the check list ----

func (b *billScreen) splitControls(ctx context.Context) h.Node {
	st := b.st
	mode := func(t *rx.Track) string {
		m := b.order(t).Split.Mode
		if m == "" {
			return "whole"
		}
		return m
	}
	set := func(s pos.Split) {
		oid := b.order(rx.Untracked()).ID
		b.active.Set(0)
		st.Undoable(oid, "split", func(w *pos.World) error { return w.SetSplit(oid, s) })
	}
	locked := func(t *rx.Track) bool { o := b.order(t); return o.HasPayments() || o.Paid }
	seg := func(id string, onClick func()) h.Node {
		return h.Button(btnSegment, h.Type("button"), h.TestID("split-"+id), h.DisabledIf(locked),
			h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return mode(t) == id })), h.Click(onClick), tr(ctx, "split."+id))
	}
	return h.Div(panelBox, h.TestID("split-box"),
		h.Div(boxTitle, tr(ctx, "split.title")),
		h.Div(sx("display: flex; border: 1px solid var(--line-strong); border-radius: var(--r2); overflow: hidden; flex-wrap: wrap"), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "split.title")),
			seg("whole", func() { set(pos.Split{Mode: "whole"}) }),
			seg("seat", func() { set(pos.Split{Mode: "seat"}) }),
			seg("even", func() { set(pos.Split{Mode: "even", N: b.evenN.Peek()}) }),
			seg("items", func() { b.openItems() })),
		h.If(func(t *rx.Track) bool { return mode(t) == "even" }, func(context.Context) h.Node {
			return h.Div(rowFlex, h.Span(strong, tr(ctx, "split.ways")),
				qtyControl(ctx, b.evenN.Get, func(n int) {
					n = max(2, min(n, 20))
					b.evenN.Set(n)
					set(pos.Split{Mode: "even", N: n})
				}))
		}))
}

func (b *billScreen) checkList(ctx context.Context) h.Node {
	st := b.st
	checks := func(t *rx.Track) []pos.Check { return b.bill.Get(t).Checks }
	return h.Div(colFlex, sx("gap: var(--s2)"), h.TestID("checks"), h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "split.checks")),
		h.ForSlice(checks, func(c pos.Check) int { return c.ID }, func(a, c pos.Check) bool {
			return a.ID == c.ID && a.Due == c.Due && a.Paid == c.Paid && a.Seat == c.Seat
		},
			func(ctx context.Context, row rx.Read[pos.Check], _ rx.Read[int]) h.Node {
				c0 := row.Peek()
				name := func(t *rx.Track) string {
					c := row.Get(t)
					if c.Seat > 0 {
						return tt(ctx, t, "order.seat_n", i18n.Int("n", c.Seat))
					}
					return tt(ctx, t, "split.check_n", i18n.Int("n", c.ID))
				}
				return h.Button(checkCard, h.Type("button"), h.TestID("check-"+strconv.Itoa(c0.ID)),
					css1(func(t *rx.Track) bool { return row.Get(t).Left() == 0 }, checkPaid),
					h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { c, ok := b.check(t); return ok && c.ID == c0.ID })),
					h.Click(func() { b.active.Set(c0.ID); b.applied.Set("") }),
					h.Span(strong, h.Text(name)),
					h.Div(spacer),
					h.Span(h.Text(func(t *rx.Track) string {
						c := row.Get(t)
						if c.Left() == 0 {
							return tt(ctx, t, "split.settled")
						}
						return tt(ctx, t, "split.left", i18n.Str("amount", st.MoneyAt(t, c.Left())))
					})),
					h.Span(mono, sx("font-weight: 800; min-width: 84px; text-align: end"), h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { return row.Get(t).Due }))))
			}))
}

// openItems prepares the by-items split dialog with every line on check 1.
func (b *billScreen) openItems() {
	m := map[int]int{}
	for _, l := range b.order(rx.Untracked()).Lines {
		if l.State != pos.LineVoid {
			m[l.ID] = 1
		}
	}
	b.groupOf.Set(m)
	b.groupK.Set(2)
	b.itemsDlg.Show()
}

func (b *billScreen) itemsDialog(ctx context.Context) h.Node {
	st := b.st
	lines := func(t *rx.Track) []pos.Line {
		var out []pos.Line
		for _, l := range b.order(t).Lines {
			if l.State != pos.LineVoid {
				out = append(out, l)
			}
		}
		return out
	}
	apply := func() {
		k, m := b.groupK.Peek(), b.groupOf.Peek()
		groups := make([][]int, k)
		for _, l := range b.order(rx.Untracked()).Lines {
			if g, ok := m[l.ID]; ok && g >= 1 && g <= k {
				groups[g-1] = append(groups[g-1], l.ID)
			}
		}
		oid := b.order(rx.Untracked()).ID
		b.active.Set(0)
		if st.Undoable(oid, "split", func(w *pos.World) error { return w.SetSplit(oid, pos.Split{Mode: "items", N: k, Groups: groups}) }) {
			b.itemsDlg.Close()
		}
	}
	return modal(ctx, b.itemsDlg, i18n.BindT(ctx, "split.items_title"), false, func(ctx context.Context) h.Node {
		return h.Div(colFlex, h.TestID("items-dialog"), h.P(muted, tr(ctx, "split.items_help")),
			h.Div(rowFlex, h.Span(strong, tr(ctx, "split.checks_count")), qtyControl(ctx, b.groupK.Get, func(n int) { b.groupK.Set(max(2, min(n, 6))) })),
			h.Div(colFlex, sx("gap: var(--s2)"), h.ForSlice(lines, func(l pos.Line) int { return l.ID }, eqLine, func(ctx context.Context, row rx.Read[pos.Line], _ rx.Read[int]) h.Node {
				l := row.Peek()
				return h.Div(rowFlex, h.Span(sx("flex: 1"), h.Text(func(t *rx.Track) string { return strconv.Itoa(row.Get(t).Qty) + "× " + st.ItemName(t, l.Item) })),
					h.Div(rowFlex, sx("gap: var(--s1)"), h.Role("radiogroup"), h.ForValues(func(t *rx.Track) []int {
						out := make([]int, b.groupK.Get(t))
						for i := range out {
							out[i] = i + 1
						}
						return out
					}, func(ctx context.Context, g int) h.Node {
						return h.Button(seatBtn, h.Type("button"), h.TestID("assign-"+strconv.Itoa(l.ID)+"-"+strconv.Itoa(g)), h.Role("radio"),
							h.BindAttr("aria-checked", boolStr(func(t *rx.Track) bool { return b.groupOf.Get(t)[l.ID] == g })),
							h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return b.groupOf.Get(t)[l.ID] == g })),
							h.Click(func() {
								m := map[int]int{}
								for k, v := range b.groupOf.Peek() {
									m[k] = v
								}
								m[l.ID] = g
								b.groupOf.Set(m)
							}), h.T(strconv.Itoa(g)))
					})))
			})),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(b.itemsDlg.Close), tr(ctx, "action.cancel")),
				h.Button(btnPrimary, h.Type("button"), h.TestID("items-apply"), h.Click(apply), tr(ctx, "split.apply"))))
	})
}

// requestPanel previews the bill without changing the table. Asking for the
// bill is its own action, and it warns first when items are unsent or still
// being prepared.
func (b *billScreen) requestPanel(ctx context.Context) h.Node {
	count := func(states ...pos.LineState) rx.Getter[float64] {
		return func(t *rx.Track) float64 {
			n := 0
			for _, l := range b.order(t).Lines {
				for _, s := range states {
					if l.State == s {
						n += l.Qty
					}
				}
			}
			return float64(n)
		}
	}
	unsent, unserved := count(pos.LineDraft), count(pos.LineHeld, pos.LineFired)
	warn := func(id string, n rx.Getter[float64], key string) h.Node {
		return h.If(func(t *rx.Track) bool { return n(t) > 0 }, func(context.Context) h.Node {
			return h.Div(warnBox, h.TestID(id), h.Role("alert"), icon("alert", sx("width: 20px; height: 20px; flex: none")), h.Text(i18n.BindPlural(ctx, key, n)))
		})
	}
	request := func() {
		oid := b.order(rx.Untracked()).ID
		b.st.Undoable(oid, "bill", func(w *pos.World) error { return w.RequestBill(oid) })
	}
	return h.Div(payPanel, h.TestID("bill-request"),
		h.H2(sx("font-size: 18px; font-weight: 800"), tr(ctx, "bill.request_title")),
		h.P(muted, tr(ctx, "bill.request_help")),
		warn("warn-unsent", unsent, "bill.warn_unsent"),
		warn("warn-unserved", unserved, "bill.warn_unserved"),
		h.Div(wrapRow,
			h.Button(btnPrimary, h.Type("button"), h.TestID("request-bill"), icon("receipt"), h.DisabledIf(func(t *rx.Track) bool { return unsent(t) > 0 }),
				h.Text(func(t *rx.Track) string {
					if unserved(t) > 0 {
						return i18n.BindT(ctx, "bill.request_anyway")(t)
					}
					return i18n.BindT(ctx, "bill.request")(t)
				}), h.Click(request)),
			router.Link("/tables/"+strconv.Itoa(b.table), btnBase, tr(ctx, "bill.back_order"))))
}
