package restaurant

import (
	"context"
	"math"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ItemName returns an item's name in the active language, tracking the locale.
func (s *Store) ItemName(t *rx.Track, id string) string {
	loc := i18n.Locale(s.ctx)(t)
	it, _ := s.Menu.Item(id)
	return it.Name.In(loc)
}

// LineModifiers returns the selected options of a line in the active language.
func (s *Store) LineModifiers(t *rx.Track, sel []menu.Sel) string {
	return s.Menu.Label(sel, i18n.Locale(s.ctx)(t))
}

// OrderOf returns the live order at a table, tracked.
func (s *Store) OrderOf(t *rx.Track, tableID int) (pos.Order, bool) {
	tb, ok := s.Tables.Get(t, tableID)
	if !ok || tb.Order == 0 {
		return pos.Order{}, false
	}
	return s.Orders.Get(t, tb.Order)
}

// Staff returns a team member's name.
func (s *Store) StaffName(id string) string { return s.W.StaffByID(id).Name }

// Totals prices an order including drafts.
func (s *Store) Totals(o pos.Order) pos.Totals { return s.W.Preview(&o) }

// UserID is the staff member acting under the current role.
func (s *Store) UserID(t *rx.Track) string {
	switch s.CurrentRole(t) {
	case pos.Bartender:
		return "b1"
	case pos.Manager:
		return "m1"
	}
	return "s1"
}

// newValue creates a signal for a type that is not comparable. Every Set
// notifies, which is right for small whole-value state such as a selection.
func newValue[T any](v T) *rx.Signal[T] {
	return rx.NewEqual(v, func(T, T) bool { return false })
}

// countingMoney formats an amount that eases toward its target on an
// overdamped spring (damping above 2*sqrt(stiffness*mass)), so the figure
// settles without ever passing the final value.
func (s *Store) countingMoney(ctx context.Context, get rx.Getter[money.Amount]) rx.Getter[string] {
	sp := anim.NewSpringSignal(ctx, anim.SpringConfig{Stiffness: 220, Damping: 34, Mass: 1, Precision: 0.4},
		func(t *rx.Track) float64 { return float64(get(t)) })
	return s.MoneyFn(func(t *rx.Track) money.Amount { return money.Amount(math.Round(sp.Get(t))) })
}
