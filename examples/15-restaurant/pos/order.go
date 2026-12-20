package pos

import (
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
)

func (w *World) order(id int) (*Order, error) {
	o := w.Orders[id]
	if o == nil {
		return nil, fail("no_order")
	}
	return o, nil
}

func (o *Order) line(id int) int {
	for i := range o.Lines {
		if o.Lines[i].ID == id {
			return i
		}
	}
	return -1
}

// editable reports whether the order still accepts changes.
func (o *Order) editable() bool { return !o.Paid && !o.HasPayments() }

// AddLine adds an item to the order as a draft line. An identical draft line
// (same item, seat, selections and note) has its quantity increased instead.
func (w *World) AddLine(orderID int, item string, qty, seat int, sel []menu.Sel, note string) (int, error) {
	o, err := w.order(orderID)
	if err != nil {
		return 0, err
	}
	if !o.editable() {
		return 0, fail("order_locked")
	}
	it, ok := w.Menu.Item(item)
	if !ok {
		return 0, fail("no_item")
	}
	if w.SoldOut[item] {
		return 0, fail("sold_out")
	}
	if qty < 1 || qty > 99 {
		return 0, fail("quantity")
	}
	if seat < 0 || seat > o.Covers {
		return 0, fail("seat")
	}
	if g := w.Menu.Validate(it, sel); g != "" {
		return 0, &Error{Code: "modifier:" + g}
	}
	sel = slices.Clone(sel)
	slices.SortFunc(sel, func(a, b menu.Sel) int {
		if a.Group != b.Group {
			return cmpStr(a.Group, b.Group)
		}
		return cmpStr(a.Option, b.Option)
	})
	for i := range o.Lines {
		l := &o.Lines[i]
		if l.State == LineDraft && l.Item == item && l.Seat == seat && l.Note == note && slices.Equal(l.Sel, sel) {
			l.Qty = min(l.Qty+qty, 99)
			w.touchOrder(o)
			return l.ID, nil
		}
	}
	id := o.NextLine
	o.NextLine++
	o.Lines = append(o.Lines, Line{ID: id, Item: item, Qty: qty, Seat: seat, Course: it.Course, Sel: sel, Note: note,
		Unit: w.Menu.Price(it, sel)})
	w.touchOrder(o)
	w.refresh(o)
	return id, nil
}

func cmpStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// SetQty changes the quantity of a draft line; zero removes it.
func (w *World) SetQty(orderID, lineID, qty int) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	i := o.line(lineID)
	if i < 0 {
		return fail("no_line")
	}
	if o.Lines[i].State != LineDraft || !o.editable() {
		return fail("order_locked")
	}
	switch {
	case qty < 0 || qty > 99:
		return fail("quantity")
	case qty == 0:
		o.Lines = slices.Delete(o.Lines, i, i+1)
	default:
		o.Lines[i].Qty = qty
	}
	w.touchOrder(o)
	w.refresh(o)
	return nil
}

// SetLine edits the seat, course and kitchen note of a draft line.
func (w *World) SetLine(orderID, lineID, seat, course int, note string) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	i := o.line(lineID)
	if i < 0 {
		return fail("no_line")
	}
	l := &o.Lines[i]
	if l.State != LineDraft || !o.editable() {
		return fail("order_locked")
	}
	if seat < 0 || seat > o.Covers || course < 0 || course > 4 {
		return fail("seat")
	}
	l.Seat, l.Course, l.Note = seat, course, note
	w.touchOrder(o)
	return nil
}

// SetNote sets the order-level kitchen note.
func (w *World) SetNote(orderID int, note string) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	o.Note = note
	w.touchOrder(o)
	return nil
}

// HoldCourses turns course holding on or off for the order.
func (w *World) HoldCourses(orderID int, hold bool) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	o.Hold = hold
	w.touchOrder(o)
	return nil
}

// Send fires every draft line to the kitchen and bar. With course holding on
// only the first course and drinks fire; later courses wait to be fired.
func (w *World) Send(orderID int) (int, error) {
	o, err := w.order(orderID)
	if err != nil {
		return 0, err
	}
	if !o.editable() {
		return 0, fail("order_locked")
	}
	first := 0
	for _, l := range o.Lines {
		if l.State == LineDraft && l.Course > 0 && (first == 0 || l.Course < first) {
			first = l.Course
		}
	}
	if o.FiredCourse == 0 && first > 0 {
		o.FiredCourse = first
	}
	n := 0
	var ids []int
	for i := range o.Lines {
		l := &o.Lines[i]
		if l.State != LineDraft {
			continue
		}
		n++
		if l.Course == 0 || !o.Hold || l.Course <= o.FiredCourse {
			ids = append(ids, l.ID)
		} else {
			l.State = LineHeld
		}
	}
	if n == 0 {
		return 0, fail("nothing_to_send")
	}
	w.fire(o, ids)
	return n, nil
}

