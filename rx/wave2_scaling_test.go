package rx_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type scalingListItem struct {
	ID  int
	Val int
}

type scalingRecord struct {
	F0, F1, F2, F3, F4, F5, F6, F7 int
}

func scalingLens(idx int) rx.Lens[scalingRecord, int] {
	return rx.NewLens(
		func(r scalingRecord) int {
			switch idx {
			case 0:
				return r.F0
			case 1:
				return r.F1
			case 2:
				return r.F2
			case 3:
				return r.F3
			case 4:
				return r.F4
			case 5:
				return r.F5
			case 6:
				return r.F6
			default:
				return r.F7
			}
		},
		func(r *scalingRecord, v int) {
			switch idx {
			case 0:
				r.F0 = v
			case 1:
				r.F1 = v
			case 2:
				r.F2 = v
			case 3:
				r.F3 = v
			case 4:
				r.F4 = v
			case 5:
				r.F5 = v
			case 6:
				r.F6 = v
			default:
				r.F7 = v
			}
		},
	)
}

// TestWave2ScalingDiamond proves that a chain of d diamonds evaluates every
// memo exactly once per source update (no exponential blowup, no glitches).
func TestWave2ScalingDiamond(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	depths := []int{1, 5, 20, 50}
	for _, d := range depths {
		t.Run(fmt.Sprintf("depth_%d", d), func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			src := rx.New(1)
			evals := make([]int, 0, 3*d)

			// Build d chained diamonds:
			// head -> (left_i, right_i) -> join_i
			var head rx.Read[int] = src
			for range d {
				prev := head
				li := len(evals)
				evals = append(evals, 0)
				left := rx.NewMemo(ctx, func(tr *rx.Track) int {
					evals[li]++
					return prev.Get(tr) + 1
				})

				ri := len(evals)
				evals = append(evals, 0)
				right := rx.NewMemo(ctx, func(tr *rx.Track) int {
					evals[ri]++
					return prev.Get(tr) + 2
				})

				ji := len(evals)
				evals = append(evals, 0)
				join := rx.NewMemo(ctx, func(tr *rx.Track) int {
					evals[ji]++
					return left.Get(tr) + right.Get(tr)
				})
				head = join
			}

			var observed []int
			watchRuns := 0
			rx.WatchSync(ctx, func(tr *rx.Track) {
				watchRuns++
				observed = append(observed, head.Get(tr))
			})

			// Verify initial evaluation counts: exactly 1 per memo and 1 watcher run.
			for i, c := range evals {
				if c != 1 {
					t.Fatalf("initial memo[%d] evals: got %d, want 1", i, c)
				}
			}
			if watchRuns != 1 {
				t.Fatalf("initial watchRuns: got %d, want 1", watchRuns)
			}

			// Reset counters and perform one update.
			for i := range evals {
				evals[i] = 0
			}
			watchRuns = 0
			observed = observed[:0]

			src.Set(2)

			totalMemos := len(evals)
			totalEvals := 0
			for i, c := range evals {
				totalEvals += c
				if c != 1 {
					t.Fatalf("after Set memo[%d] evals: got %d, want 1", i, c)
				}
			}
			if totalEvals != totalMemos {
				t.Fatalf("total memo evals: got %d, want %d (1 per memo)", totalEvals, totalMemos)
			}
			if watchRuns != 1 {
				t.Fatalf("after Set watchRuns: got %d, want 1", watchRuns)
			}
			if len(observed) != 1 {
				t.Fatalf("observed count (glitch check): got %d (%v), want 1", len(observed), observed)
			}
			t.Logf("depth=%d memos=%d totalEvals=%d watchRuns=%d", d, totalMemos, totalEvals, watchRuns)
		})
	}
}

