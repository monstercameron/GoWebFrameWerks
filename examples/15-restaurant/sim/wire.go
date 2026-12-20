package sim

import (
	"cmp"
	"maps"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
)

// Encode writes the simulation state.
func (s *Sim) Encode(out *wire.Writer) {
	out.Uint(s.Seed)
	out.Uint(s.Rng.S)
	out.Int(s.Acc)
	out.Int(s.NextArrive)
	out.Bool(s.Rush)
	out.Len(len(s.Plans))
	for _, p := range s.Plans {
		out.Int(int64(p.Order))
		out.Int(int64(p.Stage))
		out.Int(p.At)
	}
	keys := slices.Sorted(maps.Keys(s.Due))
	out.Len(len(keys))
	for _, k := range keys {
		out.Int(int64(k))
		out.Int(s.Due[k])
	}
	out.Int(int64(s.Served))
}

// Decode reads a simulation written by Encode.
func Decode(in *wire.Reader) (*Sim, error) {
	s := &Sim{Due: map[int]int64{}}
	s.Seed, s.Rng.S, s.Acc, s.NextArrive, s.Rush = in.Uint(), in.Uint(), in.Int(), in.Int(), in.Bool()
	n := in.Len()
	if n > 0 {
		s.Plans = make([]Plan, 0, n)
	}
	for i := 0; i < n; i++ {
		s.Plans = append(s.Plans, Plan{Order: int(in.Int()), Stage: int(in.Int()), At: in.Int()})
	}
	n = in.Len()
	for i := 0; i < n; i++ {
		k := int(in.Int())
		s.Due[k] = in.Int()
	}
	s.Served = int(in.Int())
	return s, in.Err()
}

// EncodeMeta writes the simulation state that is not tied to a table: the
// seed, the random generator, the clock accumulators and the served count.
func (s *Sim) EncodeMeta(out *wire.Writer) {
	out.Uint(s.Seed)
	out.Uint(s.Rng.S)
	out.Int(s.Acc)
	out.Int(s.NextArrive)
	out.Bool(s.Rush)
	out.Int(int64(s.Served))
}

// DecodeMeta reads a record written by EncodeMeta into a fresh simulation.
func DecodeMeta(in *wire.Reader) (*Sim, error) {
	s := &Sim{Due: map[int]int64{}}
	s.Seed, s.Rng.S, s.Acc, s.NextArrive, s.Rush = in.Uint(), in.Uint(), in.Int(), in.Int(), in.Bool()
	s.Served = int(in.Int())
	return s, in.Err()
}

// ApplyMeta copies the non-table state of m into s, keeping its plans.
func (s *Sim) ApplyMeta(m *Sim) {
	s.Seed, s.Rng, s.Acc, s.NextArrive, s.Rush, s.Served = m.Seed, m.Rng, m.Acc, m.NextArrive, m.Rush, m.Served
}

// EncodeSlot writes the plans of tables lo up to hi and the due times of the
// given kitchen tickets, to follow the world's slot record that lists them.
func (s *Sim) EncodeSlot(out *wire.Writer, lo, hi int, tickets []int) {
	hi = min(hi, len(s.Plans))
	out.Len(max(hi-lo, 0))
	for i := lo; i < hi; i++ {
		p := s.Plans[i]
		out.Int(int64(p.Order))
		out.Int(int64(p.Stage))
		out.Int(p.At)
	}
	for _, id := range tickets {
		due, ok := s.Due[id]
		out.Bool(ok)
		if ok {
			out.Int(due)
		}
	}
}

// SlotState is the simulation part of a saved slot.
type SlotState struct {
	Plans []Plan
	// Tickets are the slot's tickets, whether or not they have a due time.
	Tickets []int
	// Due holds the due times of the slot's tickets, keyed by ticket ID.
	Due map[int]int64
}

// DecodeSlot reads what EncodeSlot wrote for the given tickets.
func DecodeSlot(in *wire.Reader, tickets []int) (SlotState, error) {
	st := SlotState{Tickets: tickets}
	n := in.Len()
	st.Plans = make([]Plan, 0, n)
	for i := 0; i < n; i++ {
		st.Plans = append(st.Plans, Plan{Order: int(in.Int()), Stage: int(in.Int()), At: in.Int()})
	}
	for _, id := range tickets {
		if in.Bool() {
			if st.Due == nil {
				st.Due = map[int]int64{}
			}
			st.Due[id] = in.Int()
		}
	}
	return st, in.Err()
}

// ApplySlot installs the plans of the slot starting at table lo and the due
// times of its tickets.
func (s *Sim) ApplySlot(lo int, st SlotState) {
	if len(s.Plans) < lo+len(st.Plans) {
		plans := make([]Plan, lo+len(st.Plans))
		copy(plans, s.Plans)
		s.Plans = plans
	}
	copy(s.Plans[lo:], st.Plans)
	if s.Due == nil {
		s.Due = map[int]int64{}
	}
	for _, id := range st.Tickets {
		delete(s.Due, id)
	}
	for id, due := range st.Due {
		s.Due[id] = due
	}
}

// PruneDue forgets the due time of every ticket the world no longer holds.
func (s *Sim) PruneDue(w *pos.World) {
	for id := range s.Due {
		if _, ok := slices.BinarySearchFunc(w.Tickets, id, func(t pos.Ticket, id int) int { return cmp.Compare(t.ID, id) }); !ok {
			delete(s.Due, id)
		}
	}
}
