package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// waitUntilSolid lets every goroutine in the synctest bubble run until it is
// durably blocked, then requires cond to hold. It must be called inside synctest.Test.
func waitUntilSolid(t *testing.T, cond func() bool) {
	t.Helper()
	synctest.Wait()
	if !cond() {
		t.Fatal("condition not met once the bubble is idle")
	}
}

func TestAsyncMemoReactiveTrackingAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		idSig := rx.New(1)
		started := make(chan int, 8)
		canceled := make(chan int, 8)
		release1 := make(chan struct{})
		release2 := make(chan struct{})

		am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, asyncCtx context.Context) (string, error) {
			id := idSig.Get(tr)
			started <- id
			switch id {
			case 1:
				select {
				case <-release1:
					return "user-1", nil
				case <-asyncCtx.Done():
					canceled <- id
					return "", asyncCtx.Err()
				}
			case 2:
				select {
				case <-release2:
					return "user-2", nil
				case <-asyncCtx.Done():
					canceled <- id
					return "", asyncCtx.Err()
				}
			default:
				return "user-other", nil
			}
		})

		// Initial state: PendingInitial=true, Loading=true, Ready=false.
		if !am.IsPendingInitial(rx.Untracked()) || !am.IsLoading(rx.Untracked()) || am.IsReady(rx.Untracked()) {
			t.Fatalf("initial state got pendingInitial=%v loading=%v ready=%v",
				am.IsPendingInitial(rx.Untracked()), am.IsLoading(rx.Untracked()), am.IsReady(rx.Untracked()))
		}

		synctest.Wait()
		if got := <-started; got != 1 {
			t.Fatalf("first fetch id = %d, want 1", got)
		}

		// Mutate tracked dependency while run #1 is in flight -> cancels run #1 and starts run #2!
		idSig.Set(2)
		synctest.Wait()

		if got := <-canceled; got != 1 {
			t.Fatalf("expected run 1 to be canceled, got %d", got)
		}
		if got := <-started; got != 2 {
			t.Fatalf("second fetch id = %d, want 2", got)
		}

		// Release run #2 -> settles!
		close(release2)
		synctest.Wait()

		val, ready, err := am.Result(rx.Untracked())
		if !ready || err != nil || val != "user-2" {
			t.Fatalf("after run 2: got (%q, %v, %v), want (\"user-2\", true, nil)", val, ready, err)
		}
		if am.IsPendingInitial(rx.Untracked()) || am.IsLoading(rx.Untracked()) {
			t.Fatalf("expected settled state: pendingInitial=%v loading=%v",
				am.IsPendingInitial(rx.Untracked()), am.IsLoading(rx.Untracked()))
		}
		if am.Peek() != "user-2" || am.Get(rx.Untracked()) != "user-2" {
			t.Fatalf("Peek/Value mismatch: peek=%q val=%q", am.Peek(), am.Get(rx.Untracked()))
		}

		// Trigger refetch (default keepPrevious=true): Ready stays true and previous value stays visible!
		idSig.Set(1)
		synctest.Wait()
		if got := <-started; got != 1 {
			t.Fatalf("refetch id = %d, want 1", got)
		}
		if !am.IsLoading(rx.Untracked()) {
			t.Fatalf("expected Loading=true during refetch")
		}
		if am.IsPendingInitial(rx.Untracked()) {
			t.Fatalf("expected PendingInitial=false during refetch")
		}
		if !am.IsReady(rx.Untracked()) || am.Peek() != "user-2" {
			t.Fatalf("keepPrevious default failed: ready=%v val=%q", am.IsReady(rx.Untracked()), am.Peek())
		}

		// Disposing Owner cancels in-flight run #3 cleanly with zero leaked goroutines.
		root.Dispose()
		synctest.Wait()
		if got := <-canceled; got != 1 {
			t.Fatalf("expected dispose to cancel in-flight run 1, got %d", got)
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestAsyncMemoOptionsSuspenseAndMemoShortCircuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		baseCtx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		ctx, suspense := rx.WithSuspenseBoundary(baseCtx)

		// 1. SuspenseBoundary tracks PendingInitial and does NOT re-trigger on refetch.
		src := rx.New(2)
		parity := rx.NewMemo(ctx, func(tr *rx.Track) int {
			return src.Get(tr) % 2
		})

		var fetchCount atomic.Int32
		gate := make(chan struct{})
		am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, asyncCtx context.Context) (int, error) {
			p := parity.Get(tr)
			fetchCount.Add(1)
			select {
			case <-gate:
				return p * 100, nil
			case <-asyncCtx.Done():
				return 0, asyncCtx.Err()
			}
		}, rx.WithAsyncEqual(func(a, b int) bool { return a == b }))

		if !suspense.IsPending(rx.Untracked()) || suspense.PendingCount(rx.Untracked()) != 1 || suspense.PeekPending() != 1 {
			t.Fatalf("expected suspense pending count=1, got %d", suspense.PeekPending())
		}

		close(gate)
		synctest.Wait()

		if suspense.IsPending(rx.Untracked()) || suspense.PeekPending() != 0 {
			t.Fatalf("expected suspense pending count=0 after settle, got %d", suspense.PeekPending())
		}
		if fetchCount.Load() != 1 || am.Peek() != 0 {
			t.Fatalf("after settle: fetchCount=%d val=%d", fetchCount.Load(), am.Peek())
		}

		// Mutate src 2 -> 4: parity Memo evaluates to equal value (0 == 0),
		// so AsyncMemo MUST NOT refetch!
		src.Set(4)
		synctest.Wait()
		if fetchCount.Load() != 1 {
			t.Fatalf("expected AsyncMemo to short-circuit equal upstream Memo, fetchCount=%d", fetchCount.Load())
		}

		// Mutate src 4 -> 5: parity changes 0 -> 1, triggers refetch, suspense stays 0!
		var valNotifications int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = am.Get(tr)
			valNotifications++
		})
		src.Set(5)
		synctest.Wait()
		if fetchCount.Load() != 2 || am.Peek() != 100 {
			t.Fatalf("after parity change: fetchCount=%d val=%d", fetchCount.Load(), am.Peek())
		}
		if suspense.PeekPending() != 0 {
			t.Fatalf("refetch must not re-increment suspense, got %d", suspense.PeekPending())
		}
		if valNotifications != 2 {
			t.Fatalf("expected 2 value notifications (initial + changed), got %d", valNotifications)
		}

		// Refetch returning equal value (100) must suppress downstream Value(t) notification!
		am.Refetch()
		synctest.Wait()
		if fetchCount.Load() != 3 {
			t.Fatalf("expected Refetch to execute fetch, fetchCount=%d", fetchCount.Load())
		}
		if valNotifications != 2 {
			t.Fatalf("WithAsyncEqual failed to suppress equal value notification: got %d", valNotifications)
		}

		// 2. WithAsyncInitial starts Ready=true, PendingInitial=false, suspense=0.
		initGate := make(chan struct{})
		amInit := rx.NewAsyncMemo(ctx, func(_ *rx.Track, asyncCtx context.Context) (string, error) {
			select {
			case <-initGate:
				return "fresh", nil
			case <-asyncCtx.Done():
				return "", asyncCtx.Err()
			}
		}, rx.WithAsyncInitial("seed"))

		if !amInit.IsReady(rx.Untracked()) || amInit.IsPendingInitial(rx.Untracked()) || amInit.Peek() != "seed" {
			t.Fatalf("WithAsyncInitial state wrong: ready=%v pendingInitial=%v val=%q",
				amInit.IsReady(rx.Untracked()), amInit.IsPendingInitial(rx.Untracked()), amInit.Peek())
		}
		if suspense.PeekPending() != 0 {
			t.Fatalf("WithAsyncInitial must not suspend boundary, got %d", suspense.PeekPending())
		}
		close(initGate)
		synctest.Wait()
		if amInit.Peek() != "fresh" {
			t.Fatalf("WithAsyncInitial did not update to fresh, got %q", amInit.Peek())
		}

		// 3. WithAsyncKeepPrevious(false) clears Ready/Value during refetch.
		refetchGate := make(chan struct{})
		first := true
		amNoKeep := rx.NewAsyncMemo(ctx, func(_ *rx.Track, asyncCtx context.Context) (string, error) {
			if first {
				first = false
				return "v1", nil
			}
			select {
			case <-refetchGate:
				return "v2", nil
			case <-asyncCtx.Done():
				return "", asyncCtx.Err()
			}
		}, rx.WithAsyncKeepPrevious[string](false))
		synctest.Wait()
		if !amNoKeep.IsReady(rx.Untracked()) || amNoKeep.Peek() != "v1" {
			t.Fatalf("amNoKeep initial resolve failed: ready=%v val=%q", amNoKeep.IsReady(rx.Untracked()), amNoKeep.Peek())
		}
		amNoKeep.Refetch()
		if amNoKeep.IsReady(rx.Untracked()) || amNoKeep.Peek() != "" || !amNoKeep.IsLoading(rx.Untracked()) || amNoKeep.IsPendingInitial(rx.Untracked()) {
			t.Fatalf("WithAsyncKeepPrevious(false) refetch state wrong: ready=%v val=%q loading=%v pendingInitial=%v",
				amNoKeep.IsReady(rx.Untracked()), amNoKeep.Peek(), amNoKeep.IsLoading(rx.Untracked()), amNoKeep.IsPendingInitial(rx.Untracked()))
		}
		close(refetchGate)
		synctest.Wait()
		if !amNoKeep.IsReady(rx.Untracked()) || amNoKeep.Peek() != "v2" {
			t.Fatalf("amNoKeep refetch resolve failed: ready=%v val=%q", amNoKeep.IsReady(rx.Untracked()), amNoKeep.Peek())
		}
	})
}

