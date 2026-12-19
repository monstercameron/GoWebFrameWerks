package pos

import (
	"slices"
	"sort"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
)

// BillLine is the part of an order line the money maths needs.
type BillLine struct {
	ID     int
	Class  menu.TaxClass
	Cat    int // index into menu.Categories
	Seat   int
	Listed money.Amount // unit*qty before comps and voids
	Value  money.Amount // billable value: zero for comps and voids
	Comp   bool
	Void   bool
}

// Totals is the computed bill.
//
// Rules: a percentage discount is rounded half away from zero and a fixed
// discount is capped at the items value; the discount is spread over tax
// classes by largest remainder. Tax is computed once per class on the class
// subtotal (never per line), on top for tax-exclusive pricing or extracted
// from listed prices for tax-inclusive pricing. The service charge is a
// percentage of the discounted listed subtotal, is not taxed, and applies to
// parties of at least Settings.ServiceMinCovers.
type Totals struct {
	Items, Discount, NetExTax, Tax, Service, Total money.Amount
	TipBase                                        money.Amount
	Comps, Voids                                   money.Amount
	Cat                                            [9]money.Amount
}

// ComputeTotals prices a set of lines under the given settings.
func ComputeTotals(s Settings, covers int, lines []BillLine, d Discount) Totals {
	var t Totals
	var cls [2]money.Amount
	for _, l := range lines {
		switch {
		case l.Void:
			t.Voids += l.Listed
		case l.Comp:
			t.Comps += l.Listed
		}
		if l.Value == 0 {
			continue
		}
		cls[l.Class] += l.Value
		t.Items += l.Value
		t.Cat[l.Cat] += l.Value
	}
	switch {
	case d.Percent > 0:
		t.Discount = t.Items.Rate(d.Percent)
	case d.Fixed > 0:
		t.Discount = min(d.Fixed, t.Items)
	}
	after := cls
	if t.Discount > 0 && t.Items > 0 {
		cut := money.Allocate(t.Discount, []int64{int64(cls[0]), int64(cls[1])})
		after = [2]money.Amount{cls[0] - cut[0], cls[1] - cut[1]}
	}
	rates := [2]money.BasisPoints{s.FoodRate, s.AlcoholRate}
	for c := range after {
		if s.TaxInclusive {
			net, tax := money.TaxInGross(after[c], rates[c])
			t.NetExTax += net
			t.Tax += tax
		} else {
			t.NetExTax += after[c]
			t.Tax += money.TaxOnNet(after[c], rates[c])
		}
	}
	listedAfter := after[0] + after[1]
	if s.ServiceMinCovers > 0 && covers >= s.ServiceMinCovers {
		t.Service = listedAfter.Rate(s.ServiceRate)
	}
	t.Total = t.NetExTax + t.Tax + t.Service
	t.TipBase = t.NetExTax
	if s.TipOnTotal {
		t.TipBase = t.Total
	}
	return t
}

// Check is one share of a split bill.
type Check struct {
	ID    int
	Seat  int // seat mode: the seat the check belongs to
	Lines []int
	Due   money.Amount
	Paid  money.Amount
	Tips  money.Amount
}

// Left is what remains to pay on the check.
func (c Check) Left() money.Amount { return c.Due - c.Paid }

// Bill is the priced order with its checks.
type Bill struct {
	Totals
	Checks []Check
}

// Paid is the sum applied to all checks.
func (b Bill) Paid() (p money.Amount) {
	for _, c := range b.Checks {
		p += c.Paid
	}
	return p
}

// HasPayments reports whether any non-refunded payment exists.
func (o *Order) HasPayments() bool {
	for _, p := range o.Payments {
		if !p.Refunded {
			return true
		}
	}
	return false
}

func (w *World) billLines(o *Order) []BillLine {
	out := make([]BillLine, 0, len(o.Lines))
	for _, l := range o.Lines {
		if l.State == LineDraft {
			continue
		}
		it, _ := w.Menu.Item(l.Item)
		bl := BillLine{ID: l.ID, Class: it.Tax, Cat: slices.Index(menu.Categories, it.Cat), Seat: l.Seat,
			Listed: l.Unit * money.Amount(l.Qty), Comp: l.Comp, Void: l.State == LineVoid}
		bl.Value = l.Value()
		out = append(out, bl)
	}
	return out
}

