package sim

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

// Tick is the simulation step in restaurant seconds.
const Tick int64 = 5

// Party stages, in order.
const (
	stNone = iota
	stDrinks
	stFood
	stServe
	stDessertAsk
	stDessertServe
	stBill
	stPay
	stLeave
	stClean
)

// Plan is what the simulated party at one table will do next.
type Plan struct {
	Order int
	Stage int
	At    int64
}

// Sim is the simulation state. Everything is exported so it persists with the
// world. A Sim is driven by Step and never reads a clock: restaurant time is
// the world's clock, so the same seed and the same sequence of Step calls
// always give the same service.
type Sim struct {
	Seed       uint64
	Rng        Rand
	Acc        int64
	NextArrive int64
	Rush       bool
	// Pace multiplies the arrival rate. Zero and one mean the normal rate; it
	// lets tests and benchmarks keep a large floor busy. It is not saved.
	Pace   int
	Plans  []Plan
	Due    map[int]int64
	Served int
}

// New returns a simulation with the given seed.
func New(seed uint64) *Sim {
	return &Sim{Seed: seed, Rng: Rand{S: seed}, Due: map[int]int64{}}
}

var surnames = []string{"Adler", "Brandt", "Chen", "Duarte", "Evans", "Farouk", "Garcia", "Haas", "Ito", "Jovanovic",
	"Kaur", "Lopez", "Mbeki", "Novak", "Osei", "Petrov", "Quinn", "Rossi", "Silva", "Tanaka", "Ueda", "Vargas",
	"Weber", "Xu", "Yilmaz", "Zielinski", "Abbas", "Berg", "Costa", "Dubois"}

var notes = []string{"no onions", "allergy: tree nuts", "extra crispy", "sauce on the side", "birthday dessert", "gluten free please", "split plate"}

// Step advances the restaurant by dt seconds, playing the guests and the
// kitchen. It is safe to call with any dt; leftover seconds carry over.
func (s *Sim) Step(w *pos.World, dt int64) {
	if len(s.Plans) != len(w.Tables) {
		s.Plans = make([]Plan, len(w.Tables))
		w.Changes.All = true
	}
	if s.Due == nil {
		s.Due = map[int]int64{}
	}
	s.Acc += dt
	for s.Acc >= Tick {
		s.Acc -= Tick
		w.Advance(Tick)
		s.tick(w)
	}
}

func (s *Sim) tick(w *pos.World) {
	s.kitchen(w)
	s.reservations(w)
	s.arrivals(w)
	s.waitlist(w)
	for i := range w.Tables {
		s.table(w, i)
	}
}

func (s *Sim) kitchen(w *pos.World) {
	queued := 0
	for i := range w.Tickets {
		if t := &w.Tickets[i]; !t.Done && t.Station == menu.Kitchen {
			queued++
		}
	}
	for i := range w.Tickets {
		t := &w.Tickets[i]
		if t.Done {
			continue
		}
		due, ok := s.Due[t.ID]
		if !ok {
			n := int64(len(t.Lines))
			var d int64
			if t.Station == menu.Kitchen {
				d = 240 + 80*n + int64(t.Course)*60 + int64(s.Rng.Range(0, 300))
				d += int64(queued) * 12
				if s.Rush {
					d = d * 8 / 5
				}
			} else {
				d = 50 + 25*n + int64(s.Rng.Range(0, 120))
			}
			due = t.Fired + d
			s.Due[t.ID] = due
			w.MarkTable(t.Table) // the due time is saved with the table
		}
		if w.Now >= due {
			id := t.ID
			_ = w.Bump(id)
			delete(s.Due, id)
		}
	}
}

func (s *Sim) arrivals(w *pos.World) {
	if s.NextArrive == 0 {
		s.NextArrive = w.Now + 30
	}
	if w.Now < s.NextArrive {
		return
	}
	gap := 230
	if s.Rush {
		gap = 45
	}
	if s.Pace > 1 {
		gap = max(gap/s.Pace, 1)
	}
	s.NextArrive = w.Now + int64(gap*s.Rng.Range(40, 160)/100)
	size := [...]int{1, 2, 3, 4, 5, 6, 8}[s.Rng.Weighted(5, 40, 12, 28, 5, 6, 4)]
	name := surnames[s.Rng.Intn(len(surnames))]
	if !s.seat(w, size, name, 0) && len(w.Wait) < 14 {
		_, _ = w.AddWait(name, size, 10+s.Rng.Range(0, 25))
	}
}