func TestAsyncMemoErrorRecoveryAndPanicBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var reportedErr error
		root.SetErrorHandler(func(err error) bool {
			reportedErr = err
			return true
		})

		mode := rx.New("err")
		boom := errors.New("network boom")
		am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, _ context.Context) (string, error) {
			switch mode.Get(tr) {
			case "err":
				return "", boom
			case "panic":
				panic("kaboom")
			default:
				return "ok", nil
			}
		})

		synctest.Wait()
		if !errors.Is(am.Err(rx.Untracked()), boom) {
			t.Fatalf("expected boom error, got %v", am.Err(rx.Untracked()))
		}
		if am.IsPendingInitial(rx.Untracked()) || am.IsLoading(rx.Untracked()) {
			t.Fatalf("expected error to settle PendingInitial and Loading")
		}

		// Recovery when dependency changes.
		mode.Set("ok")
		synctest.Wait()
		if val, ready, err := am.Result(rx.Untracked()); !ready || err != nil || val != "ok" {
			t.Fatalf("expected recovery to (\"ok\", true, nil), got (%q, %v, %v)", val, ready, err)
		}

		// Panic inside fetch reports ConcPanic to Owner error boundary.
		mode.Set("panic")
		synctest.Wait()
		if code, ok := errcode.CodeOf(reportedErr); !ok || code != errcode.ConcPanic {
			t.Fatalf("expected ConcPanic reported to Owner, got %v", reportedErr)
		}
		if am.Err(rx.Untracked()) == nil || am.IsLoading(rx.Untracked()) {
			t.Fatalf("expected panic error stored and Loading=false")
		}
	})
}

func TestAsyncMemoConcurrentStressRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		src := rx.New(0)
		am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, asyncCtx context.Context) (int, error) {
			v := src.Get(tr)
			if asyncCtx.Err() != nil {
				return 0, asyncCtx.Err()
			}
			return v * 10, nil
		})

		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(base int) {
				defer wg.Done()
				for i := 1; i <= 50; i++ {
					src.Set(base*100 + i)
					_ = am.Peek()
					_, _, _ = am.Result(rx.Untracked())
				}
			}(g)
		}
		wg.Wait()

		src.Set(999)
		waitUntilSolid(t, func() bool {
			return am.Peek() == 9990 && !am.IsLoading(rx.Untracked())
		})
	})
}

type recRow struct {
	ID    int
	Label string
	Meta  int
}

func TestReconcileKeyedListMinimalUpdatesAndIdentity(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	initial := []recRow{
		{ID: 1, Label: "alpha", Meta: 1},
		{ID: 2, Label: "beta", Meta: 1},
		{ID: 3, Label: "gamma", Meta: 1},
		{ID: 4, Label: "delta", Meta: 1},
	}
	list := rx.NewKeyedList(initial, func(r recRow) int { return r.ID })

	// Capture row reader identities before reconcile.
	r1Item, _, ok1 := list.RowRead(1)
	r2Item, _, ok2 := list.RowRead(2)
	r3Item, r3Idx, ok3 := list.RowRead(3)
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("RowRead failed on initial rows")
	}

	var orderRuns, contentRuns int
	rowRuns := make(map[int]int)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		orderRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.ContentVersion(tr)
		contentRuns++
	})
	for _, id := range []int{1, 2, 3, 4} {
		k := id
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_, _ = list.Get(tr, k)
			rowRuns[k]++
		})
	}
	var r3IdxRuns int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = r3Idx.Get(tr)
		r3IdxRuns++
	})

	// 1. Exact no-op reconcile: 0 notifications anywhere!
	stats := rx.Reconcile(ctx, list, []recRow{
		{ID: 1, Label: "alpha", Meta: 1},
		{ID: 2, Label: "beta", Meta: 1},
		{ID: 3, Label: "gamma", Meta: 1},
		{ID: 4, Label: "delta", Meta: 1},
	})
	if stats != (rx.ReconcileStats{Unchanged: 4}) {
		t.Fatalf("no-op stats = %+v, want {Unchanged:4}", stats)
	}
	if orderRuns != 1 || contentRuns != 1 || rowRuns[1] != 1 || rowRuns[2] != 1 || rowRuns[3] != 1 || rowRuns[4] != 1 {
		t.Fatalf("no-op reconcile triggered notifications: order=%d content=%d rows=%v", orderRuns, contentRuns, rowRuns)
	}

	// 2. Same keys & order, only key 2 changed -> ONLY row 2 notifies, OrderVersion untouched!
	stats = rx.Reconcile(ctx, list, []recRow{
		{ID: 1, Label: "alpha", Meta: 1},
		{ID: 2, Label: "BETA", Meta: 2},
		{ID: 3, Label: "gamma", Meta: 1},
		{ID: 4, Label: "delta", Meta: 1},
	})
	if stats != (rx.ReconcileStats{Unchanged: 3, Updated: 1}) {
		t.Fatalf("in-place update stats = %+v, want {Unchanged:3 Updated:1}", stats)
	}
	if orderRuns != 1 {
		t.Fatalf("in-place update bumped OrderVersion: orderRuns=%d, want 1", orderRuns)
	}
	if contentRuns != 2 {
		t.Fatalf("in-place update contentRuns=%d, want 2", contentRuns)
	}
	if rowRuns[1] != 1 || rowRuns[2] != 2 || rowRuns[3] != 1 || rowRuns[4] != 1 {
		t.Fatalf("rowRuns = %v, want only row 2 updated", rowRuns)
	}

	// 3. ReconcileEqual ignoring Meta: changing only Meta emits 0 row notifications!
	stats = rx.ReconcileEqual(ctx, list, []recRow{
		{ID: 1, Label: "alpha", Meta: 99},
		{ID: 2, Label: "BETA", Meta: 99},
		{ID: 3, Label: "gamma", Meta: 99},
		{ID: 4, Label: "delta", Meta: 99},
	}, func(a, b recRow) bool {
		return a.ID == b.ID && a.Label == b.Label
	})
	if stats != (rx.ReconcileStats{Unchanged: 4}) {
		t.Fatalf("ReconcileEqual custom stats = %+v, want {Unchanged:4}", stats)
	}
	if rowRuns[1] != 1 || rowRuns[2] != 2 || rowRuns[3] != 1 || rowRuns[4] != 1 {
		t.Fatalf("ReconcileEqual emitted unexpected notifications: %v", rowRuns)
	}

	// 4. Combined reorder + update + insert + remove in ONE Batch!
	// Old: [1, 2, 3, 4] -> New: [3(unchanged), 5(new), 1(updated), 2(unchanged)] (4 removed, 3 moved before 1 -> reordered).
	var batchCombinedRuns int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		_ = list.ContentVersion(tr)
		_ = list.Len(tr)
		batchCombinedRuns++
	})
	batchCombinedRuns = 0

	stats = rx.Reconcile(ctx, list, []recRow{
		{ID: 3, Label: "gamma", Meta: 1},
		{ID: 5, Label: "epsilon", Meta: 1},
		{ID: 1, Label: "ALPHA", Meta: 2},
		{ID: 2, Label: "BETA", Meta: 2},
	})
	if stats != (rx.ReconcileStats{Unchanged: 2, Updated: 1, Inserted: 1, Removed: 1, Reordered: true}) {
		t.Fatalf("combined reconcile stats = %+v", stats)
	}
	if batchCombinedRuns != 1 {
		t.Fatalf("expected 1 batched flush for combined reconcile, got %d", batchCombinedRuns)
	}
	// Unchanged rows 2 and 3 emitted ZERO value notifications!
	if rowRuns[1] != 2 || rowRuns[2] != 2 || rowRuns[3] != 1 {
		t.Fatalf("unexpected row notifications after combined reconcile: %v", rowRuns)
	}
	// Row 3 index moved 2 -> 0!
	if r3Idx.Peek() != 0 || r3IdxRuns != 2 {
		t.Fatalf("row 3 index = %d (runs=%d), want 0 (runs=2)", r3Idx.Peek(), r3IdxRuns)
	}
	// Surviving row reader identities are preserved!
	r1After, _, _ := list.RowRead(1)
	r2After, _, _ := list.RowRead(2)
	r3After, _, _ := list.RowRead(3)
	if r1After != r1Item || r2After != r2Item || r3After != r3Item {
		t.Fatalf("surviving row identities were not preserved")
	}
	keys := list.Keys(rx.Untracked())
	if len(keys) != 4 || keys[0] != 3 || keys[1] != 5 || keys[2] != 1 || keys[3] != 2 {
		t.Fatalf("unexpected key order: %v", keys)
	}

	// 5. Pure permutation (same key set, reordered, 0 value changes).
	stats = rx.Reconcile(ctx, list, []recRow{
		{ID: 2, Label: "BETA", Meta: 2},
		{ID: 1, Label: "ALPHA", Meta: 2},
		{ID: 5, Label: "epsilon", Meta: 1},
		{ID: 3, Label: "gamma", Meta: 1},
	})
	if stats != (rx.ReconcileStats{Unchanged: 4, Reordered: true}) {
		t.Fatalf("pure permutation stats = %+v", stats)
	}
	if rowRuns[1] != 2 || rowRuns[2] != 2 || rowRuns[3] != 1 {
		t.Fatalf("pure permutation emitted row value notifications: %v", rowRuns)
	}

	// 6. Empty reconcile clears all rows.
	stats = rx.Reconcile(ctx, list, nil)
	if stats != (rx.ReconcileStats{Removed: 4}) || list.PeekLen() != 0 {
		t.Fatalf("clear reconcile stats = %+v, len = %d", stats, list.PeekLen())
	}

	// 7. Empty -> populated.
	stats = rx.Reconcile(ctx, list, []recRow{{ID: 10, Label: "ten"}, {ID: 20, Label: "twenty"}})
	if stats != (rx.ReconcileStats{Inserted: 2}) || list.PeekLen() != 2 {
		t.Fatalf("populate reconcile stats = %+v, len = %d", stats, list.PeekLen())
	}
}

