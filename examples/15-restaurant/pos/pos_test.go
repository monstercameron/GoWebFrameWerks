package pos

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
)

func newWorld(t *testing.T) *World {
	t.Helper()
	return NewWorld(menu.Default())
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func seatAndOrder(t *testing.T, w *World, table, covers int, items ...string) *Order {
	t.Helper()
	o, err := w.Seat(table, covers, "s1", "")
	if err != nil {
		t.Fatalf("Seat: %v", err)
	}
	for _, id := range items {
		var sel []menu.Sel
		if id == "ribeye" {
			sel = []menu.Sel{{Group: "temp", Option: "mr"}}
		}
		if id == "cappu" {
			sel = []menu.Sel{{Group: "milk", Option: "whole"}}
		}
		if _, err := w.AddLine(o.ID, id, 1, 0, sel, ""); err != nil {
			t.Fatalf("AddLine %s: %v", id, err)
		}
	}
	return o
}

func TestComputeTotalsTaxModes(t *testing.T) {
	lines := []BillLine{
		{ID: 1, Class: menu.TaxFood, Cat: 1, Listed: 2200, Value: 2200},
		{ID: 2, Class: menu.TaxAlcohol, Cat: 4, Listed: 1100, Value: 1100},
	}
	tests := []struct {
		name                                     string
		inclusive                                bool
		covers                                   int
		disc                                     Discount
		wantNet, wantTax, wantService, wantTotal money.Amount
	}{
		{"exclusive", false, 2, Discount{}, 3300, 176 + 110, 0, 3300 + 286},
		{"inclusive keeps the listed price", true, 2, Discount{}, 3300 - 163 - 100, 163 + 100, 0, 3300},
		{"exclusive with service for a large party", false, 6, Discount{}, 3300, 286, 594, 3300 + 286 + 594},
		{"ten percent discount", false, 2, Discount{Reason: "x", Percent: 1000}, 2970, 158 + 99, 0, 2970 + 257},
		{"fixed discount capped at the items", false, 2, Discount{Reason: "x", Fixed: 99999}, 0, 0, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := DefaultSettings()
			s.TaxInclusive = tc.inclusive
			got := ComputeTotals(s, tc.covers, lines, tc.disc)
			if got.NetExTax != tc.wantNet || got.Tax != tc.wantTax || got.Service != tc.wantService || got.Total != tc.wantTotal {
				t.Errorf("got net %v tax %v service %v total %v, want %v %v %v %v",
					got.NetExTax, got.Tax, got.Service, got.Total, tc.wantNet, tc.wantTax, tc.wantService, tc.wantTotal)
			}
		})
	}
}

func TestTipBase(t *testing.T) {
	lines := []BillLine{{ID: 1, Class: menu.TaxFood, Listed: 10000, Value: 10000}}
	s := DefaultSettings()
	pre := ComputeTotals(s, 2, lines, Discount{})
	s.TipOnTotal = true
	onTotal := ComputeTotals(s, 2, lines, Discount{})
	if pre.TipBase != 10000 || onTotal.TipBase != 10800 {
		t.Errorf("got bases %v and %v, want 10000 and 10800", pre.TipBase, onTotal.TipBase)
	}
	if got := TipAmount(pre.TipBase, 18); got != 1800 {
		t.Errorf("got %v, want 1800", got)
	}
}

func TestVoidAndCompDoNotBill(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 1, 2, "burrata", "soup", "tiramisu")
	_, _ = w.Send(o.ID)
	before := w.Bill(o.ID).Total
	if got := code(w.Void(o.ID, o.Lines[0].ID, "dropped", Server)); got != "manager_only" {
		t.Fatalf("server void got %q, want manager_only", got)
	}
	if got := code(w.Void(o.ID, o.Lines[0].ID, "", Manager)); got != "reason" {
		t.Fatalf("void without reason got %q, want reason", got)
	}
	if err := w.Void(o.ID, o.Lines[0].ID, "dropped", Manager); err != nil {
		t.Fatal(err)
	}
	if err := w.Comp(o.ID, o.Lines[1].ID, "birthday", Manager); err != nil {
		t.Fatal(err)
	}
	b := w.Bill(o.ID)
	if b.Voids != 1500 || b.Comps != 1000 {
		t.Errorf("got voids %v comps %v, want 1500 and 1000", b.Voids, b.Comps)
	}
	if b.Total >= before || b.Items != 1000 {
		t.Errorf("got total %v items %v, want less than %v and 1000", b.Total, b.Items, before)
	}
}

