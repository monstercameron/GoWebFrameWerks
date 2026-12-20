package pos

// Changes records which parts of a World were touched since the owner last
// took them. A mutation marks the table, order and ticket it changed, so a
// consumer (the reactive store, the saver) can rebuild exactly those instead
// of walking the whole floor.
//
// The zero value reports no change. A new, decoded or cloned World starts with
// All set, because nothing is known about what a consumer already holds.
type Changes struct {
	// All means the consumer must rebuild everything.
	All bool
	// Tables holds indices into World.Tables.
	Tables map[int]struct{}
	// Orders holds order IDs; an ID that is no longer in World.Orders was removed.
	Orders map[int]struct{}
	// Tickets holds ticket IDs; an ID that is no longer in World.Tickets was removed.
	Tickets map[int]struct{}
	// Wait and Res report that the waitlist or the reservations changed.
	Wait, Res bool
}

// maxKeptSet is the largest dirty set that is cleared in place. A map keeps
// its buckets after clear, so a set that once held thousands is dropped rather
// than walked on every later tick.
const maxKeptSet = 256

func markSet(m *map[int]struct{}, id int) {
	if *m == nil {
		*m = map[int]struct{}{}
	}
	(*m)[id] = struct{}{}
}

func resetSet(m *map[int]struct{}) {
	if len(*m) > maxKeptSet {
		*m = nil
		return
	}
	clear(*m)
}

// Empty reports whether nothing was marked.
func (c *Changes) Empty() bool {
	return !c.All && !c.Wait && !c.Res && len(c.Tables) == 0 && len(c.Orders) == 0 && len(c.Tickets) == 0
}

// Reset forgets every mark. The consumer calls it after it has rebuilt.
func (c *Changes) Reset() {
	c.All, c.Wait, c.Res = false, false, false
	resetSet(&c.Tables)
	resetSet(&c.Orders)
	resetSet(&c.Tickets)
}

// MarkTableAt marks the table at index i as changed without bumping any
// revision. The simulation uses it for state of its own that is saved with the
// table.
func (w *World) MarkTableAt(i int) { markSet(&w.Changes.Tables, i) }

// MarkTable marks the table with the given ID, like MarkTableAt.
func (w *World) MarkTable(id int) {
	if i := w.tableIdx(id); i >= 0 {
		w.MarkTableAt(i)
	}
}

func (w *World) touchTable(i int) {
	w.Tables[i].Rev++
	w.Rev++
	w.MarkTableAt(i)
}

func (w *World) touchOrder(o *Order) {
	o.Rev++
	w.Rev++
	markSet(&w.Changes.Orders, o.ID)
	w.MarkTable(o.Table)
}

// touchTicket marks a ticket whose content the caller already changed. The
// ticket's table is marked too, because tickets are saved with their table.
func (w *World) touchTicket(t *Ticket) {
	markSet(&w.Changes.Tickets, t.ID)
	w.MarkTable(t.Table)
}

func (w *World) touchWait() {
	w.Rev++
	w.Changes.Wait = true
}

func (w *World) touchRes() {
	w.Rev++
	w.Changes.Res = true
}