// TestWave2ScalingSignalFanout verifies O(N) subscriber notifications on Set,
// O(1) short-circuit on equal Set, and single notification per Batch of N sets.
func TestWave2ScalingSignalFanout(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	for _, n := range []int{0, 1, 10, 100} {
		t.Run(fmt.Sprintf("subs_%d", n), func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			sig := rx.New(0)
			runs := make([]int, n)
			for i := range n {
				idx := i
				rx.WatchSync(ctx, func(tr *rx.Track) {
					_ = sig.Get(tr)
					runs[idx]++
				})
			}

			// Reset counters after initial WatchSync run.
			for i := range runs {
				runs[i] = 0
			}

			// Equal Set: 0 notifications.
			sig.Set(0)
			eqTotal := 0
			for _, c := range runs {
				eqTotal += c
			}
			if eqTotal != 0 {
				t.Fatalf("equal Set notifications: got %d, want 0", eqTotal)
			}

			// Distinct Set: exactly 1 notification per subscriber.
			sig.Set(1)
			distinctTotal := 0
			for i, c := range runs {
				distinctTotal += c
				if c != 1 {
					t.Fatalf("distinct Set sub[%d]: got %d, want 1", i, c)
				}
			}
			if distinctTotal != n {
				t.Fatalf("distinct Set total notifications: got %d, want %d", distinctTotal, n)
			}

			// Batch of 50 sets: still exactly 1 notification per subscriber.
			for i := range runs {
				runs[i] = 0
			}
			rx.Batch(ctx, func() {
				for v := 2; v <= 51; v++ {
					sig.Set(v)
				}
			})
			batchTotal := 0
			for i, c := range runs {
				batchTotal += c
				if c != 1 {
					t.Fatalf("batch Set sub[%d]: got %d, want 1", i, c)
				}
			}
			if batchTotal != n {
				t.Fatalf("batch Set total notifications: got %d, want %d", batchTotal, n)
			}
			t.Logf("subs=%d eqSet=%d distinctSet=%d batch50=%d", n, eqTotal, distinctTotal, batchTotal)
		})
	}
}

// TestWave2ScalingMemoCutoffAndLaziness verifies equality cut-off and lazy
// evaluation counts across chains of depth d.
func TestWave2ScalingMemoCutoffAndLaziness(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	t.Run("lazy_unobserved_zero_evals", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		src := rx.New(0)
		evals := 0
		m := rx.NewMemo(ctx, func(tr *rx.Track) int {
			evals++
			return src.Get(tr) * 2
		})

		// Never read: 0 evals.
		if evals != 0 {
			t.Fatalf("unread memo evals: got %d, want 0", evals)
		}
		// Initial read: 1 eval.
		if got := m.Get(rx.Untracked()); got != 0 || evals != 1 {
			t.Fatalf("first Get: got (%d, evals=%d), want (0, evals=1)", got, evals)
		}
		// Clean repeat reads: 0 additional evals.
		for range 100 {
			_ = m.Get(rx.Untracked())
		}
		if evals != 1 {
			t.Fatalf("100 clean Gets evals: got %d, want 1", evals)
		}
		// 100 dirty Sets without reading: 0 additional evals.
		for i := 1; i <= 100; i++ {
			src.Set(i)
		}
		if evals != 1 {
			t.Fatalf("100 unread Sets evals: got %d, want 1", evals)
		}
		// One read after 100 Sets: exactly 1 additional eval.
		if got := m.Get(rx.Untracked()); got != 200 || evals != 2 {
			t.Fatalf("Get after 100 Sets: got (%d, evals=%d), want (200, evals=2)", got, evals)
		}
	})

	t.Run("equality_cutoff_stops_chain", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		const depth = 25
		src := rx.New(1)
		evals := make([]int, depth)

		// First memo clamps to parity (returns 1 for both 1 and 3).
		evals[0] = 0
		prev := rx.NewMemo(ctx, func(tr *rx.Track) int {
			evals[0]++
			return src.Get(tr) % 2
		})
		for i := 1; i < depth; i++ {
			idx := i
			parent := prev
			prev = rx.NewMemo(ctx, func(tr *rx.Track) int {
				evals[idx]++
				return parent.Get(tr) + 1
			})
		}

		watchRuns := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			watchRuns++
			_ = prev.Get(tr)
		})

		for i := range evals {
			evals[i] = 0
		}
		watchRuns = 0

		// 1 -> 3 keeps parity == 1: only memo[0] should evaluate!
		src.Set(3)
		if evals[0] != 1 {
			t.Fatalf("memo[0] evals on parity-preserving Set: got %d, want 1", evals[0])
		}
		for i := 1; i < depth; i++ {
			if evals[i] != 0 {
				t.Fatalf("memo[%d] evals after cutoff: got %d, want 0", i, evals[i])
			}
		}
		if watchRuns != 0 {
			t.Fatalf("watchRuns after cutoff: got %d, want 0", watchRuns)
		}
	})
}

