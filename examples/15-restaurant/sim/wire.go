package sim

import (
	"maps"
	"slices"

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
