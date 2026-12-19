package restaurant

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Terminal timings of the simulated card terminal. They are variables so tests
// can run the flow without waiting.
var (
	terminalLatency = 1400 * time.Millisecond
	terminalTimeout = 3500 * time.Millisecond
)

// termReq is one charge sent to the simulated card terminal.
type termReq struct {
	Check   int
	Applied moneyAmount
	Tip     moneyAmount
	Mode    string
	Attempt int
}

// termResult is an approved charge.
type termResult struct {
	termReq
	Ref string
}

var errDeclined = errors.New("declined")
var errTerminalTimeout = errors.New("timeout")

// initTerminal wires the simulated terminal: an action that waits like a real
// terminal would, and a watcher that records the payment once it is approved.
// No card data exists anywhere in this app.
func (b *billScreen) initTerminal(ctx context.Context) {
	b.term = rx.NewAction(ctx, func(ctx context.Context, in termReq) (termResult, error) {
		wait := func(d time.Duration) error {
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		mode := in.Mode
		if mode == "auto" {
			switch seed := b.order(rx.Untracked()).ID + in.Attempt; {
			case seed%7 == 0:
				mode = "decline"
			case seed%13 == 0:
				mode = "timeout"
			default:
				mode = "approve"
			}
		}
		if mode == "timeout" {
			if err := wait(terminalTimeout); err != nil {
				return termResult{}, err
			}
			return termResult{}, errTerminalTimeout
		}
		if err := wait(terminalLatency); err != nil {
			return termResult{}, err
		}
		if mode == "decline" {
			return termResult{}, errDeclined
		}
		return termResult{termReq: in, Ref: "SIM-" + strconv.Itoa(1000+(b.order(rx.Untracked()).ID*37+in.Attempt*11)%9000)}, nil
	})
	rx.WatchSync(ctx, func(t *rx.Track) {
		res, ok := b.term.Data(t)
		if !ok {
			return
		}
		b.term.Reset()
		b.record(pos.PayReq{Check: res.Check, Tender: pos.Card, Applied: res.Applied, Tip: res.Tip, Ref: res.Ref})
	})
}

// record applies a payment to the order and resets the entry fields.
func (b *billScreen) record(r pos.PayReq) {
	oid := b.order(rx.Untracked()).ID
	if b.st.Do(func(w *pos.World) error { _, err := w.Pay(oid, r); return err }) {
		b.applied.Set("")
		b.tendered.Set("")
		b.tipPct.Set(-1)
		b.tipOther.Set("")
		a11y.Announce(b.ctx, i18n.T(b.ctx, "pay.recorded", i18n.Str("amount", b.st.Money(r.Applied+r.Tip))), a11y.Polite)
	}
}

func (b *billScreen) currency(t *rx.Track) money.Currency {
	return money.CurrencyByCode(b.st.Settings.Get(t).Currency)
}

// appliedAmount is what this payment settles: the whole remaining balance of
// the check unless a smaller amount was typed (a partial payment).
func (b *billScreen) appliedAmount(t *rx.Track) (moneyAmount, string) {
	c, ok := b.check(t)
	if !ok {
		return 0, "err.no_check"
	}
	s := b.applied.Get(t)
	if s == "" {
		return c.Left(), ""
	}
	a, ok := b.currency(t).Parse(s)
	if !ok || a <= 0 || a > c.Left() {
		return 0, "err.amount"
	}
	return a, ""
}

// tipAmount is the tip for this payment: a percentage of the tip base, scaled
// to the share of the bill being paid, or a typed amount.
func (b *billScreen) tipAmount(t *rx.Track) (moneyAmount, string) {
	tot := b.bill.Get(t).Totals
	applied, _ := b.appliedAmount(t)
	if p := b.tipPct.Get(t); p >= 0 {
		if tot.Total == 0 {
			return 0, ""
		}
		return pos.TipAmount(applied.MulDiv(int64(tot.TipBase), int64(tot.Total)), p), ""
	}
	s := b.tipOther.Get(t)
	if s == "" {
		return 0, ""
	}
	a, ok := b.currency(t).Parse(s)
	if !ok || a > tot.Total {
		return 0, "err.tip"
	}
	return a, ""
}

// problem is the first thing stopping the payment, as a message key.
func (b *billScreen) problem(t *rx.Track) string {
	if _, k := b.appliedAmount(t); k != "" {
		return k
	}
	if _, k := b.tipAmount(t); k != "" {
		return k
	}
	if b.tender.Get(t) == "cash" {
		applied, _ := b.appliedAmount(t)
		tip, _ := b.tipAmount(t)
		got, ok := b.currency(t).Parse(b.tendered.Get(t))
		if !ok || got < applied+tip {
			return "err.tendered_short"
		}
	}
	return ""
}

func (b *billScreen) pay() {
	t := rx.Untracked()
	if b.problem(t) != "" {
		return
	}
	c, _ := b.check(t)
	applied, _ := b.appliedAmount(t)
	tip, _ := b.tipAmount(t)
	if b.tender.Peek() == "card" {
		b.attempt++
		b.term.Submit(termReq{Check: c.ID, Applied: applied, Tip: tip, Mode: b.outcome.Peek(), Attempt: b.attempt})
		return
	}
	got, _ := b.currency(t).Parse(b.tendered.Peek())
	b.record(pos.PayReq{Check: c.ID, Tender: pos.Cash, Applied: applied, Tip: tip, Tendered: got})
}

func (b *billScreen) payment(ctx context.Context) h.Node {
	return h.Div(payPanel, h.TestID("payment"), b.splitControls(ctx), b.checkList(ctx), b.tipBox(ctx), b.tenderBox(ctx))
}

func (b *billScreen) tipBox(ctx context.Context) h.Node {
	st := b.st
	presets := func(t *rx.Track) []int { return st.Settings.Get(t).TipPresets }
	basis := func(t *rx.Track) string {
		if st.Settings.Get(t).TipOnTotal {
			return i18n.BindT(ctx, "tip.on_total")(t)
		}
		return i18n.BindT(ctx, "tip.on_subtotal")(t)
	}
	return h.Div(panelBox, h.TestID("tip-box"),
		h.Div(boxTitle, tr(ctx, "tip.title")),
		h.Div(h.Aria("live", "polite"), sx("font-size: 13px; color: var(--ink-2); font-weight: 600"), h.Text(func(t *rx.Track) string {
			return basis(t) + " " + st.MoneyAt(t, b.bill.Get(t).TipBase)
		})),
		h.Div(wrapRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "tip.title")),
			h.Button(btnToggle, h.Type("button"), h.TestID("tip-none"), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return b.tipPct.Get(t) < 0 && b.tipOther.Get(t) == "" })),
				h.Click(func() { b.tipPct.Set(-1); b.tipOther.Set("") }), tr(ctx, "tip.none")),
			h.ForValues(presets, func(ctx context.Context, p int) h.Node {
				return h.Button(btnToggle, h.Type("button"), h.TestID("tip-"+strconv.Itoa(p)), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return b.tipPct.Get(t) == p })),
					h.Click(func() { b.tipPct.Set(p); b.tipOther.Set("") }), h.T(strconv.Itoa(p)+"%"))
			})),
		h.Div(field, h.Label(h.HtmlFor("tip-custom"), tr(ctx, "tip.custom")),
			h.Input(input, h.ID("tip-custom"), h.Type("text"), h.TestID("tip-custom"), h.Attr("inputmode", "decimal"), h.Attr("autocomplete", "off"),
				h.BindAttr("aria-invalid", boolStr(func(t *rx.Track) bool { _, k := b.tipAmount(t); return k != "" })),
				h.BindValue(b.tipOther), h.On("input", func(h.Event) { b.tipPct.Set(-1) }))),
		h.Div(fieldError, h.Role("alert"), h.Text(func(t *rx.Track) string {
			if _, k := b.tipAmount(t); k != "" {
				return i18n.BindT(ctx, k)(t)
			}
			return ""
		})),
		h.Div(rcRow, sx("font-weight: 700"), tr(ctx, "tip.amount"), h.Span(h.TestID("tip-amount"), h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { a, _ := b.tipAmount(t); return a })))))
}