func (s *Sim) waitlist(w *pos.World) {
	// RemoveWait builds a new slice rather than editing this one, so ranging over
	// the current slice is safe while entries are removed and costs no copy: the
	// loop runs every simulated second.
	for _, e := range w.Wait {
		if w.Now-e.Since > int64(30*60) {
			w.RemoveWait(e.ID)
			continue
		}
		if s.seat(w, e.Size, e.Name, e.ID) {
			return
		}
	}
}

func (s *Sim) reservations(w *pos.World) {
	for _, r := range append([]pos.Reservation(nil), w.Res...) {
		if r.Done || r.At > w.Now {
			continue
		}
		if r.Table != 0 {
			if t, _ := w.TableByID(r.Table); t.Status == pos.Reserved || t.Status == pos.Free {
				if _, err := w.Seat(r.Table, r.Size, s.serverFor(w, r.Table), r.Name); err == nil {
					s.plan(w, r.Table)
					w.CancelReservation(r.ID)
					continue
				}
			}
		}
		if s.seat(w, r.Size, r.Name, 0) {
			w.CancelReservation(r.ID)
		}
	}
}

// seat finds a table for the party. waitID, when non-zero, is removed from the
// waitlist on success.
func (s *Sim) seat(w *pos.World, size int, name string, waitID int) bool {
	best, tie := -1, 0
	for i, t := range w.Tables {
		if t.Status != pos.Free || t.MergedInto != 0 || t.Seats < size || t.Seats > size+2 {
			continue
		}
		if t.Section == pos.BarArea && size > 2 {
			continue
		}
		tie++
		if best < 0 || s.Rng.Intn(tie) == 0 {
			best = i
		}
	}
	if best < 0 && size > 4 {
		best = s.mergeFor(w, size)
	}
	if best < 0 {
		return false
	}
	id := w.Tables[best].ID
	if waitID != 0 {
		if _, err := w.SeatWait(waitID, id, s.serverFor(w, id)); err != nil {
			return false
		}
	} else if _, err := w.Seat(id, size, s.serverFor(w, id), name); err != nil {
		return false
	}
	s.plan(w, id)
	return true
}

func (s *Sim) mergeFor(w *pos.World, size int) int {
	// Tables are large, so they are read through pointers: this runs every
	// simulated second while a big party waits.
	for i := range w.Tables {
		a := &w.Tables[i]
		if a.Section != pos.Dining || a.Status != pos.Free || a.MergedInto != 0 || a.Seats != a.BaseSeats {
			continue
		}
		for j := i + 1; j < len(w.Tables); j++ {
			b := &w.Tables[j]
			if b.Section == a.Section && b.Status == pos.Free && b.MergedInto == 0 && a.Seats+b.Seats >= size && a.Seats+b.Seats <= size+3 {
				if w.Merge(a.ID, b.ID) == nil {
					return i
				}
			}
		}
	}
	return -1
}

func (s *Sim) serverFor(w *pos.World, tableID int) string {
	t, _ := w.TableByID(tableID)
	if t.Section == pos.BarArea {
		return "b1"
	}
	best, load := "s1", 99
	for _, id := range []string{"s1", "s2", "s3"} {
		n := 0
		for _, o := range w.Tables {
			if o.Server == id {
				n++
			}
		}
		if n < load {
			best, load = id, n
		}
	}
	return best
}

func (s *Sim) plan(w *pos.World, tableID int) {
	i := tableIndex(w, tableID)
	o := w.OrderOf(tableID)
	s.Plans[i] = Plan{Order: o.ID, Stage: stDrinks, At: w.Now + int64(s.Rng.Range(40, 120))}
	w.MarkTableAt(i)
}

func tableIndex(w *pos.World, id int) int {
	return max(w.TableIndex(id), 0)
}

// table advances the party at table index i. A plan that changed is marked on
// the world, because plans are saved with their table.
func (s *Sim) table(w *pos.World, i int) {
	p := &s.Plans[i]
	if p.Stage == stNone && w.Tables[i].Status != pos.NeedsCleaning {
		return // nothing to do for an idle, clean table
	}
	before := *p
	s.advance(w, i, p)
	if *p != before {
		w.MarkTableAt(i)
	}
}