// Bill prices the order and divides it into checks. Draft lines are not billed.
func (w *World) Bill(orderID int) Bill {
	o := w.Orders[orderID]
	if o == nil {
		return Bill{}
	}
	lines := w.billLines(o)
	t := ComputeTotals(w.Settings, o.Covers, lines, o.Discount)
	b := Bill{Totals: t, Checks: splitChecks(o, lines, t)}
	for _, p := range o.Payments {
		if p.Refunded {
			continue
		}
		for i := range b.Checks {
			if b.Checks[i].ID == p.Check {
				b.Checks[i].Paid += p.Applied
				b.Checks[i].Tips += p.Tip
			}
		}
	}
	return b
}

func splitChecks(o *Order, lines []BillLine, t Totals) []Check {
	whole := []Check{{ID: 1, Due: t.Total}}
	var weights []int64
	var checks []Check
	switch o.Split.Mode {
	case "even":
		n := max(o.Split.N, 1)
		weights = make([]int64, n)
		for i := range weights {
			weights[i] = 1
			checks = append(checks, Check{ID: i + 1})
		}
	case "seat":
		seats := map[int]int64{}
		var shared int64
		for _, l := range lines {
			if l.Seat == 0 {
				shared += int64(l.Value)
			} else {
				seats[l.Seat] += int64(l.Value)
			}
		}
		if len(seats) == 0 {
			return whole
		}
		order := make([]int, 0, len(seats))
		for s := range seats {
			order = append(order, s)
		}
		sort.Ints(order)
		extra := money.SplitEven(money.Amount(shared), len(order))
		for i, s := range order {
			weights = append(weights, seats[s]+int64(extra[i]))
			checks = append(checks, Check{ID: i + 1, Seat: s})
		}
	case "items":
		if len(o.Split.Groups) == 0 {
			return whole
		}
		val := map[int]int64{}
		assigned := map[int]bool{}
		for _, l := range lines {
			val[l.ID] = int64(l.Value)
		}
		for i, g := range o.Split.Groups {
			c := Check{ID: i + 1}
			var wsum int64
			for _, id := range g {
				if _, ok := val[id]; ok {
					c.Lines = append(c.Lines, id)
					wsum += val[id]
					assigned[id] = true
				}
			}
			checks = append(checks, c)
			weights = append(weights, wsum)
		}
		last := len(checks) - 1
		for _, l := range lines {
			if !assigned[l.ID] {
				checks[last].Lines = append(checks[last].Lines, l.ID)
				weights[last] += int64(l.Value)
			}
		}
	default:
		return whole
	}
	for i, d := range money.Allocate(t.Total, weights) {
		checks[i].Due = d
	}
	return checks
}

// SetSplit divides the bill. It is refused once a payment has been taken.
func (w *World) SetSplit(orderID int, s Split) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	if o.HasPayments() || o.Paid {
		return fail("order_locked")
	}
	switch s.Mode {
	case "", "whole", "seat":
	case "even":
		if s.N < 2 || s.N > 20 {
			return fail("split_n")
		}
	case "items":
		if len(s.Groups) < 2 {
			return fail("split_n")
		}
	default:
		return fail("split_n")
	}
	o.Split = s
	w.touchOrder(o)
	return nil
}

// RequestBill asks for the bill: every line must have been sent.
func (w *World) RequestBill(orderID int) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	billable := false
	for _, l := range o.Lines {
		if l.State == LineDraft {
			return fail("unsent")
		}
		billable = billable || l.State != LineVoid
	}
	if !billable {
		return fail("empty")
	}
	o.Billing = true
	w.touchOrder(o)
	w.refresh(o)
	return nil
}

// Dismiss releases a table whose party left without ordering.
func (w *World) Dismiss(tableID int) error {
	i := w.tableIdx(tableID)
	if i < 0 || w.Tables[i].Order == 0 {
		return fail("nothing_to_move")
	}
	if len(w.Orders[w.Tables[i].Order].Lines) > 0 {
		return fail("order_locked")
	}
	t := &w.Tables[i]
	w.dropOrder(t.Order)
	t.Status, t.Covers, t.Server, t.Guest, t.SeatedAt, t.Order = NeedsCleaning, 0, "", "", 0, 0
	w.touchTable(i)
	return nil
}

// PayReq describes a payment to take.
type PayReq struct {
	Check    int
	Tender   Tender
	Applied  money.Amount
	Tip      money.Amount
	Tendered money.Amount // cash handed over; ignored for cards
	Ref      string       // card authorisation reference
}