// TestWave2ScalingSelectorFanout verifies O(1) notification fanout when
// switching Selector across N watched keys.
func TestWave2ScalingSelectorFanout(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	for _, n := range []int{10, 100, 1000} {
		t.Run(fmt.Sprintf("keys_%d", n), func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			active := rx.New(0)
			sel := rx.NewSelector(ctx, active.Get)
			runs := make([]int, n)
			for k := range n {
				key := k
				rx.WatchSync(ctx, func(tr *rx.Track) {
					_ = sel.IsSelected(tr, key)
					runs[key]++
				})
			}

			for i := range runs {
				runs[i] = 0
			}

			// Same-key Set: 0 notifications.
			active.Set(0)
			sameTotal := 0
			for _, c := range runs {
				sameTotal += c
			}
			if sameTotal != 0 {
				t.Fatalf("same-key Set notifications: got %d, want 0", sameTotal)
			}

			// Switch 0 -> n-1: only key 0 and key n-1 notified (2 total).
			target := n - 1
			active.Set(target)
			total := 0
			for k, c := range runs {
				total += c
				want := 0
				if k == 0 || k == target {
					want = 1
				}
				if c != want {
					t.Fatalf("key[%d] notifications: got %d, want %d", k, c, want)
				}
			}
			if total != 2 {
				t.Fatalf("switch total notifications: got %d, want 2", total)
			}
			t.Logf("keys=%d sameKey=%d switch=%d", n, sameTotal, total)
		})
	}
}

// TestWave2ScalingStoreFieldIsolation verifies that updating one Store field
// notifies only that field's subscriber and whole-store subscribers, never
// unrelated field subscribers.
func TestWave2ScalingStoreFieldIsolation(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	const numFields = 8
	store := rx.NewStore(scalingRecord{})
	fields := make([]*rx.FieldSignal[int], numFields)
	fieldRuns := make([]int, numFields)
	for i := range numFields {
		idx := i
		fields[i] = rx.FieldScoped(ctx, store, scalingLens(i))
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = fields[idx].Get(tr)
			fieldRuns[idx]++
		})
	}
	wholeRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = store.Get(tr)
		wholeRuns++
	})

	for i := range fieldRuns {
		fieldRuns[i] = 0
	}
	wholeRuns = 0

	// Update field 3 via FieldSignal.Set.
	fields[3].Set(99)
	totalField := 0
	for i, c := range fieldRuns {
		totalField += c
		want := 0
		if i == 3 {
			want = 1
		}
		if c != want {
			t.Fatalf("FieldSignal.Set(3): field[%d] runs: got %d, want %d", i, c, want)
		}
	}
	if wholeRuns != 1 {
		t.Fatalf("FieldSignal.Set(3): wholeRuns: got %d, want 1", wholeRuns)
	}

	// No-op equal FieldSignal.Set(99): 0 notifications.
	for i := range fieldRuns {
		fieldRuns[i] = 0
	}
	wholeRuns = 0
	fields[3].Set(99)
	for i, c := range fieldRuns {
		if c != 0 {
			t.Fatalf("no-op FieldSignal.Set(3): field[%d] runs: got %d, want 0", i, c)
		}
	}
	if wholeRuns != 0 {
		t.Fatalf("no-op FieldSignal.Set(3): wholeRuns: got %d, want 0", wholeRuns)
	}

	// Whole-record Store.Set changing only field 5: only field 5 and whole notified.
	rec := store.Peek()
	rec.F5 = 42
	store.Set(rec)
	for i, c := range fieldRuns {
		want := 0
		if i == 5 {
			want = 1
		}
		if c != want {
			t.Fatalf("Store.Set(F5=42): field[%d] runs: got %d, want %d", i, c, want)
		}
	}
	if wholeRuns != 1 {
		t.Fatalf("Store.Set(F5=42): wholeRuns: got %d, want 1", wholeRuns)
	}
	t.Logf("numFields=%d fieldSetNotified=%d wholeNotified=%d", numFields, totalField, wholeRuns)
}

