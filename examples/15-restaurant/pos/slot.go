package pos

import (
	"cmp"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
)

// SlotSize is how many consecutive tables are saved together. A slot holds
// its tables, the live orders seated at them and the kitchen tickets of those
// orders, so one change rewrites a few kilobytes however large the floor is.
const SlotSize = 4

// SlotCount returns how many slots hold n tables.
func SlotCount(n int) int { return (n + SlotSize - 1) / SlotSize }

// SlotOf returns the slot that holds the table at index i.
func SlotOf(i int) int { return i / SlotSize }

// TicketsByOrder finds the tickets of the live orders seated at the tables of
// the given slots, in one pass over the tickets. A ticket belongs to its
// order, not to a line: undoing a fire puts the lines back and leaves the
// ticket in the kitchen, so the lines cannot be trusted to list them.
func (w *World) TicketsByOrder(slots []int) map[int][]int {
	want := map[int]struct{}{}
	for _, k := range slots {
		for i := k * SlotSize; i < min((k+1)*SlotSize, len(w.Tables)); i++ {
			if id := w.Tables[i].Order; id != 0 {
				want[id] = struct{}{}
			}
		}
	}
	by := make(map[int][]int, len(want))
	if len(want) == 0 {
		return by
	}
	for i := range w.Tickets {
		if _, ok := want[w.Tickets[i].Order]; ok {
			by[w.Tickets[i].Order] = append(by[w.Tickets[i].Order], i)
		}
	}
	return by
}

// EncodeSlot writes slot k and returns the IDs of the tickets it wrote, in
// the order they appear, so a caller can attach its own per-ticket state.
// byOrder is the result of TicketsByOrder for a set of slots that includes k.
func (w *World) EncodeSlot(out *wire.Writer, k int, byOrder map[int][]int) []int {
	lo, hi := k*SlotSize, min((k+1)*SlotSize, len(w.Tables))
	out.Int(int64(k))
	out.Len(max(hi-lo, 0))
	var at []int
	for i := lo; i < hi; i++ {
		t := w.Tables[i]
		encTable(out, t)
		o := w.Orders[t.Order]
		out.Bool(o != nil)
		if o != nil {
			encOrder(out, o)
			at = append(at, byOrder[o.ID]...)
		}
	}
	slices.Sort(at)
	ids := make([]int, len(at))
	out.Len(len(at))
	for j, i := range at {
		ids[j] = w.Tickets[i].ID
		encTicket(out, w.Tickets[i])
	}
	return ids
}

// Slot is one decoded slot: tables k*SlotSize onward with their live orders
// and tickets.
type Slot struct {
	K       int
	Tables  []Table
	Orders  []*Order
	Tickets []Ticket
}

// DecodeSlot reads a slot written by EncodeSlot.
func DecodeSlot(in *wire.Reader) (Slot, error) {
	var s Slot
	s.K = int(in.Int())
	n := in.Len()
	s.Tables = alloc[Table](n)
	for i := 0; i < n; i++ {
		s.Tables = append(s.Tables, decTable(in))
		if in.Bool() {
			s.Orders = append(s.Orders, decOrder(in))
		}
	}
	n = in.Len()
	s.Tickets = alloc[Ticket](n)
	for i := 0; i < n; i++ {
		s.Tickets = append(s.Tickets, decTicket(in))
	}
	if err := in.Err(); err != nil {
		return Slot{}, err
	}
	if s.K < 0 || len(s.Tables) > SlotSize {
		return Slot{}, wire.ErrCorrupt
	}
	return s, nil
}

