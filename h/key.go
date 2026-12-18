package h

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type keyEntry[K comparable] struct {
	key K
	gen uint64
}

func (e keyEntry[K]) KeyString() string {
	return strconv.FormatUint(e.gen, 36)
}

func keyEntryID[K comparable](e keyEntry[K]) keyEntry[K] {
	return e
}

func keyEntryEq[K comparable](a, b keyEntry[K]) bool {
	return a.gen == b.gen && a.key == b.key
}

// Key declaratively resets and remounts the subtree whenever key(t) evaluates
// to a new comparable value. On key change, the previous subtree's rx.Owner is
// disposed (running OnUnmount while the old DOM is still attached, followed by
// OnCleanup), and render(childCtx, k) is called with a fresh rx.Owner.
//
// Implemented over a 1-element rx.KeyedListEqual + rx.WatchSync + h.For so it
// works uniformly across SSR, hydration, Wasm CSR, and testkit without new
// view.Node types.
func Key[K comparable](key rx.Getter[K], render func(ctx context.Context, k K) Node) Node {
	if key == nil || render == nil {
		return None()
	}
	return &view.CondNode{
		When: func(view.TrackToken) bool { return true },
		Then: func(ctx context.Context) view.Node {
			var (
				list    *rx.KeyedList[keyEntry[K], keyEntry[K]]
				curKey  K
				gen     uint64
				hasInit bool
			)
			if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					next := key(t)
					if !hasInit {
						hasInit = true
						curKey = next
						list = rx.NewKeyedListEqual(
							[]keyEntry[K]{{key: next, gen: gen}},
							keyEntryID[K],
							keyEntryEq[K],
						)
						return
					}
					if next != curKey {
						curKey = next
						gen++
						list.SetAll([]keyEntry[K]{{key: next, gen: gen}})
					}
				})
			} else {
				curKey = key(rx.Untracked())
				list = rx.NewKeyedListEqual(
					[]keyEntry[K]{{key: curKey, gen: gen}},
					keyEntryID[K],
					keyEntryEq[K],
				)
			}
			if list == nil {
				return None()
			}
			return For(list, func(rowCtx context.Context, item rx.Read[keyEntry[K]], _ rx.Read[int]) Node {
				return render(rowCtx, item.Peek().key)
			})
		},
	}
}

// KeySignal is a convenience wrapper around Key for reactive signals or
// read-only views.
func KeySignal[K comparable](key rx.Read[K], render func(ctx context.Context, k K) Node) Node {
	if key == nil || render == nil {
		return None()
	}
	return Key(key.Get, render)
}
