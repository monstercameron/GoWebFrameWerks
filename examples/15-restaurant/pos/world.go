package pos

import (
	"cmp"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
)

// ServiceStart is 18:00 UTC on Friday 18 December 2026, the demo evening.
const ServiceStart int64 = 1797616800

type tableSpec struct {
	name       string
	sec        Section
	shape      Shape
	seats      int
	x, y, w, h int
}

var floorPlan = []tableSpec{
	{"D1", Dining, Round, 2, 1, 1, 2, 2}, {"D2", Dining, Round, 2, 3, 1, 2, 2},
	{"D3", Dining, Square, 4, 5, 1, 2, 2}, {"D4", Dining, Square, 4, 7, 1, 2, 2},
	{"D5", Dining, Rect, 6, 9, 1, 4, 2}, {"D6", Dining, Round, 4, 1, 3, 2, 2},
	{"D7", Dining, Round, 4, 3, 3, 2, 2}, {"D8", Dining, Square, 4, 5, 3, 2, 2},
	{"D9", Dining, Square, 4, 7, 3, 2, 2}, {"D10", Dining, Rect, 8, 9, 3, 4, 2},
	{"D11", Dining, Rect, 6, 1, 5, 4, 2}, {"D12", Dining, Square, 4, 6, 5, 2, 2},
	{"T1", Terrace, Round, 2, 1, 1, 2, 2}, {"T2", Terrace, Round, 2, 3, 1, 2, 2},
	{"T3", Terrace, Round, 4, 5, 1, 2, 2}, {"T4", Terrace, Round, 4, 7, 1, 2, 2},
	{"T5", Terrace, Rect, 6, 9, 1, 4, 2}, {"T6", Terrace, Rect, 6, 4, 3, 4, 2},
	{"B1", BarArea, Stool, 2, 1, 1, 2, 1}, {"B2", BarArea, Stool, 2, 3, 1, 2, 1},
	{"B3", BarArea, Stool, 2, 5, 1, 2, 1}, {"B4", BarArea, Stool, 2, 7, 1, 2, 1},
	{"B5", BarArea, Stool, 2, 9, 1, 2, 1}, {"B6", BarArea, Stool, 2, 11, 1, 2, 1},
	{"B7", BarArea, Square, 4, 3, 2, 2, 2}, {"B8", BarArea, Square, 4, 7, 2, 2, 2},
}

// NewWorld returns the demo restaurant at the start of the evening service:
// an empty floor, the team, a few reservations and a short waitlist.
func NewWorld(m *menu.Catalog) *World {
	w := &World{Now: ServiceStart, Settings: DefaultSettings(), Menu: m,
		Orders: map[int]*Order{}, SoldOut: map[string]bool{}, Changes: Changes{All: true}}
	w.Staff = []Staff{
		{"s1", "Alice", Server}, {"s2", "Ben", Server}, {"s3", "Carmen", Server},
		{"b1", "Dev", Bartender}, {"m1", "Elena", Manager},
	}
	for i, s := range floorPlan {
		w.Tables = append(w.Tables, Table{ID: i + 1, Name: s.name, Section: s.sec, Shape: s.shape,
			BaseSeats: s.seats, Seats: s.seats, X: s.x, Y: s.y, W: s.w, H: s.h, Status: Free})
	}
	for _, r := range []struct {
		name string
		size int
		in   int64
		note string
	}{{"Okafor", 4, 20, ""}, {"Haddad", 2, 35, ""}, {"Lindqvist", 6, 50, ""}, {"Moreno", 4, 75, ""}} {
		w.Next.Res++
		w.Res = append(w.Res, Reservation{ID: w.Next.Res, Name: r.name, Size: r.size, At: w.Now + r.in*60, Note: r.note})
	}
	return w
}

// Clone returns a deep copy of the world, used to run the simulation
// side-effect free in tests.
func (w *World) Clone() *World {
	c := *w
	c.Staff = append([]Staff(nil), w.Staff...)
	c.Tables = append([]Table(nil), w.Tables...)
	c.Wait = append([]WaitEntry(nil), w.Wait...)
	c.Res = append([]Reservation(nil), w.Res...)
	c.Tickets = make([]Ticket, len(w.Tickets))
	for i, t := range w.Tickets {
		t.Lines = append([]TLine(nil), t.Lines...)
		c.Tickets[i] = t
	}
	c.Orders = make(map[int]*Order, len(w.Orders))
	for id, o := range w.Orders {
		c.Orders[id] = o.Clone()
	}
	c.SoldOut = make(map[string]bool, len(w.SoldOut))
	for k, v := range w.SoldOut {
		c.SoldOut[k] = v
	}
	c.Closed = append([]Record(nil), w.Closed...)
	c.Refunds = append([]Refund(nil), w.Refunds...)
	c.Settings.TipPresets = append([]int(nil), w.Settings.TipPresets...)
	c.Changes = Changes{All: true}
	return &c
}

