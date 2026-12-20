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

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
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
	basis := func(t *rx.Track) string {
		if st.Settings.Get(t).TipOnTotal {
			return i18n.BindT(ctx, "tip.on_total")(t)
		}
		return i18n.BindT(ctx, "tip.on_subtotal")(t)
	}
	// One segmented value stands for the preset in use: "none", a percentage,
	// or nothing while a custom amount is typed.
	choice := mirror(ctx, func(t *rx.Track) string {
		switch p := b.tipPct.Get(t); {
		case p >= 0:
			return strconv.Itoa(p)
		case b.tipOther.Get(t) == "":
			return "none"
		}
		return ""
	}, func(v string) {
		if v == "" {
			return
		}
		b.tipOther.Set("")
		if v == "none" {
			b.tipPct.Set(-1)
			return
		}
		p, _ := strconv.Atoi(v)
		b.tipPct.Set(p)
	})
	options := []kit.Option{{Value: "none", Label: msg("tip.none"), Attrs: testID("tip-none")}}
	for _, p := range st.Settings.Peek().TipPresets {
		options = append(options, kit.Option{Value: strconv.Itoa(p), Label: kit.Lit(strconv.Itoa(p) + "%"), Attrs: testID("tip-" + strconv.Itoa(p))})
	}
	tipProblem := kit.Fn(func(t *rx.Track) string {
		if _, k := b.tipAmount(t); k != "" {
			return i18n.BindT(ctx, k)(t)
		}
		return ""
	})
	return h.Div(panelBox, h.TestID("tip-box"),
		h.Div(boxTitle, tr(ctx, "tip.title")),
		h.Div(h.Aria("live", "polite"), liveNote, h.Text(func(t *rx.Track) string {
			return basis(t) + " " + st.MoneyAt(t, b.bill.Get(t).TipBase)
		})),
		kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("tip.title"), Value: choice, Options: options, Wrap: true}),
		kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "tip-custom", Attrs: testID("tip-custom")}, Label: msg("tip.custom"), Value: b.tipOther,
			InputMode: "decimal", Autocomplete: "off", Error: tipProblem,
			Invalid: func(t *rx.Track) bool { _, k := b.tipAmount(t); return k != "" },
			OnInput: func(string) { b.tipPct.Set(-1) }}),
		h.Div(rcRow, weight700, tr(ctx, "tip.amount"), h.Span(h.TestID("tip-amount"), h.Text(st.MoneyFn(func(t *rx.Track) moneyAmount { a, _ := b.tipAmount(t); return a })))))
}