func TestMicrotaskBatchingFIFOCoalescingAndDisposal(t *testing.T) {
	// The 1ms auto-drain timer would otherwise fire between the scheduling calls on a
	// loaded machine and split the batch; a synctest bubble makes the clock fake.
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		a := rx.New(0)
		b := rx.New(0)
		c := rx.New(0)

		type frame struct{ a, b, c int }
		var frames []frame
		rx.WatchSync(ctx, func(tr *rx.Track) {
			frames = append(frames, frame{a.Get(tr), b.Get(tr), c.Get(tr)})
		})
		frames = frames[:0]

		var order []int
		rx.ScheduleMicrotask(ctx, func() {
			order = append(order, 1)
			a.Set(10)
			// Re-entrant microtask scheduled during drain must run in FIFO order inside the SAME batch!
			rx.ScheduleMicrotask(ctx, func() {
				order = append(order, 4)
				c.Set(30)
			})
		})
		rx.BatchMicrotask(ctx, func() {
			order = append(order, 2)
			b.Set(20)
		})
		rx.ScheduleMicrotask(ctx, func() {
			order = append(order, 3)
			// Re-entrant FlushMicrotasks must not deadlock.
			rx.FlushMicrotasks(ctx)
		})

		rx.FlushMicrotasks(ctx)

		if len(order) != 4 || order[0] != 1 || order[1] != 2 || order[2] != 3 || order[3] != 4 {
			t.Fatalf("FIFO order violated: got %v, want [1 2 3 4]", order)
		}
		if len(frames) != 1 || frames[0] != (frame{10, 20, 30}) {
			t.Fatalf("expected 1 coalesced topological flush with {10 20 30}, got %v", frames)
		}

		// Owner disposal cancels ONLY pending tasks owned by the disposed child Owner.
		childOwner := root.NewChild()
		childCtx := rx.WithOwner(ctx, childOwner)

		var childRan, parentRan bool
		rx.ScheduleMicrotask(childCtx, func() {
			childRan = true
		})
		rx.ScheduleMicrotask(ctx, func() {
			parentRan = true
		})

		childOwner.Dispose()
		rx.FlushMicrotasks(ctx)

		if childRan {
			t.Fatalf("disposed child Owner microtask should have been cancelled")
		}
		if !parentRan {
			t.Fatalf("parent Owner microtask should still have executed")
		}
	})
}