// Fire releases the held lines of a course.
func (w *World) Fire(orderID, course int) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	var ids []int
	for _, l := range o.Lines {
		if l.State == LineHeld && l.Course == course {
			ids = append(ids, l.ID)
		}
	}
	if len(ids) == 0 {
		return fail("nothing_to_send")
	}
	o.FiredCourse = max(o.FiredCourse, course)
	w.fire(o, ids)
	return nil
}

// NextHeldCourse returns the lowest course that still has held lines, or 0.
func (o *Order) NextHeldCourse() int {
	c := 0
	for _, l := range o.Lines {
		if l.State == LineHeld && (c == 0 || l.Course < c) {
			c = l.Course
		}
	}
	return c
}

func (w *World) fire(o *Order, ids []int) {
	type key struct {
		st menu.Station
		c  int
	}
	tickets := map[key]*Ticket{}
	var order []key
	for _, id := range ids {
		l := &o.Lines[o.line(id)]
		it, _ := w.Menu.Item(l.Item)
		k := key{it.Station, l.Course}
		t := tickets[k]
		if t == nil {
			w.Next.Ticket++
			t = &Ticket{ID: w.Next.Ticket, Order: o.ID, Table: o.Table, TableName: o.TableName, Station: it.Station, Course: l.Course, Fired: w.Now, Rev: 1}
			tickets[k] = t
			order = append(order, k)
		}
		t.Lines = append(t.Lines, TLine{Line: l.ID, Item: l.Item, Qty: l.Qty, Seat: l.Seat, Sel: l.Sel, Note: l.Note})
		l.State, l.Ticket = LineFired, t.ID
	}
	for _, k := range order {
		w.Tickets = append(w.Tickets, *tickets[k])
		w.touchTicket(&w.Tickets[len(w.Tickets)-1])
	}
	w.touchOrder(o)
	w.refresh(o)
}

// RepeatRound adds copies of the most recently sent bar items as new draft
// lines (the "same again" round of drinks).
func (w *World) RepeatRound(orderID int) (int, error) {
	o, err := w.order(orderID)
	if err != nil {
		return 0, err
	}
	last := 0
	for _, t := range w.Tickets {
		if t.Order == orderID && t.Station == menu.Bar && t.ID > last {
			last = t.ID
		}
	}
	if last == 0 {
		return 0, fail("nothing_to_repeat")
	}
	n := 0
	for _, l := range slices.Clone(o.Lines) {
		if l.Ticket == last && l.State != LineVoid && !w.SoldOut[l.Item] {
			if _, err := w.AddLine(orderID, l.Item, l.Qty, l.Seat, l.Sel, l.Note); err == nil {
				n++
			}
		}
	}
	return n, nil
}

// RemoveLine deletes a draft line.
func (w *World) RemoveLine(orderID, lineID int) error { return w.SetQty(orderID, lineID, 0) }

// Void cancels a line that was already sent. Only a manager may void.
func (w *World) Void(orderID, lineID int, reason string, by Role) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	if by != Manager {
		return fail("manager_only")
	}
	i := o.line(lineID)
	if i < 0 {
		return fail("no_line")
	}
	if reason == "" {
		return fail("reason")
	}
	if !o.editable() {
		return fail("order_locked")
	}
	l := &o.Lines[i]
	if l.State == LineDraft || l.State == LineVoid {
		return fail("no_line")
	}
	l.State, l.Reason = LineVoid, reason
	for k := range w.Tickets {
		if w.Tickets[k].ID == l.Ticket {
			for j := range w.Tickets[k].Lines {
				if w.Tickets[k].Lines[j].Line == l.ID {
					w.Tickets[k].Lines[j].Void = true
				}
			}
			w.Tickets[k].Rev++
			w.touchTicket(&w.Tickets[k])
		}
	}
	w.touchOrder(o)
	w.refresh(o)
	return nil
}