func TestSplitsSumToTheBillExactly(t *testing.T) {
	menuIDs := []string{"burrata", "ribeye", "red", "tiramisu", "cappu", "fries", "lager", "soup"}
	for _, inclusive := range []bool{false, true} {
		for _, split := range []Split{{Mode: "even", N: 3}, {Mode: "even", N: 7}, {Mode: "seat"}, {Mode: "items", Groups: [][]int{{1, 2}, {3}, {4, 5}}}} {
			w := newWorld(t)
			w.Settings.TaxInclusive = inclusive
			o := seatAndOrder(t, w, 10, 7)
			for i, id := range menuIDs {
				var sel []menu.Sel
				switch id {
				case "ribeye":
					sel = []menu.Sel{{Group: "temp", Option: "med"}}
				case "cappu":
					sel = []menu.Sel{{Group: "milk", Option: "oat"}}
				case "lager":
					sel = []menu.Sel{{Group: "size", Option: "large"}}
				}
				if _, err := w.AddLine(o.ID, id, 1+i%3, 1+i%4, sel, ""); err != nil {
					t.Fatal(err)
				}
			}
			w.Send(o.ID)
			if err := w.SetSplit(o.ID, split); err != nil {
				t.Fatal(err)
			}
			b := w.Bill(o.ID)
			var due money.Amount
			for _, c := range b.Checks {
				due += c.Due
			}
			if due != b.Total {
				t.Errorf("%s inclusive=%v: checks sum to %v, want %v", split.Mode, inclusive, due, b.Total)
			}
		}
	}
}

func TestPartialPaymentsAcrossTenders(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 3, 2, "ribeye", "red", "tiramisu")
	w.Send(o.ID)
	if got := code(w.RequestBill(o.ID)); got != "" {
		t.Fatal(got)
	}
	b := w.Bill(o.ID)
	if len(b.Checks) != 1 {
		t.Fatalf("got %d checks, want 1", len(b.Checks))
	}
	total := b.Total
	pay := func(r PayReq) (Payment, string) {
		p, err := w.Pay(o.ID, r)
		return p, code(err)
	}
	if _, c := pay(PayReq{Check: 1, Tender: Cash, Applied: 1000, Tip: 100, Tendered: 1000}); c != "tendered_short" {
		t.Errorf("short cash got %q, want tendered_short", c)
	}
	p, c := pay(PayReq{Check: 1, Tender: Cash, Applied: 1000, Tip: 100, Tendered: 2000})
	if c != "" || p.Change != 900 {
		t.Fatalf("cash got err %q change %v, want change 900", c, p.Change)
	}
	if _, c := pay(PayReq{Check: 1, Tender: Card, Applied: total, Tip: 0}); c != "amount" {
		t.Errorf("overpay got %q, want amount", c)
	}
	if _, c := pay(PayReq{Check: 1, Tender: Card, Applied: total - 1000, Tip: total + 1}); c != "tip" {
		t.Errorf("huge tip got %q, want tip", c)
	}
	if got := code(w.SetSplit(o.ID, Split{Mode: "even", N: 2})); got != "order_locked" {
		t.Errorf("split after payment got %q, want order_locked", got)
	}
	if _, err := w.AddLine(o.ID, "fries", 1, 0, nil, ""); code(err) != "order_locked" {
		t.Errorf("add after payment got %q, want order_locked", code(err))
	}
	if _, c := pay(PayReq{Check: 1, Tender: Card, Applied: total - 1000, Tip: 250, Ref: "A1"}); c != "" {
		t.Fatal(c)
	}
	if !o.Paid || w.Tables[w.tableIdx(3)].Status != Paid {
		t.Fatalf("order not closed: paid=%v status=%v", o.Paid, w.Tables[w.tableIdx(3)].Status)
	}
	if len(w.Closed) != 1 {
		t.Fatalf("got %d records, want 1", len(w.Closed))
	}
	r := w.Closed[0]
	if !r.Consistent() || r.Tip != 350 || r.Cash != 1100 || r.Card != total-1000+250 {
		t.Errorf("record %+v does not reconcile", r)
	}
}

