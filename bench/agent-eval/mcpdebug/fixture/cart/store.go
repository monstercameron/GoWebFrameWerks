// Package cart is the seeded-bug fixture for the agent-eval mcpdebug scenario.
//
// Intended behaviour: the header badge shows the number of items in the cart
// (apples plus pears). The badge is driven by the cart.count signal, which a
// post-mount effect keeps in sync with the per-product signals.
package cart

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Store holds the cart state.
type Store struct {
	Apples *rx.Signal[int]
	Pears  *rx.Signal[int]
	Count  *rx.Signal[int]
}

// NewStore creates the cart and wires the count sync effect.
func NewStore(ctx context.Context) *Store {
	s := &Store{
		Apples: rx.New(0).DevKey("cart.apples"),
		Pears:  rx.New(0).DevKey("cart.pears"),
		Count:  rx.New(0).DevKey("cart.count"),
	}
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		total := s.Apples.Get(rx.Untracked()) + s.Pears.Get(t)
		s.Count.Set(total)
	})
	return s
}

// AddApple adds one apple.
func (s *Store) AddApple() { s.Apples.Update(func(n int) int { return n + 1 }) }

// AddPear adds one pear.
func (s *Store) AddPear() { s.Pears.Update(func(n int) int { return n + 1 }) }