func (b *billScreen) tenderBox(ctx context.Context) h.Node {
	st := b.st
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
	appliedProblem := kit.Fn(func(t *rx.Track) string {
		if _, k := b.appliedAmount(t); k != "" {
			return i18n.BindT(ctx, k)(t)
		}
		return ""
	})
	return h.Div(panelBox, h.TestID("tender-box"),
		h.Div(boxTitle, tr(ctx, "tender.title")),
		kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("tender.title"), Value: b.tender, Options: []kit.Option{
			{Value: "cash", Label: msg("tender.cash"), Attrs: testID("tender-cash")},
			{Value: "card", Label: msg("tender.card"), Attrs: testID("tender-card")}}}),
		kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "apply-amt", Attrs: testID("apply-amt"), Description: msg("pay.apply_hint")}, Label: msg("pay.apply"), Value: b.applied,
			InputMode: "decimal", Autocomplete: "off", Error: appliedProblem,
			Placeholder: live(func(t *rx.Track) string { c, _ := b.check(t); return st.MoneyAt(t, c.Left()) }),
			Invalid:     func(t *rx.Track) bool { _, k := b.appliedAmount(t); return k != "" }}),
		h.Div(rcRow, h.Span(strong, tr(ctx, "pay.due")), h.Span(bigFigure, h.TestID("pay-due"), h.Text(st.MoneyFn(due)))),
		h.IfElse(rx.Eq(b.tender.Get, "cash"), func(ctx context.Context) h.Node {
			return h.Div(colFlex,
				kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "tendered", Attrs: testID("tendered")}, Label: msg("pay.tendered"), Value: b.tendered, InputMode: "decimal", Autocomplete: "off"}),
				h.Div(wrapRow, h.ForValues(quick, func(ctx context.Context, v moneyAmount) h.Node {
					return kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("cash-" + strconv.FormatInt(int64(v), 10))},
						Label: live(st.MoneyFn(func(*rx.Track) moneyAmount { return v })), Variant: kit.Secondary,
						OnClick: func() {
							cur := b.currency(rx.Untracked())
							b.tendered.Set(strconv.FormatFloat(cur.Major(v), 'f', cur.Digits, 64))
						}})
				})),
				h.Div(rcRow, h.Span(strong, tr(ctx, "pay.change")), h.Span(bigFigure, okText, h.TestID("change-due"), h.Text(st.MoneyFn(change)))))
		}, func(ctx context.Context) h.Node { return b.terminalPanel(ctx) }),
		h.Div(fieldError, h.Role("alert"), h.TestID("pay-problem"), h.Text(func(t *rx.Track) string {
			if k := b.problem(t); k != "" && b.tender.Get(t) == "cash" && b.tendered.Get(t) != "" {
				return i18n.BindT(ctx, k)(t)
			}
			return ""
		})),
		kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeLg, Disabled: func(t *rx.Track) bool { return b.problem(t) != "" || b.term.IsPending(t) }, Attrs: testID("pay")},
			Label: live(func(t *rx.Track) string {
				if b.tender.Get(t) == "card" {
					return tt(ctx, t, "pay.charge", i18n.Str("amount", st.MoneyAt(t, due(t))))
				}
				return tt(ctx, t, "pay.take_cash", i18n.Str("amount", st.MoneyAt(t, due(t))))
			}), Variant: kit.Primary, Block: true, Leading: glyph("check"), OnClick: b.pay}))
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
	box := func(kind string, tone widgets.Tone, key string) h.Node {
		return h.If(rx.Eq(state, kind), func(ctx context.Context) h.Node {
			return widgets.Alert(ctx, widgets.AlertOpts{Common: kit.Common{Attrs: testID("term-" + kind)}, Tone: tone, Text: msg(key), Live: true})
		})
	}
	outcomes := make([]kit.Option, 0, 4)
	for _, o := range []string{"auto", "approve", "decline", "timeout"} {
		outcomes = append(outcomes, kit.Option{Value: o, Label: msg("term.o_" + o)})
	}
	return h.Div(colFlex, h.TestID("terminal"),
		h.Div(rowFlex, widgets.Badge(ctx, widgets.BadgeOpts{Label: msg("term.sim"), Tone: widgets.ToneWarning}), h.Span(tr(ctx, "term.label"))),
		box("wait", widgets.ToneInfo, "term.waiting"),
		box("declined", widgets.ToneDanger, "term.declined"),
		box("timeout", widgets.ToneDanger, "term.timeout"),
		pickField(ctx, "term-outcome", msg("term.outcome"), b.outcome, outcomes))
}

// ---- after payment ----

func (b *billScreen) settled(ctx context.Context) h.Node {
	st := b.st
	return h.Div(payPanel, h.TestID("settled"),
		h.Div(panelBox,
			widgets.Alert(ctx, widgets.AlertOpts{Common: kit.Common{Attrs: testID("paid-banner")}, Tone: widgets.ToneSuccess, Text: msg("pay.paid"), Live: true}),
			h.Div(colFlex, gapS1, h.ForSlice(func(t *rx.Track) []pos.Payment { return b.order(t).Payments }, func(p pos.Payment) int { return p.ID },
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
				button(ctx, "release", kit.Primary, msg("pay.release"), "sparkles", func() {
					if st.Do(func(w *pos.World) error { return w.Release(b.table) }) {
						router.Go(b.ctx, "/floor")
					}
				}),
				kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Disabled: func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }, Attrs: testID("reopen")},
					Label: msg("pay.reopen"), Variant: kit.Danger, Leading: glyph("undo"), OnClick: func() { b.reason.Set(""); b.reopenDlg.Show() }})),
			h.If(func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }, func(context.Context) h.Node {
				return h.Div(smallNote, tr(ctx, "pay.reopen_manager"))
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
	return modal(ctx, b.reopenDlg, i18n.BindT(ctx, "pay.reopen"), false,
		[]widgets.Action{cancelAction(b.reopenDlg), confirmAction("reopen-confirm", msg("pay.reopen"), kit.Danger, "", rx.Eq(b.reason.Get, ""), confirm)},
		func(ctx context.Context) h.Node {
			return h.Div(colFlex, h.TestID("reopen-dialog"), h.P(muted, tr(ctx, "pay.reopen_help")), reasonSelect(ctx, b.reason, "reopen-reason"))
		})
}