func TestReopenRefundsAndRemovesRecord(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 4, 2, "soup")
	w.Send(o.ID)
	w.RequestBill(o.ID)
	b := w.Bill(o.ID)
	if _, err := w.Pay(o.ID, PayReq{Check: 1, Tender: Cash, Applied: b.Total, Tendered: b.Total}); err != nil {
		t.Fatal(err)
	}
	if got := code(w.Reopen(o.ID, "wrong order", Server)); got != "manager_only" {
		t.Errorf("got %q, want manager_only", got)
	}
	if err := w.Reopen(o.ID, "wrong order", Manager); err != nil {
		t.Fatal(err)
	}
	if len(w.Closed) != 0 || len(w.Refunds) != 1 || o.Paid {
		t.Errorf("closed %d refunds %d paid %v, want 0 1 false", len(w.Closed), len(w.Refunds), o.Paid)
	}
	if left := w.Bill(o.ID).Checks[0].Left(); left != b.Total {
		t.Errorf("left got %v, want %v", left, b.Total)
	}
}

func TestCoursesHoldAndFire(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 5, 2, "burrata", "ribeye", "tiramisu", "red")
	n, err := w.Send(o.ID)
	if err != nil || n != 4 {
		t.Fatalf("Send got %d, %v, want 4", n, err)
	}
	states := map[string]LineState{}
	for _, l := range o.Lines {
		states[l.Item] = l.State
	}
	if states["burrata"] != LineFired || states["red"] != LineFired || states["ribeye"] != LineHeld || states["tiramisu"] != LineHeld {
		t.Fatalf("unexpected line states %v", states)
	}
	if got := o.NextHeldCourse(); got != 2 {
		t.Errorf("next course got %d, want 2", got)
	}
	if err := w.Fire(o.ID, 2); err != nil {
		t.Fatal(err)
	}
	stations := map[menu.Station]int{}
	for _, tk := range w.Tickets {
		stations[tk.Station]++
	}
	if stations[menu.Kitchen] != 2 || stations[menu.Bar] != 1 {
		t.Errorf("got tickets %v, want kitchen 2 bar 1", stations)
	}
}

func TestStatusFollowsTheService(t *testing.T) {
	w := newWorld(t)
	status := func() Status { return w.Tables[w.tableIdx(6)].Status }
	o, _ := w.Seat(6, 2, "s1", "")
	want := []struct {
		step string
		do   func()
		want Status
	}{
		{"seated", func() {}, Seated},
		{"add", func() { w.AddLine(o.ID, "soup", 1, 0, nil, "") }, Ordering},
		{"send", func() { w.Send(o.ID) }, Waiting},
		{"bump", func() { w.Bump(w.Tickets[0].ID) }, Eating},
		{"bill", func() { w.RequestBill(o.ID) }, BillRequested},
	}
	for _, s := range want {
		s.do()
		if got := status(); got != s.want {
			t.Fatalf("after %s got %v, want %v", s.step, got, s.want)
		}
	}
	b := w.Bill(o.ID)
	w.Pay(o.ID, PayReq{Check: 1, Tender: Card, Applied: b.Total})
	if status() != Paid {
		t.Fatalf("got %v, want Paid", status())
	}
	if err := w.Release(6); err != nil || status() != NeedsCleaning {
		t.Fatalf("release got %v %v", err, status())
	}
	w.Clean(6)
	if status() != Free {
		t.Errorf("got %v, want Free", status())
	}
}

func TestMoveMergeSplit(t *testing.T) {
	w := newWorld(t)
	o, _ := w.Seat(1, 2, "s1", "Ng")
	w.AddLine(o.ID, "soup", 1, 0, nil, "")
	w.Send(o.ID)
	if got := code(w.Move(1, 1)); got != "no_table" {
		t.Errorf("got %q, want no_table", got)
	}
	if err := w.Move(1, 2); err != nil {
		t.Fatal(err)
	}
	if o.Table != 2 || w.Tickets[0].TableName != "D2" || w.Tables[0].Status != NeedsCleaning || w.Tables[1].Order != o.ID {
		t.Errorf("move left inconsistent state: %+v %+v", w.Tables[0], w.Tables[1])
	}
	if got := code(w.Move(3, 1)); got != "nothing_to_move" {
		t.Errorf("got %q, want nothing_to_move", got)
	}
	if got := code(w.Merge(3, 4)); got != "" {
		t.Fatal(got)
	}
	if w.Tables[2].Seats != 8 || w.Tables[3].MergedInto != 3 {
		t.Errorf("merge got seats %d into %d", w.Tables[2].Seats, w.Tables[3].MergedInto)
	}
	if _, err := w.Seat(4, 2, "s1", ""); code(err) != "table_busy" {
		t.Errorf("seating a merged table got %q", code(err))
	}
	if got := code(w.Merge(3, 13)); got != "other_section" {
		t.Errorf("got %q, want other_section", got)
	}
	if err := w.Split(3); err != nil || w.Tables[2].Seats != 4 || w.Tables[3].MergedInto != 0 {
		t.Errorf("split failed: %v %+v", err, w.Tables[2])
	}
}

