package h

import (
	"context"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type loadingState struct {
	hasLoaded  atomic.Bool
	refreshing *rx.Signal[bool]
}

// Loading renders fallback only until the first load completes (whenPending
// becomes false once). Once loaded, subsequent refetches where whenPending
// toggles back to true keep child mounted without flashing fallback.
//
// This complements h.Suspense for explicit boolean pending states.
func Loading(whenPending rx.Getter[bool], fallback Node, child func(ctx context.Context) Node) Node {
	return LoadingWithRefresh(whenPending, fallback, func(ctx context.Context, _ rx.Read[bool]) Node {
		if child == nil {
			return None()
		}
		return child(ctx)
	})
}

// LoadingWithRefresh behaves like Loading while also passing a reactive
// refreshing signal to child so it can render a non-disruptive refresh
// indicator during subsequent refetches without unmounting.
func LoadingWithRefresh(whenPending rx.Getter[bool], fallback Node, child func(ctx context.Context, refreshing rx.Read[bool]) Node) Node {
	if fallback == nil {
		fallback = None()
	}
	st := &loadingState{
		refreshing: rx.New(false),
	}
	return &view.CondNode{
		When: func(tok view.TrackToken) bool {
			t := toTrack(tok)
			pending := false
			if whenPending != nil {
				pending = whenPending(t)
			}
			if st.hasLoaded.Load() {
				st.refreshing.Set(pending)
				return true
			}
			if !pending {
				st.hasLoaded.Store(true)
				st.refreshing.Set(false)
				return true
			}
			st.refreshing.Set(false)
			return false
		},
		Then: func(ctx context.Context) Node {
			if child == nil {
				return None()
			}
			return child(ctx, st.refreshing)
		},
		Otherwise: func(_ context.Context) Node {
			return fallback
		},
	}
}

// RevealOrder controls the order in which Reveal slots transition from their
// Fallback to their rendered content.
type RevealOrder uint8

const (
	// RevealForwards reveals slot i only once slots 0..i are all ready.
	RevealForwards RevealOrder = iota
	// RevealBackwards reveals slot i only once slots i..N-1 are all ready.
	RevealBackwards
	// RevealTogether holds all slots on their Fallbacks until every slot is
	// ready, then reveals all slots simultaneously.
	RevealTogether
)

// RevealSlot describes one coordinated slot inside Reveal.
type RevealSlot struct {
	Ready    rx.Getter[bool]
	Fallback Node
	Render   func(ctx context.Context) Node
}

func isRevealSlotReady(slot RevealSlot, t *rx.Track) bool {
	if slot.Ready == nil {
		return true
	}
	return slot.Ready(t)
}

// Reveal coordinates multiple independent loading slots so they appear in a
// predictable order (forwards, backwards, or together) instead of popping in
// out of order. Returns None() if no slots are provided.
func Reveal(order RevealOrder, slots ...RevealSlot) Node {
	if len(slots) == 0 {
		return None()
	}
	cp := make([]RevealSlot, len(slots))
	copy(cp, slots)

	items := make([]Item, len(cp))
	for i := range cp {
		idx := i
		slot := cp[idx]
		fb := slot.Fallback
		if fb == nil {
			fb = None()
		}
		render := slot.Render
		if render == nil {
			render = func(context.Context) Node { return None() }
		}

		var canReveal rx.Getter[bool]
		switch order {
		case RevealBackwards:
			canReveal = func(t *rx.Track) bool {
				for j := idx; j < len(cp); j++ {
					if !isRevealSlotReady(cp[j], t) {
						return false
					}
				}
				return true
			}
		case RevealTogether:
			canReveal = func(t *rx.Track) bool {
				for j := 0; j < len(cp); j++ {
					if !isRevealSlotReady(cp[j], t) {
						return false
					}
				}
				return true
			}
		default: // RevealForwards
			canReveal = func(t *rx.Track) bool {
				for j := 0; j <= idx; j++ {
					if !isRevealSlotReady(cp[j], t) {
						return false
					}
				}
				return true
			}
		}

		items[idx] = IfElse(canReveal, render, func(context.Context) Node {
			return fb
		})
	}
	return Fragment(items...)
}