func (b *billScreen) tenderBox(ctx context.Context) h.Node {
	st := b.st
	tab := func(id string) h.Node {
		return h.Button(btnSegment, h.Type("button"), h.TestID("tender-"+id), h.Role("tab"), h.BindAttr("aria-selected", boolStr(func(t *rx.Track) bool { return b.tender.Get(t) == id })),
			h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return b.tender.Get(t) == id })),
			h.Click(func() { b.tender.Set(id) }), icon(id), tr(ctx, "tender."+id))
	}
	due := func(t *rx.Track) moneyAmount {
		a, _ := b.appliedAmount(t)
		tip, _ := b.tipAmount(t)
		return a + tip
	}
	quick := func(t *rx.Track) []moneyAmount {
		d := due(t)
		cur := b.currency(t)
		unit := moneyAmount(1)
		for i := 0; i < cur.Digits; i++ {
			unit *= 10
		}
		seen := map[moneyAmount]bool{d: true}
		out := []moneyAmount{d}
		for _, step := range []moneyAmount{5, 10, 20, 50, 100} {
			v := (d + step*unit - 1) / (step * unit) * (step * unit)
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		return out
	}
	change := func(t *rx.Track) moneyAmount {
		got, ok := b.currency(t).Parse(b.tendered.Get(t))
		if !ok || got < due(t) {
			return 0
		}
		return got - due(t)
	}
	return h.Div(panelBox, h.TestID("tender-box"),
		h.Div(boxTitle, tr(ctx, "tender.title")),
		h.Div(sx("display: flex; border: 1px solid var(--line-strong); border-radius: var(--r2); overflow: hidden"), h.Role("tablist"), tab("cash"), tab("card")),
		h.Div(field, h.Label(h.HtmlFor("apply-amt"), tr(ctx, "pay.apply")),
			h.Input(input, h.ID("apply-amt"), h.Type("text"), h.TestID("apply-amt"), h.Attr("inputmode", "decimal"), h.Attr("autocomplete", "off"),
				h.BindAttr("placeholder", func(t *rx.Track) string { c, _ := b.check(t); return st.MoneyAt(t, c.Left()) }), h.BindValue(b.applied)),
			h.Div(sx("font-size: 12.5px; color: var(--ink-3); font-weight: 500"), tr(ctx, "pay.apply_hint"))),
		h.Div(fieldError, h.Role("alert"), h.Text(func(t *rx.Track) string {
			if _, k := b.appliedAmount(t); k != "" {
				return i18n.BindT(ctx, k)(t)
			}
			return ""
		})),
		h.Div(rcRow, h.Span(strong, tr(ctx, "pay.due")), h.Span(bigFigure, h.TestID("pay-due"), h.Text(st.MoneyFn(due)))),
		h.IfElse(func(t *rx.Track) bool { return b.tender.Get(t) == "cash" }, func(ctx context.Context) h.Node {
			return h.Div(colFlex,
				h.Div(field, h.Label(h.HtmlFor("tendered"), tr(ctx, "pay.tendered")),
					h.Input(input, h.ID("tendered"), h.Type("text"), h.TestID("tendered"), h.Attr("inputmode", "decimal"), h.Attr("autocomplete", "off"), h.BindValue(b.tendered))),
				h.Div(wrapRow, h.ForValues(quick, func(ctx context.Context, v moneyAmount) h.Node {
					return h.Button(btnSmall, h.Type("button"), h.TestID("cash-"+strconv.FormatInt(int64(v), 10)), h.Text(st.MoneyFn(func(*rx.Track) moneyAmount { return v })),
						h.Click(func() {
							cur := b.currency(rx.Untracked())
							b.tendered.Set(strconv.FormatFloat(cur.Major(v), 'f', cur.Digits, 64))
						}))
				})),
				h.Div(rcRow, h.Span(strong, tr(ctx, "pay.change")), h.Span(bigFigure, sx("color: var(--ok)"), h.TestID("change-due"), h.Text(st.MoneyFn(change)))))
		}, func(ctx context.Context) h.Node { return b.terminalPanel(ctx) }),
		h.Div(fieldError, h.Role("alert"), h.TestID("pay-problem"), h.Text(func(t *rx.Track) string {
			if k := b.problem(t); k != "" && b.tender.Get(t) == "cash" && b.tendered.Get(t) != "" {
				return i18n.BindT(ctx, k)(t)
			}
			return ""
		})),
		h.Button(btnPrimary, sx("min-height: 56px; font-size: 17px"), h.Type("button"), h.TestID("pay"),
			h.DisabledIf(func(t *rx.Track) bool { return b.problem(t) != "" || b.term.IsPending(t) }),
			h.Click(b.pay), icon("check"), h.Text(func(t *rx.Track) string {
				if b.tender.Get(t) == "card" {
					return tt(ctx, t, "pay.charge", i18n.Str("amount", st.MoneyAt(t, due(t))))
				}
				return tt(ctx, t, "pay.take_cash", i18n.Str("amount", st.MoneyAt(t, due(t))))
			})))
}