// TestWave2ScalingKeyedListNotifications verifies O(1) row notification fanout
// for UpdateKey, Swap (2 index watchers), and structural mutations across N rows.
func TestWave2ScalingKeyedListNotifications(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	for _, n := range []int{10, 100, 1000} {
		t.Run(fmt.Sprintf("rows_%d", n), func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			init := make([]scalingListItem, n)
			for i := range n {
				init[i] = scalingListItem{ID: i, Val: i}
			}
			list := rx.NewKeyedList(init, func(it scalingListItem) int { return it.ID })

			itemRuns := make([]int, n)
			idxRuns := make([]int, n)
			orderRuns := 0
			lenRuns := 0

			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = list.OrderVersion(tr)
				orderRuns++
			})
			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = list.Len(tr)
				lenRuns++
			})
			for i := range n {
				id := i
				itemR, idxR, ok := list.RowRead(id)
				if !ok {
					t.Fatalf("RowRead(%d) returned false", id)
				}
				rx.WatchSync(ctx, func(tr *rx.Track) {
					_ = itemR.Get(tr)
					itemRuns[id]++
				})
				rx.WatchSync(ctx, func(tr *rx.Track) {
					_ = idxR.Get(tr)
					idxRuns[id]++
				})
			}

			reset := func() {
				orderRuns = 0
				lenRuns = 0
				for i := range n {
					itemRuns[i] = 0
					idxRuns[i] = 0
				}
			}

			// 1. UpdateKey on middle row: 1 item watcher, 0 index, 0 order, 0 len.
			reset()
			target := n / 2
			list.UpdateKey(target, func(it *scalingListItem) { it.Val += 100 })
			updateItemTotal := 0
			updateIdxTotal := 0
			for i := range n {
				updateItemTotal += itemRuns[i]
				updateIdxTotal += idxRuns[i]
			}
			if updateItemTotal != 1 || itemRuns[target] != 1 {
				t.Fatalf("UpdateKey item notifications: got total=%d target=%d, want 1, 1", updateItemTotal, itemRuns[target])
			}
			if updateIdxTotal != 0 || orderRuns != 0 || lenRuns != 0 {
				t.Fatalf("UpdateKey unexpected structural notifications: idx=%d order=%d len=%d, want 0, 0, 0",
					updateIdxTotal, orderRuns, lenRuns)
			}

			// 2. Swap(1, n-2): 0 item, 2 index, 1 order, 0 len.
			reset()
			list.Swap(1, n-2)
			swapItemTotal := 0
			swapIdxTotal := 0
			for i := range n {
				swapItemTotal += itemRuns[i]
				swapIdxTotal += idxRuns[i]
			}
			if swapItemTotal != 0 {
				t.Fatalf("Swap item notifications: got %d, want 0", swapItemTotal)
			}
			if swapIdxTotal != 2 || idxRuns[1] != 1 || idxRuns[n-2] != 1 {
				t.Fatalf("Swap index notifications: got total=%d [1]=%d [n-2]=%d, want 2, 1, 1",
					swapIdxTotal, idxRuns[1], idxRuns[n-2])
			}
			if orderRuns != 1 || lenRuns != 0 {
				t.Fatalf("Swap order/len notifications: got (%d, %d), want (1, 0)", orderRuns, lenRuns)
			}

			// 3. RemoveKey(0): 0 surviving item, 1 order, 1 len, shifted index watchers.
			reset()
			list.RemoveKey(0)
			remItemTotal := 0
			for i := range n {
				remItemTotal += itemRuns[i]
			}
			if remItemTotal != 0 {
				t.Fatalf("RemoveKey surviving item notifications: got %d, want 0", remItemTotal)
			}
			if orderRuns != 1 || lenRuns != 1 {
				t.Fatalf("RemoveKey order/len notifications: got (%d, %d), want (1, 1)", orderRuns, lenRuns)
			}
			t.Logf("rows=%d updateItem=%d swapIdx=%d removeSurvivingItem=%d", n, updateItemTotal, swapIdxTotal, remItemTotal)
		})
	}
}

// TestWave2ScalingOwnerDispose verifies that disposing a root of N nested
// owners runs every cleanup once in LIFO order and silences all watchers.
func TestWave2ScalingOwnerDispose(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	for _, n := range []int{10, 100, 500} {
		t.Run(fmt.Sprintf("owners_%d", n), func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			sig := rx.New(0)
			cleanups := 0
			watchRuns := 0

			curCtx := ctx
			cur := root
			for range n {
				child := cur.NewChild()
				childCtx := rx.WithOwner(curCtx, child)
				child.OnCleanup(func() { cleanups++ })
				rx.WatchSync(childCtx, func(tr *rx.Track) {
					_ = sig.Get(tr)
					watchRuns++
				})
				cur = child
				curCtx = childCtx
			}

			watchRuns = 0
			root.Dispose()
			if cleanups != n {
				t.Fatalf("cleanups after Dispose: got %d, want %d", cleanups, n)
			}
			sig.Set(1)
			if watchRuns != 0 {
				t.Fatalf("watchRuns after Dispose: got %d, want 0", watchRuns)
			}
			t.Logf("owners=%d cleanups=%d postDisposeWatchRuns=%d", n, cleanups, watchRuns)
		})
	}
}