// Clone returns a deep copy of the order.
func (o *Order) Clone() *Order {
	c := *o
	c.Lines = make([]Line, len(o.Lines))
	for i, l := range o.Lines {
		l.Sel = append([]menu.Sel(nil), l.Sel...)
		c.Lines[i] = l
	}
	c.Split.Groups = nil
	for _, g := range o.Split.Groups {
		c.Split.Groups = append(c.Split.Groups, append([]int(nil), g...))
	}
	c.Payments = append([]Payment(nil), o.Payments...)
	return &c
}

// Advance moves the clock forward.
func (w *World) Advance(seconds int64) { w.Now += seconds }

// OrderOf returns the live order seated at a table.
func (w *World) OrderOf(tableID int) *Order {
	if i := w.tableIdx(tableID); i >= 0 {
		return w.Orders[w.Tables[i].Order]
	}
	return nil
}

// Seat seats a party at a free or reserved table and opens its order.
func (w *World) Seat(tableID, covers int, server, guest string) (*Order, error) {
	i := w.tableIdx(tableID)
	if i < 0 {
		return nil, fail("no_table")
	}
	t := &w.Tables[i]
	if t.MergedInto != 0 || (t.Status != Free && t.Status != Reserved) {
		return nil, fail("table_busy")
	}
	if covers < 1 {
		return nil, fail("covers")
	}
	if covers > t.Seats+2 {
		return nil, fail("capacity")
	}
	w.Next.Order++
	o := &Order{ID: w.Next.Order, Table: t.ID, TableName: t.Name, Server: server, Covers: covers, Opened: w.Now, Hold: true, NextLine: 1}
	w.Orders[o.ID] = o
	t.Status, t.Covers, t.Server, t.Guest, t.SeatedAt, t.Order = Seated, covers, server, guest, w.Now, o.ID
	if t.Reservation != 0 {
		w.closeReservation(t.Reservation)
		t.Reservation = 0
	}
	w.touchTable(i)
	w.touchOrder(o)
	return o, nil
}

func (w *World) closeReservation(id int) {
	for i := range w.Res {
		if w.Res[i].ID == id {
			w.Res[i].Done = true
			w.Res[i].Rev++
			w.Changes.Res = true
		}
	}
}

// Move relocates a seated party, with its order and tickets, to a free table.
func (w *World) Move(from, to int) error {
	fi, ti := w.tableIdx(from), w.tableIdx(to)
	if fi < 0 || ti < 0 || from == to {
		return fail("no_table")
	}
	f, t := &w.Tables[fi], &w.Tables[ti]
	if f.Order == 0 || f.Status == Paid || f.Status == NeedsCleaning {
		return fail("nothing_to_move")
	}
	if t.Status != Free || t.MergedInto != 0 {
		return fail("table_busy")
	}
	t.Status, t.Covers, t.Server, t.Guest, t.SeatedAt, t.Order = f.Status, f.Covers, f.Server, f.Guest, f.SeatedAt, f.Order
	o := w.Orders[f.Order]
	o.Table, o.TableName = t.ID, t.Name
	for k := range w.Tickets {
		if w.Tickets[k].Order == o.ID {
			w.Tickets[k].Table, w.Tickets[k].TableName = t.ID, t.Name
			w.Tickets[k].Rev++
			w.touchTicket(&w.Tickets[k])
		}
	}
	f.Status, f.Covers, f.Server, f.Guest, f.SeatedAt, f.Order = NeedsCleaning, 0, "", "", 0, 0
	w.touchTable(fi)
	w.touchTable(ti)
	w.touchOrder(o)
	return nil
}

// Merge joins free table b onto table a, adding its seats.
func (w *World) Merge(a, b int) error {
	ai, bi := w.tableIdx(a), w.tableIdx(b)
	if ai < 0 || bi < 0 || a == b {
		return fail("no_table")
	}
	ta, tb := &w.Tables[ai], &w.Tables[bi]
	if ta.Section != tb.Section {
		return fail("other_section")
	}
	if tb.Status != Free || tb.MergedInto != 0 || tb.Order != 0 {
		return fail("table_busy")
	}
	if (ta.Status != Free && ta.Status != Seated && ta.Status != Ordering) || ta.MergedInto != 0 {
		return fail("table_busy")
	}
	tb.MergedInto = a
	ta.Seats += tb.BaseSeats
	w.touchTable(ai)
	w.touchTable(bi)
	return nil
}

// Split undoes every merge into table a.
func (w *World) Split(a int) error {
	ai := w.tableIdx(a)
	if ai < 0 {
		return fail("no_table")
	}
	if w.Tables[ai].Covers > w.Tables[ai].BaseSeats+2 {
		return fail("capacity")
	}
	found := false
	for i := range w.Tables {
		if w.Tables[i].MergedInto == a {
			w.Tables[i].MergedInto = 0
			w.touchTable(i)
			found = true
		}
	}
	if !found {
		return fail("not_merged")
	}
	w.Tables[ai].Seats = w.Tables[ai].BaseSeats
	w.touchTable(ai)
	return nil
}