// terminalPanel is the simulated card terminal. It is labelled as a simulation
// and has no card entry.
func (b *billScreen) terminalPanel(ctx context.Context) h.Node {
	state := func(t *rx.Track) string {
		switch err := b.term.Err(t); {
		case b.term.IsPending(t):
			return "wait"
		case errors.Is(err, errDeclined):
			return "declined"
		case errors.Is(err, errTerminalTimeout):
			return "timeout"
		}
		return "idle"
	}
	box := func(kind string, sheet cssSheet, ic, key string) h.Node {
		return h.If(func(t *rx.Track) bool { return state(t) == kind }, func(ctx context.Context) h.Node {
			return h.Div(statusBox, sheet, h.TestID("term-"+kind), h.Role("status"), icon(ic), tr(ctx, key))
		})
	}
	return h.Div(colFlex, h.TestID("terminal"),
		h.Div(statusBox, h.Span(tag, tr(ctx, "term.sim")), tr(ctx, "term.label")),
		box("wait", statusBox, "pulse", "term.waiting"),
		box("declined", statusBad, "alert", "term.declined"),
		box("timeout", statusBad, "clock", "term.timeout"),
		h.Div(field, h.Label(h.HtmlFor("term-outcome"), tr(ctx, "term.outcome")),
			h.Select(input, h.ID("term-outcome"), h.TestID("term-outcome"), h.BindSelect(b.outcome),
				h.ForValues(func(*rx.Track) []string { return []string{"auto", "approve", "decline", "timeout"} }, func(ctx context.Context, o string) h.Node {
					return h.Option(h.Value(o), tr(ctx, "term.o_"+o))
				}))))
}