func TestMicrotaskAutoDrainCoalescesWithoutManualFlush(t *testing.T) {
	// The 1ms auto-drain timer would otherwise fire between the two scheduling
	// calls on a loaded machine and split the batch; a synctest bubble makes the
	// clock fake, so it can only fire once the test blocks.
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		x := rx.New(0)
		y := rx.New(0)
		var flushes atomic.Int32
		done := make(chan struct{}, 1)

		rx.WatchSync(ctx, func(tr *rx.Track) {
			xv := x.Get(tr)
			yv := y.Get(tr)
			if xv == 0 && yv == 0 {
				return
			}
			flushes.Add(1)
			if xv == 1 && yv == 2 {
				select {
				case done <- struct{}{}:
				default:
				}
			}
		})

		rx.ScheduleMicrotask(ctx, func() { x.Set(1) })
		rx.BatchMicrotask(ctx, func() { y.Set(2) })

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("auto-drain microtasks did not run within timeout")
		}

		if got := flushes.Load(); got != 1 {
			t.Fatalf("expected 1 coalesced auto-drain flush, got %d", got)
		}
	})
}

func BenchmarkReconcileUnchanged1000(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	const n = 1000
	items := make([]recRow, n)
	for i := range n {
		items[i] = recRow{ID: i, Label: "row", Meta: i}
	}
	list := rx.NewKeyedList(items, func(r recRow) int { return r.ID })

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rx.Reconcile(ctx, list, items)
	}
}

func BenchmarkReconcileReverse1000(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	const n = 1000
	a := make([]recRow, n)
	rev := make([]recRow, n)
	for i := range n {
		a[i] = recRow{ID: i, Label: "row", Meta: i}
		rev[n-1-i] = a[i]
	}
	list := rx.NewKeyedList(a, func(r recRow) int { return r.ID })

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%2 == 0 {
			rx.Reconcile(ctx, list, rev)
		} else {
			rx.Reconcile(ctx, list, a)
		}
	}
}