// Pay takes a (possibly partial) payment against a check. When the last check
// is settled the bill closes and a Record is stored.
func (w *World) Pay(orderID int, r PayReq) (Payment, error) {
	o, err := w.order(orderID)
	if err != nil {
		return Payment{}, err
	}
	if !o.Billing || o.Paid {
		return Payment{}, fail("not_billing")
	}
	b := w.Bill(orderID)
	var chk *Check
	for i := range b.Checks {
		if b.Checks[i].ID == r.Check {
			chk = &b.Checks[i]
		}
	}
	switch {
	case chk == nil:
		return Payment{}, fail("no_check")
	case r.Applied <= 0 || r.Applied > chk.Left():
		return Payment{}, fail("amount")
	case r.Tip < 0 || r.Tip > b.Total:
		return Payment{}, fail("tip")
	}
	p := Payment{ID: w.Next.Payment + 1, Check: r.Check, Tender: r.Tender, Applied: r.Applied, Tip: r.Tip, At: w.Now}
	switch r.Tender {
	case Cash:
		if r.Tendered < r.Applied+r.Tip {
			return Payment{}, fail("tendered_short")
		}
		p.Tendered, p.Change = r.Tendered, r.Tendered-r.Applied-r.Tip
	case Card:
		p.Tendered, p.Ref = r.Applied+r.Tip, r.Ref
	default:
		return Payment{}, fail("tender")
	}
	w.Next.Payment++
	o.Payments = append(o.Payments, p)
	if w.Bill(orderID).Paid() == b.Total {
		w.closeOrder(o)
	}
	w.touchOrder(o)
	return p, nil
}

func (w *World) closeOrder(o *Order) {
	t := w.Bill(o.ID)
	rec := t.Totals.Record(w.Settings)
	w.Next.Record++
	rec.ID, rec.Time, rec.Table, rec.Server, rec.Covers = w.Next.Record, w.Now, o.TableName, o.Server, o.Covers
	if i := w.tableIdx(o.Table); i >= 0 {
		rec.SeatedAt = w.Tables[i].SeatedAt
	}
	for _, p := range o.Payments {
		if p.Refunded {
			continue
		}
		rec.Tip += p.Tip
		if p.Tender == Cash {
			rec.Cash += p.Applied + p.Tip
		} else {
			rec.Card += p.Applied + p.Tip
		}
	}
	o.Paid, o.Record = true, rec.ID
	w.Closed = append(w.Closed, rec)
	w.refresh(o)
}

// Record converts totals into a closed-bill record (tips and tenders are
// filled in by the caller).
func (t Totals) Record(Settings) Record {
	return Record{Items: t.Items, Discount: t.Discount, NetExTax: t.NetExTax, Tax: t.Tax, Service: t.Service,
		Total: t.Total, Cat: t.Cat, Voids: t.Voids, Comps: t.Comps}
}

// Reopen reverses a paid bill, refunding every payment. Manager only.
func (w *World) Reopen(orderID int, reason string, by Role) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	switch {
	case by != Manager:
		return fail("manager_only")
	case !o.Paid:
		return fail("not_paid")
	case reason == "":
		return fail("reason")
	}
	for i := range o.Payments {
		o.Payments[i].Refunded = true
	}
	for k, r := range w.Closed {
		if r.ID == o.Record {
			r.Refunded = true
			w.Refunds = append(w.Refunds, Refund{Record: r, Reason: reason, At: w.Now})
			w.Closed = slices.Delete(w.Closed, k, k+1)
			break
		}
	}
	o.Paid, o.Record = false, 0
	w.touchOrder(o)
	w.refresh(o)
	return nil
}

// TipAmount returns pct percent of base, rounded half away from zero.
func TipAmount(base money.Amount, pct int) money.Amount { return base.MulDiv(int64(pct), 100) }

// Preview prices every line of the order, drafts included, so the order screen
// can show a running total before anything has been sent.
func (w *World) Preview(o *Order) Totals {
	lines := make([]BillLine, 0, len(o.Lines))
	for _, l := range o.Lines {
		it, _ := w.Menu.Item(l.Item)
		bl := BillLine{ID: l.ID, Class: it.Tax, Cat: slices.Index(menu.Categories, it.Cat), Seat: l.Seat,
			Listed: l.Unit * money.Amount(l.Qty), Comp: l.Comp, Void: l.State == LineVoid}
		bl.Value = l.Value()
		lines = append(lines, bl)
	}
	return ComputeTotals(w.Settings, o.Covers, lines, o.Discount)
}