// ---- after payment ----

func (b *billScreen) settled(ctx context.Context) h.Node {
	st := b.st
	return h.Div(payPanel, h.TestID("settled"),
		h.Div(panelBox,
			h.Div(statusBox, statusOK, icon("check"), h.Span(h.TestID("paid-banner"), tr(ctx, "pay.paid"))),
			h.Div(colFlex, sx("gap: var(--s1)"), h.ForSlice(func(t *rx.Track) []pos.Payment { return b.order(t).Payments }, func(p pos.Payment) int { return p.ID },
				func(a, c pos.Payment) bool { return a == c },
				func(ctx context.Context, row rx.Read[pos.Payment], _ rx.Read[int]) h.Node {
					p := row.Peek()
					return h.Div(rcRow, h.TestID("payment-"+strconv.Itoa(p.ID)),
						h.Span(strong, tr(ctx, "tender."+string(p.Tender))),
						h.Span(h.Text(func(t *rx.Track) string {
							s := st.MoneyAt(t, p.Applied)
							if p.Tip > 0 {
								s += " + " + st.MoneyAt(t, p.Tip) + " " + tt(ctx, t, "tip.title")
							}
							if p.Change > 0 {
								s += " · " + tt(ctx, t, "pay.change") + " " + st.MoneyAt(t, p.Change)
							}
							if p.Ref != "" {
								s += " · " + p.Ref
							}
							return s
						})))
				})),
			h.Div(wrapRow,
				h.Button(btnPrimary, h.Type("button"), h.TestID("release"), icon("sparkles"), tr(ctx, "pay.release"), h.Click(func() {
					if st.Do(func(w *pos.World) error { return w.Release(b.table) }) {
						router.Go(b.ctx, "/floor")
					}
				})),
				h.Button(btnDanger, h.Type("button"), h.TestID("reopen"), h.DisabledIf(func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }), icon("undo"), tr(ctx, "pay.reopen"),
					h.Click(func() { b.reason.Set(""); b.reopenDlg.Show() }))),
			h.If(func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }, func(context.Context) h.Node {
				return h.Div(sx("font-size: 12.5px; color: var(--ink-3)"), tr(ctx, "pay.reopen_manager"))
			})))
}

func (b *billScreen) reopenDialog(ctx context.Context) h.Node {
	st := b.st
	confirm := func() {
		oid, reason, role := b.order(rx.Untracked()).ID, b.reason.Peek(), st.CurrentRole(rx.Untracked())
		if st.Do(func(w *pos.World) error { return w.Reopen(oid, reason, role) }) {
			b.reopenDlg.Close()
			st.Notify("pay.reopened", "")
		}
	}
	return modal(ctx, b.reopenDlg, i18n.BindT(ctx, "pay.reopen"), false, func(ctx context.Context) h.Node {
		return h.Div(colFlex, h.TestID("reopen-dialog"), h.P(muted, tr(ctx, "pay.reopen_help")), reasonSelect(ctx, b.reason, "reopen-reason"),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(b.reopenDlg.Close), tr(ctx, "action.cancel")),
				h.Button(btnDanger, h.Type("button"), h.TestID("reopen-confirm"), h.DisabledIf(func(t *rx.Track) bool { return b.reason.Get(t) == "" }), h.Click(confirm), tr(ctx, "pay.reopen"))))
	})
}