func (s *Sim) advance(w *pos.World, i int, p *Plan) {
	t := w.Tables[i]
	if p.Stage == stNone {
		if t.Status == pos.NeedsCleaning {
			p.Stage, p.At = stClean, w.Now+int64(s.Rng.Range(90, 240))
		}
		return
	}
	o := w.Orders[p.Order]
	if p.Stage != stClean && o == nil {
		*p = Plan{}
		return
	}
	if w.Now < p.At {
		return
	}
	pending := func() bool {
		for _, l := range o.Lines {
			if l.State == pos.LineFired {
				return true
			}
		}
		return false
	}
	at := func(lo, hi int) int64 { return w.Now + int64(s.Rng.Range(lo, hi)) }
	switch p.Stage {
	case stDrinks:
		s.addDrinks(w, o)
		_, _ = w.Send(o.ID)
		p.Stage, p.At = stFood, at(150, 330)
	case stFood:
		s.addFood(w, o)
		if _, err := w.Send(o.ID); err != nil {
			p.At = at(30, 60)
			return
		}
		p.Stage, p.At = stServe, 0
	case stServe:
		if pending() {
			return
		}
		if p.At == 0 {
			p.At = at(240, 480)
			if s.Rng.Chance(25) {
				s.addDrinks(w, o)
				_, _ = w.Send(o.ID)
			}
			return
		}
		if c := o.NextHeldCourse(); c != 0 {
			_ = w.Fire(o.ID, c)
			p.At = 0
			s.maybeIncident(w, o)
			return
		}
		p.Stage, p.At = stDessertAsk, at(120, 360)
	case stDessertAsk:
		if s.Rng.Chance(65) {
			s.addDessert(w, o)
			if _, err := w.Send(o.ID); err == nil {
				p.Stage, p.At = stDessertServe, 0
				return
			}
		}
		p.Stage, p.At = stBill, 0
	case stDessertServe:
		if pending() {
			return
		}
		if p.At == 0 {
			p.At = at(240, 540)
			return
		}
		p.Stage, p.At = stBill, 0
	case stBill:
		if _, err := w.Send(o.ID); err != nil && !pos.IsCode(err, "nothing_to_send") {
			return
		}
		if pending() {
			return
		}
		if err := w.RequestBill(o.ID); err != nil {
			p.At = at(30, 60)
			return
		}
		p.Stage, p.At = stPay, at(60, 200)
	case stPay:
		s.pay(w, o)
		s.Served++
		p.Stage, p.At = stLeave, at(100, 280)
	case stLeave:
		_ = w.Release(t.ID)
		p.Stage, p.At = stClean, at(90, 240)
	case stClean:
		if t.Status == pos.NeedsCleaning {
			_ = w.Clean(t.ID)
		}
		if t.Seats != t.BaseSeats {
			_ = w.Split(t.ID)
		}
		*p = Plan{}
	}
}

func (s *Sim) maybeIncident(w *pos.World, o *pos.Order) {
	switch {
	case s.Rng.Chance(4):
		for _, l := range o.Lines {
			if l.State == pos.LineReady && !l.Comp {
				_ = w.Void(o.ID, l.ID, "guest changed their mind", pos.Manager)
				return
			}
		}
	case s.Rng.Chance(3):
		for _, l := range o.Lines {
			if l.State == pos.LineReady && !l.Comp {
				_ = w.Comp(o.ID, l.ID, "slow service", pos.Manager)
				return
			}
		}
	}
}

func (s *Sim) pick(w *pos.World, cat menu.Category) (menu.Item, bool) {
	// Two passes over the menu, counting and then choosing, so nothing is
	// allocated: the choice is the same one a slice of the available items gives.
	n := 0
	for _, it := range w.Menu.Items {
		if it.Cat == cat && !w.SoldOut[it.ID] {
			n++
		}
	}
	if n == 0 {
		return menu.Item{}, false
	}
	k := s.Rng.Intn(n)
	for _, it := range w.Menu.Items {
		if it.Cat != cat || w.SoldOut[it.ID] {
			continue
		}
		if k == 0 {
			return it, true
		}
		k--
	}
	return menu.Item{}, false
}