func TestSoldOutAndModifierRules(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 7, 2)
	w.SetSoldOut("ribeye", true)
	if _, err := w.AddLine(o.ID, "ribeye", 1, 0, []menu.Sel{{Group: "temp", Option: "mr"}}, ""); code(err) != "sold_out" {
		t.Errorf("got %q, want sold_out", code(err))
	}
	w.SetSoldOut("ribeye", false)
	if _, err := w.AddLine(o.ID, "ribeye", 1, 0, nil, ""); code(err) != "modifier:temp" {
		t.Errorf("got %q, want modifier:temp", code(err))
	}
	a, _ := w.AddLine(o.ID, "burger", 1, 1, []menu.Sel{{Group: "temp", Option: "med"}, {Group: "toppings", Option: "egg"}, {Group: "toppings", Option: "bacon"}}, "no onion")
	b, _ := w.AddLine(o.ID, "burger", 1, 1, []menu.Sel{{Group: "toppings", Option: "bacon"}, {Group: "temp", Option: "med"}, {Group: "toppings", Option: "egg"}}, "no onion")
	if a != b || o.Lines[0].Qty != 2 {
		t.Errorf("identical lines should merge: ids %d %d qty %d", a, b, o.Lines[0].Qty)
	}
	if o.Lines[0].Unit != 2100+200+150 {
		t.Errorf("got unit %v, want 2450", o.Lines[0].Unit)
	}
}

func TestRepeatRoundCopiesLastBarTicket(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 19, 2)
	w.AddLine(o.ID, "spritz", 2, 0, nil, "")
	w.AddLine(o.ID, "cola", 1, 0, nil, "")
	w.Send(o.ID)
	n, err := w.RepeatRound(o.ID)
	if err != nil || n != 2 {
		t.Fatalf("got %d, %v, want 2", n, err)
	}
}

func TestSnapshotRestoreSupportsUndo(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 2, 2)
	before := w.SnapshotOrder(o.ID)
	w.AddLine(o.ID, "soup", 2, 0, nil, "")
	after := w.SnapshotOrder(o.ID)
	w.RestoreOrder(before)
	if len(w.Orders[o.ID].Lines) != 0 {
		t.Fatal("undo should remove the line")
	}
	w.RestoreOrder(after)
	if w.Orders[o.ID].Lines[0].Qty != 2 {
		t.Fatal("redo should restore the line")
	}
}

func TestWaitlistAndReservationValidation(t *testing.T) {
	w := newWorld(t)
	if _, err := w.AddWait("", 2, 10); code(err) != "invalid_party" {
		t.Errorf("got %q", code(err))
	}
	e, _ := w.AddWait("Park", 4, 15)
	if _, err := w.SeatWait(e.ID, 3, "s2"); err != nil || len(w.Wait) != 0 {
		t.Errorf("SeatWait: %v, waitlist %d", err, len(w.Wait))
	}
	if _, err := w.AddReservation("Late", 2, w.Now-60, "", ""); code(err) != "past" {
		t.Errorf("got %q, want past", code(err))
	}
	r, _ := w.AddReservation("Soon", 2, w.Now+3600, "555", "")
	if err := w.HoldTable(r.ID, 8); err != nil || w.Tables[7].Status != Reserved {
		t.Errorf("HoldTable: %v", err)
	}
	w.CancelReservation(r.ID)
	if w.Tables[7].Status != Free {
		t.Error("cancel should free the held table")
	}
}

func TestCloneIsDeep(t *testing.T) {
	w := newWorld(t)
	o := seatAndOrder(t, w, 1, 2, "soup")
	c := w.Clone()
	c.Orders[o.ID].Lines[0].Qty = 9
	c.Tables[0].Status = Eating
	if o.Lines[0].Qty != 1 || w.Tables[0].Status == Eating {
		t.Error("clone shares state with the original")
	}
}