// ApplySlots replaces the tables of the given slots, and the orders and
// tickets seated at them, with the decoded data. It marks every touched table,
// order and ticket in Changes. It fails, changing nothing, when a slot does
// not fit the floor.
func (w *World) ApplySlots(slots []Slot) error {
	for _, s := range slots {
		if s.K*SlotSize+len(s.Tables) > len(w.Tables) {
			return wire.ErrCorrupt
		}
	}
	gone := map[int]struct{}{}
	added := map[int]struct{}{}
	for _, s := range slots {
		lo := s.K * SlotSize
		for j := range s.Tables {
			if id := w.Tables[lo+j].Order; id != 0 {
				gone[id] = struct{}{}
			}
		}
		for _, t := range s.Tickets {
			added[t.ID] = struct{}{}
		}
	}
	for id := range gone {
		delete(w.Orders, id)
		markSet(&w.Changes.Orders, id)
	}
	if len(gone) > 0 || len(added) > 0 {
		kept := w.Tickets[:0:0]
		for _, t := range w.Tickets {
			_, drop := gone[t.Order]
			if _, again := added[t.ID]; !drop && !again {
				kept = append(kept, t)
				continue
			}
			markSet(&w.Changes.Tickets, t.ID)
		}
		w.Tickets = kept
	}
	for _, s := range slots {
		lo := s.K * SlotSize
		for j, t := range s.Tables {
			w.Tables[lo+j] = t
			w.MarkTableAt(lo + j)
		}
		for _, o := range s.Orders {
			w.Orders[o.ID] = o
			markSet(&w.Changes.Orders, o.ID)
		}
		for _, t := range s.Tickets {
			w.Tickets = append(w.Tickets, t)
			markSet(&w.Changes.Tickets, t.ID)
		}
	}
	slices.SortStableFunc(w.Tickets, func(a, b Ticket) int { return cmp.Compare(a.ID, b.ID) })
	return nil
}

// EncodeMeta writes everything a slot or the closed-bill archive does not
// hold: the clock, settings, staff, waitlist, reservations, availability,
// refunds and the ID counters. It also writes the number of tables.
func (w *World) EncodeMeta(out *wire.Writer) {
	out.Int(w.Now)
	encSettings(out, w.Settings)
	encStaff(out, w.Staff)
	out.Len(len(w.Tables))
	encWaitRes(out, w)
	encSoldOut(out, w.SoldOut)
	encRefunds(out, w.Refunds)
	encNext(out, w.Next)
	out.Uint(w.Rev)
}

// Meta is a decoded EncodeMeta record.
type Meta struct {
	Now      int64
	Settings Settings
	Staff    []Staff
	Tables   int
	Wait     []WaitEntry
	Res      []Reservation
	SoldOut  map[string]bool
	Refunds  []Refund
	Next     Counters
	Rev      uint64
}

// DecodeMeta reads a record written by EncodeMeta.
func DecodeMeta(in *wire.Reader) (Meta, error) {
	var m Meta
	var shell World
	m.Now = in.Int()
	m.Settings = decSettings(in)
	m.Staff = decStaff(in)
	m.Tables = in.Len()
	decWaitRes(in, &shell)
	m.Wait, m.Res = shell.Wait, shell.Res
	m.SoldOut = decSoldOut(in)
	m.Refunds = decRefunds(in)
	m.Next = decNext(in)
	m.Rev = in.Uint()
	return m, in.Err()
}

// ApplyMeta copies a decoded meta record into the world and marks the
// waitlist and reservations changed. It leaves tables, orders, tickets and
// closed bills alone. The ID counters only move forward, so a stale record
// can never hand out an ID twice.
func (w *World) ApplyMeta(m Meta) {
	w.Now, w.Settings, w.Staff = m.Now, m.Settings, m.Staff
	w.Wait, w.Res, w.SoldOut, w.Refunds = m.Wait, m.Res, m.SoldOut, m.Refunds
	w.Next = Counters{Order: max(w.Next.Order, m.Next.Order), Ticket: max(w.Next.Ticket, m.Next.Ticket),
		Payment: max(w.Next.Payment, m.Next.Payment), Wait: max(w.Next.Wait, m.Next.Wait),
		Res: max(w.Next.Res, m.Next.Res), Record: max(w.Next.Record, m.Next.Record)}
	w.Rev = max(w.Rev, m.Rev)
	w.Changes.Wait, w.Changes.Res = true, true
}

// NewFloor returns an empty world with n placeholder tables, ready for
// ApplySlots and ApplyMeta to fill in when a saved service is loaded.
func NewFloor(n int) *World {
	return &World{Tables: make([]Table, n), Orders: map[int]*Order{}, SoldOut: map[string]bool{}, Changes: Changes{All: true}}
}

// SettleCounters raises the ID counters to cover every order and ticket the
// world holds. A save written in several steps can be cut off between them,
// and the counters must never fall behind the entities they number.
func (w *World) SettleCounters() {
	for id := range w.Orders {
		w.Next.Order = max(w.Next.Order, id)
	}
	if n := len(w.Tickets); n > 0 {
		w.Next.Ticket = max(w.Next.Ticket, w.Tickets[n-1].ID)
	}
	if n := len(w.Closed); n > 0 {
		w.Next.Record = max(w.Next.Record, w.Closed[n-1].ID)
	}
}