// add puts one random choice of a category on the order, picking valid
// modifiers.
func (s *Sim) add(w *pos.World, o *pos.Order, cat menu.Category, seat int) {
	it, ok := s.pick(w, cat)
	if !ok {
		return
	}
	var sel []menu.Sel
	for _, gid := range it.Groups {
		g := w.Menu.Groups[gid]
		n := g.Min
		if n == 0 && s.Rng.Chance(25) {
			n = 1
		}
		used := map[int]bool{}
		for k := 0; k < n && k < len(g.Options); k++ {
			j := s.Rng.Intn(len(g.Options))
			for used[j] {
				j = (j + 1) % len(g.Options)
			}
			used[j] = true
			sel = append(sel, menu.Sel{Group: gid, Option: g.Options[j].ID})
		}
	}
	note := ""
	if s.Rng.Chance(8) {
		note = notes[s.Rng.Intn(len(notes))]
	}
	_, _ = w.AddLine(o.ID, it.ID, 1, seat, sel, note)
}

func (s *Sim) addDrinks(w *pos.World, o *pos.Order) {
	for seat := 1; seat <= o.Covers; seat++ {
		switch s.Rng.Weighted(15, 25, 20, 20, 20) {
		case 0:
			continue
		case 1:
			s.add(w, o, menu.Wines, seat)
		case 2:
			s.add(w, o, menu.Beers, seat)
		case 3:
			s.add(w, o, menu.Cocktails, seat)
		case 4:
			s.add(w, o, menu.SoftDrinks, seat)
		}
	}
}

func (s *Sim) addFood(w *pos.World, o *pos.Order) {
	for seat := 1; seat <= o.Covers; seat++ {
		if s.Rng.Chance(60) {
			s.add(w, o, menu.Starters, seat)
		}
		if s.Rng.Chance(96) {
			s.add(w, o, menu.Mains, seat)
		}
	}
	for k := 0; k < o.Covers/2 && s.Rng.Chance(55); k++ {
		s.add(w, o, menu.Sides, 0)
	}
}

func (s *Sim) addDessert(w *pos.World, o *pos.Order) {
	for seat := 1; seat <= o.Covers; seat++ {
		if s.Rng.Chance(50) {
			s.add(w, o, menu.Desserts, seat)
		}
		if s.Rng.Chance(40) {
			s.add(w, o, menu.Coffee, seat)
		}
	}
}

func (s *Sim) pay(w *pos.World, o *pos.Order) {
	split := pos.Split{Mode: "whole"}
	switch s.Rng.Weighted(55, 15, 20, 10) {
	case 1:
		if o.Covers >= 3 {
			split = pos.Split{Mode: "even", N: min(o.Covers, s.Rng.Range(2, 4))}
		}
	case 2:
		if o.Covers >= 2 {
			split = pos.Split{Mode: "seat"}
		}
	}
	_ = w.SetSplit(o.ID, split)
	b := w.Bill(o.ID)
	for _, c := range b.Checks {
		if c.Left() <= 0 {
			continue
		}
		pct := [...]int{0, 10, 15, 18, 20, 25}[s.Rng.Weighted(5, 10, 25, 30, 20, 10)]
		base := b.TipBase.MulDiv(int64(c.Due), int64(max(b.Total, 1)))
		tip := pos.TipAmount(base, pct)
		left := c.Left()
		if s.Rng.Chance(8) && left > 2000 {
			part := left.MulDiv(40, 100)
			_, _ = w.Pay(o.ID, pos.PayReq{Check: c.ID, Tender: pos.Cash, Applied: part, Tendered: roundUp(part)})
			left -= part
		}
		if s.Rng.Chance(30) {
			_, _ = w.Pay(o.ID, pos.PayReq{Check: c.ID, Tender: pos.Cash, Applied: left, Tip: tip, Tendered: roundUp(left + tip)})
		} else {
			_, _ = w.Pay(o.ID, pos.PayReq{Check: c.ID, Tender: pos.Card, Applied: left, Tip: tip, Ref: "SIM-" + strconv.Itoa(w.Next.Payment+1)})
		}
	}
}

func roundUp(a money.Amount) money.Amount { return (a + 499) / 500 * 500 }