// Comp makes a line free of charge with a reason. Only a manager may comp.
func (w *World) Comp(orderID, lineID int, reason string, by Role) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	if by != Manager {
		return fail("manager_only")
	}
	i := o.line(lineID)
	if i < 0 || o.Lines[i].State == LineVoid {
		return fail("no_line")
	}
	if reason == "" {
		return fail("reason")
	}
	if !o.editable() {
		return fail("order_locked")
	}
	o.Lines[i].Comp, o.Lines[i].Reason = true, reason
	w.touchOrder(o)
	return nil
}

// ApplyDiscount sets the bill-level discount. Only a manager may discount.
func (w *World) ApplyDiscount(orderID int, d Discount, by Role) error {
	o, err := w.order(orderID)
	if err != nil {
		return err
	}
	if by != Manager {
		return fail("manager_only")
	}
	if d.Percent < 0 || d.Percent > 10000 || d.Fixed < 0 || (d.Percent > 0 && d.Fixed > 0) {
		return fail("discount")
	}
	if (d.Percent > 0 || d.Fixed > 0) && d.Reason == "" {
		return fail("reason")
	}
	if !o.editable() {
		return fail("order_locked")
	}
	o.Discount = d
	w.touchOrder(o)
	return nil
}

// Bump marks a ticket done: the food is ready and served.
func (w *World) Bump(ticketID int) error {
	for k := range w.Tickets {
		t := &w.Tickets[k]
		if t.ID != ticketID {
			continue
		}
		if t.Done {
			return fail("already_done")
		}
		t.Done, t.DoneAt = true, w.Now
		t.Rev++
		w.touchTicket(t)
		if o := w.Orders[t.Order]; o != nil {
			for _, tl := range t.Lines {
				if i := o.line(tl.Line); i >= 0 && o.Lines[i].State == LineFired {
					o.Lines[i].State = LineReady
				}
			}
			w.touchOrder(o)
			w.refresh(o)
		}
		w.Rev++
		return nil
	}
	return fail("no_ticket")
}

// Recall reopens a bumped ticket.
func (w *World) Recall(ticketID int) error {
	for k := range w.Tickets {
		t := &w.Tickets[k]
		if t.ID != ticketID || !t.Done {
			continue
		}
		t.Done, t.DoneAt = false, 0
		t.Rev++
		w.touchTicket(t)
		if o := w.Orders[t.Order]; o != nil {
			for _, tl := range t.Lines {
				if i := o.line(tl.Line); i >= 0 && o.Lines[i].State == LineReady {
					o.Lines[i].State = LineFired
				}
			}
			w.touchOrder(o)
			w.refresh(o)
		}
		w.Rev++
		return nil
	}
	return fail("no_ticket")
}

// SnapshotOrder returns a deep copy of an order for undo.
func (w *World) SnapshotOrder(id int) *Order {
	if o := w.Orders[id]; o != nil {
		return o.Clone()
	}
	return nil
}

// RestoreOrder replaces an order with a snapshot taken by SnapshotOrder.
func (w *World) RestoreOrder(s *Order) {
	if s == nil || w.Orders[s.ID] == nil {
		return
	}
	c := s.Clone()
	cur := w.Orders[s.ID]
	c.Rev = cur.Rev
	// A snapshot may predate a Move. Undo takes back the ordering change, not
	// the move, so the order stays at the table that now holds it; otherwise
	// later changes would mark the old table and leave the real one stale.
	c.Table, c.TableName = cur.Table, cur.TableName
	w.Orders[s.ID] = c
	w.touchOrder(c)
	w.refresh(c)
}

// refresh recomputes the status of the table that owns the order.
func (w *World) refresh(o *Order) {
	i := w.tableIdx(o.Table)
	if i < 0 || w.Tables[i].Order != o.ID {
		return
	}
	st := w.Tables[i].Status
	switch {
	case o.Paid:
		st = Paid
	case o.Billing:
		st = BillRequested
	default:
		sent, pending := false, false
		for _, l := range o.Lines {
			switch l.State {
			case LineHeld, LineReady:
				sent = true
			case LineFired:
				sent, pending = true, true
			}
		}
		switch {
		case !sent && len(o.Lines) > 0:
			st = Ordering
		case !sent:
			st = Seated
		case pending:
			st = Waiting
		default:
			st = Eating
		}
	}
	if st != w.Tables[i].Status {
		w.Tables[i].Status = st
		w.touchTable(i)
	}
}