// Clean marks a table that needs cleaning as free again.
func (w *World) Clean(tableID int) error {
	i := w.tableIdx(tableID)
	if i < 0 || w.Tables[i].Status != NeedsCleaning {
		return fail("nothing_to_clean")
	}
	w.Tables[i].Status = Free
	w.touchTable(i)
	return nil
}

// Release frees a paid table: the party leaves and the table needs cleaning.
func (w *World) Release(tableID int) error {
	i := w.tableIdx(tableID)
	if i < 0 || w.Tables[i].Status != Paid {
		return fail("not_paid")
	}
	t := &w.Tables[i]
	w.dropOrder(t.Order)
	t.Status, t.Covers, t.Server, t.Guest, t.SeatedAt, t.Order = NeedsCleaning, 0, "", "", 0, 0
	w.touchTable(i)
	return nil
}

// dropOrder forgets an order and its kitchen tickets.
func (w *World) dropOrder(id int) {
	delete(w.Orders, id)
	markSet(&w.Changes.Orders, id)
	kept := w.Tickets[:0:0]
	for _, t := range w.Tickets {
		if t.Order != id {
			kept = append(kept, t)
			continue
		}
		markSet(&w.Changes.Tickets, t.ID)
	}
	w.Tickets = kept
}

// AddWait puts a party on the waitlist.
func (w *World) AddWait(name string, size, quote int) (WaitEntry, error) {
	if name == "" || size < 1 || size > 20 {
		return WaitEntry{}, fail("invalid_party")
	}
	w.Next.Wait++
	e := WaitEntry{ID: w.Next.Wait, Name: name, Size: size, Since: w.Now, Quote: quote, Rev: 1}
	w.Wait = append(w.Wait, e)
	w.touchWait()
	return e, nil
}

// SeatWait seats a waitlisted party and removes it from the list.
func (w *World) SeatWait(waitID, tableID int, server string) (*Order, error) {
	for k, e := range w.Wait {
		if e.ID != waitID {
			continue
		}
		o, err := w.Seat(tableID, e.Size, server, e.Name)
		if err != nil {
			return nil, err
		}
		w.Wait = append(w.Wait[:k:k], w.Wait[k+1:]...)
		w.touchWait()
		return o, nil
	}
	return nil, fail("no_party")
}

// RemoveWait drops a party from the waitlist.
func (w *World) RemoveWait(waitID int) {
	for k, e := range w.Wait {
		if e.ID == waitID {
			w.Wait = append(w.Wait[:k:k], w.Wait[k+1:]...)
			w.touchWait()
			return
		}
	}
}

// AddReservation books a table for later.
func (w *World) AddReservation(name string, size int, at int64, phone, note string) (Reservation, error) {
	if name == "" || size < 1 || size > 20 {
		return Reservation{}, fail("invalid_party")
	}
	if at < w.Now {
		return Reservation{}, fail("past")
	}
	w.Next.Res++
	r := Reservation{ID: w.Next.Res, Name: name, Size: size, At: at, Phone: phone, Note: note, Rev: 1}
	w.Res = append(w.Res, r)
	slices.SortStableFunc(w.Res, func(a, b Reservation) int { return cmp.Compare(a.At, b.At) })
	w.touchRes()
	return r, nil
}

// HoldTable reserves a free table for a booking.
func (w *World) HoldTable(resID, tableID int) error {
	i := w.tableIdx(tableID)
	if i < 0 {
		return fail("no_table")
	}
	if w.Tables[i].Status != Free {
		return fail("table_busy")
	}
	w.Tables[i].Status, w.Tables[i].Reservation = Reserved, resID
	for k := range w.Res {
		if w.Res[k].ID == resID {
			w.Res[k].Table = tableID
			w.Res[k].Rev++
			w.Changes.Res = true
		}
	}
	w.touchTable(i)
	return nil
}

// CancelReservation removes a booking and frees any held table.
func (w *World) CancelReservation(resID int) {
	for k := range w.Res {
		if w.Res[k].ID == resID && !w.Res[k].Done {
			w.Res[k].Done = true
			w.Res[k].Rev++
			w.Changes.Res = true
			if i := w.tableIdx(w.Res[k].Table); i >= 0 && w.Tables[i].Reservation == resID {
				w.Tables[i].Status, w.Tables[i].Reservation = Free, 0
				w.touchTable(i)
			}
		}
	}
	w.touchRes()
}

// SetSoldOut marks an item unavailable everywhere at once.
func (w *World) SetSoldOut(item string, out bool) {
	if out {
		w.SoldOut[item] = true
	} else {
		delete(w.SoldOut, item)
	}
	w.Rev++
}

// Occupied counts tables with a party.
func (w *World) Occupied() (n int) {
	for _, t := range w.Tables {
		if t.Order != 0 {
			n++
		}
	}
	return n
}

// OrderByID returns the order with the given ID, or nil.
func (w *World) OrderByID(id int) *Order { return w.Orders[id] }
