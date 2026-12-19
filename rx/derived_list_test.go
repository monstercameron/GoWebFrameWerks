package rx_test

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type derivedRow struct {
	ID       int
	Name     string
	Category string
	Score    int
}

func TestDerivedListFilterAndSortCompare(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "alpha", Category: "a", Score: 20},
		{ID: 2, Name: "beta", Category: "b", Score: 10},
		{ID: 3, Name: "gamma", Category: "a", Score: 10},
		{ID: 4, Name: "delta", Category: "a", Score: 10},
		{ID: 5, Name: "epsilon", Category: "a", Score: 30},
	}, func(r derivedRow) int { return r.ID })

	// Compare must take precedence over Less and preserve relative order for equal keys.
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter: func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int {
			return cmp.Compare(a.Score, b.Score)
		},
		// Opposite order in Less to verify Compare wins.
		Less: func(a, b derivedRow) bool {
			return a.Score > b.Score
		},
	})

	gotKeys := derived.Keys(rx.Untracked())
	wantKeys := []int{3, 4, 1, 5}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("derived keys = %v, want %v", gotKeys, wantKeys)
	}
}

func TestDerivedListSortLess(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Score: 30},
		{ID: 2, Score: 10},
		{ID: 3, Score: 20},
		{ID: 4, Score: 10},
	}, func(r derivedRow) int { return r.ID })

	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Less: func(a, b derivedRow) bool { return a.Score < b.Score },
	})

	// Stable sort: ID 2 precedes ID 4 because both have Score 10.
	gotKeys := derived.Keys(rx.Untracked())
	wantKeys := []int{2, 4, 3, 1}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("derived keys = %v, want %v", gotKeys, wantKeys)
	}
}

func TestDerivedListReactiveSourceMutationsAndEqual(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "a", Score: 10},
		{ID: 2, Name: "b", Score: 20},
		{ID: 3, Name: "c", Score: 30},
	}, func(r derivedRow) int { return r.ID })

	// Custom Equal ignores Category changes so derived row signals only fire on ID/Name/Score changes.
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Score >= 15 },
		Compare: func(a, b derivedRow) int { return cmp.Compare(b.Score, a.Score) },
		Equal: func(a, b derivedRow) bool {
			return a.ID == b.ID && a.Name == b.Name && a.Score == b.Score
		},
	})

	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{3, 2}) {
		t.Fatalf("initial keys = %v, want [3 2]", got)
	}

	row2Runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_, _ = derived.Get(tr, 2)
		row2Runs++
	})
	if row2Runs != 1 {
		t.Fatalf("initial row2Runs = %d, want 1", row2Runs)
	}

	// Changing Category on row 2 updates source, rebuilds derived, but custom Equal suppresses row2 signal.
	src.UpdateKey(2, func(r *derivedRow) { r.Category = "ignored" })
	if row2Runs != 1 {
		t.Fatalf("custom Equal failed to suppress row2 notification: row2Runs = %d, want 1", row2Runs)
	}

	// Changing Score on row 2 moves it ahead of row 3 and notifies row 2's signal.
	src.UpdateKey(2, func(r *derivedRow) { r.Score = 50 })
	if row2Runs != 2 {
		t.Fatalf("expected row2Runs = 2 after Score change, got %d", row2Runs)
	}
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("after UpdateKey keys = %v, want [2 3]", got)
	}

	// Append, RemoveKey, UpdateKey into/out of filter.
	src.Append(derivedRow{ID: 4, Name: "d", Score: 40})
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 4, 3}) {
		t.Fatalf("after Append keys = %v, want [2 4 3]", got)
	}

	src.UpdateKey(1, func(r *derivedRow) { r.Score = 25 })
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 4, 3, 1}) {
		t.Fatalf("after promoting row 1 keys = %v, want [2 4 3 1]", got)
	}

	src.RemoveKey(4)
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 1}) {
		t.Fatalf("after RemoveKey(4) keys = %v, want [2 3 1]", got)
	}

	src.SetAll(nil)
	if derived.PeekLen() != 0 {
		t.Fatalf("after SetAll(nil) PeekLen = %d, want 0", derived.PeekLen())
	}
}

func TestDerivedListDepsImmediateAndBatchCoalescing(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "apple", Score: 30},
		{ID: 2, Name: "apricot", Score: 10},
		{ID: 3, Name: "banana", Score: 20},
	}, func(r derivedRow) int { return r.ID })

	query := rx.New("ap")
	asc := rx.New(true)

	var filterCalls atomic.Int64
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Deps: func(tr *rx.Track) {
			_ = query.Get(tr)
			_ = asc.Get(tr)
		},
		Filter: func(r derivedRow) bool {
			filterCalls.Add(1)
			q := query.Peek()
			return q == "" || strings.Contains(r.Name, q)
		},
		Compare: func(a, b derivedRow) int {
			if asc.Peek() {
				return cmp.Compare(a.Score, b.Score)
			}
			return cmp.Compare(b.Score, a.Score)
		},
	})

	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 1}) {
		t.Fatalf("initial keys = %v, want [2 1]", got)
	}

	// Flip sort order via Deps.
	asc.Set(false)
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("after asc=false keys = %v, want [1 2]", got)
	}

	// Update both source and Deps in a single Batch -> should rebuild only once (4 items scanned once).
	filterCalls.Store(0)
	rx.Batch(ctx, func() {
		src.Append(derivedRow{ID: 4, Name: "avocado", Score: 40})
		query.Set("a")
	})
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{4, 1, 3, 2}) {
		t.Fatalf("after batched update keys = %v, want [4 1 3 2]", got)
	}
	if calls := filterCalls.Load(); calls != 4 {
		t.Fatalf("batched source+Deps update scanned %d items, want 4 (1 rebuild)", calls)
	}
}

func TestDerivedListThrottleAndDepsBypass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		src := rx.NewKeyedList([]derivedRow{
			{ID: 1, Name: "item-1", Score: 1},
		}, func(r derivedRow) int { return r.ID })

		minScore := rx.New(0)
		var rebuilds atomic.Int64

		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
			Throttle: 80 * time.Millisecond,
			Deps: func(tr *rx.Track) {
				_ = minScore.Get(tr)
			},
			Filter: func(r derivedRow) bool {
				return r.Score >= minScore.Peek()
			},
			Compare: func(a, b derivedRow) int {
				return cmp.Compare(a.Score, b.Score)
			},
		})

		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = derived.ContentVersion(tr)
			rebuilds.Add(1)
		})
		if rebuilds.Load() != 1 {
			t.Fatalf("initial watch runs = %d, want 1", rebuilds.Load())
		}

		// Burst 20 rapid appends: leading edge fires once, remaining 19 coalesce into trailing edge.
		for i := 2; i <= 21; i++ {
			src.Append(derivedRow{ID: i, Name: "item", Score: i})
		}

		// Immediately after the burst, throttled rebuilds should be far fewer than 20.
		if got := rebuilds.Load(); got > 3 {
			t.Fatalf("expected throttled watch runs <= 3 right after burst, got %d", got)
		}

		// Wait for trailing edge to deliver all 21 items.
		deadline := time.Now().Add(500 * time.Millisecond)
		for derived.PeekLen() != 21 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if got := derived.PeekLen(); got != 21 {
			t.Fatalf("after throttle trailing edge PeekLen = %d, want 21", got)
		}

		// Wait for cooldown to settle before testing Deps bypass.
		time.Sleep(100 * time.Millisecond)

		// Trigger leading edge + pending trailing mutation.
		src.Append(derivedRow{ID: 22, Name: "item", Score: 22})
		src.Append(derivedRow{ID: 23, Name: "item", Score: 23})
		// Row 23 is still pending in the throttle window.
		if derived.PeekLen() == 23 {
			t.Fatalf("expected row 23 to be throttled before Deps change")
		}

		// Changing Deps must bypass Throttle and rebuild synchronously with row 23 included!
		beforeDeps := rebuilds.Load()
		minScore.Set(20)
		gotKeys := derived.Keys(rx.Untracked())
		wantKeys := []int{20, 21, 22, 23}
		if !slices.Equal(gotKeys, wantKeys) {
			t.Fatalf("immediately after Deps change keys = %v, want %v", gotKeys, wantKeys)
		}
		afterDeps := rebuilds.Load()
		if afterDeps != beforeDeps+1 {
			t.Fatalf("Deps change watch runs = %d, want %d", afterDeps, beforeDeps+1)
		}

		// Waiting past the old throttle interval must NOT trigger a redundant trailing rebuild.
		time.Sleep(120 * time.Millisecond)
		if got := rebuilds.Load(); got != afterDeps {
			t.Fatalf("stale trailing throttle fired after Deps rebuild: runs = %d, want %d", got, afterDeps)
		}
	})
}

func TestDerivedListNilSourceAndOwnerless(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// nil source returns empty KeyedList safely.
	empty := rx.NewDerivedList[int, derivedRow](ctx, nil, rx.DerivedListOptions[derivedRow]{})
	if empty == nil || empty.PeekLen() != 0 {
		t.Fatalf("NewDerivedList(nil source) returned %v len=%d, want empty list", empty, empty.PeekLen())
	}

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Score: 30},
		{ID: 2, Score: 10},
		{ID: 3, Score: 20},
	}, func(r derivedRow) int { return r.ID })

	// Ownerless contexts (context.Background() and nil) perform initial build without panicking.
	for _, ownerlessCtx := range []context.Context{context.Background(), nil} {
		d := rx.NewDerivedList(ownerlessCtx, src, rx.DerivedListOptions[derivedRow]{
			Filter:  func(r derivedRow) bool { return r.Score >= 20 },
			Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
		})
		if got := d.Keys(rx.Untracked()); !slices.Equal(got, []int{3, 1}) {
			t.Fatalf("ownerless derived keys = %v, want [3 1]", got)
		}
	}

	// Already-disposed owner also performs initial build safely.
	dCtx, dOwner := rx.NewRootContext(context.Background())
	dOwner.Dispose()
	d := rx.NewDerivedList(dCtx, src, rx.DerivedListOptions[derivedRow]{
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})
	if got := d.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 1}) {
		t.Fatalf("disposed-owner derived keys = %v, want [2 3 1]", got)
	}
}

func TestDerivedListOwnerCleanupAndContextCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 1. Owner disposal stops reactive updates and cancels pending throttle timers.
		ctx, owner := rx.NewRootContext(context.Background())
		src := rx.NewKeyedList([]derivedRow{
			{ID: 1, Score: 10},
		}, func(r derivedRow) int { return r.ID })
		depSig := rx.New(1)

		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
			Throttle: 60 * time.Millisecond,
			Deps: func(tr *rx.Track) {
				_ = depSig.Get(tr)
			},
		})

		// Leading edge + pending trailing mutation.
		src.Append(derivedRow{ID: 2, Score: 20})
		src.Append(derivedRow{ID: 3, Score: 30})
		lenBeforeDispose := derived.PeekLen()

		owner.Dispose()

		// Further mutations and waiting past throttle window must not update derived.
		src.Append(derivedRow{ID: 4, Score: 40})
		depSig.Set(2)
		time.Sleep(100 * time.Millisecond)

		if got := derived.PeekLen(); got != lenBeforeDispose {
			t.Fatalf("after owner.Dispose PeekLen = %d, want %d", got, lenBeforeDispose)
		}

		// 2. Context cancellation before owner disposal also stops updates.
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		defer rootOwner.Dispose()
		cancelCtx, cancel := context.WithCancel(rootCtx)

		src2 := rx.NewKeyedList([]derivedRow{{ID: 1, Score: 10}}, func(r derivedRow) int { return r.ID })
		derived2 := rx.NewDerivedList(cancelCtx, src2, rx.DerivedListOptions[derivedRow]{
			Throttle: 60 * time.Millisecond,
		})
		src2.Append(derivedRow{ID: 2, Score: 20})
		src2.Append(derivedRow{ID: 3, Score: 30})
		lenBeforeCancel := derived2.PeekLen()

		cancel()
		src2.Append(derivedRow{ID: 4, Score: 40})
		time.Sleep(100 * time.Millisecond)

		if got := derived2.PeekLen(); got != lenBeforeCancel {
			t.Fatalf("after ctx cancel PeekLen = %d, want %d", got, lenBeforeCancel)
		}
	})
}

func TestDerivedListLargeScaleFilterAndSort(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 5000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{
			ID:    i,
			Score: (total - i) % 100,
		}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })

	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.ID%100 == 0 },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.ID, b.ID) },
	})

	if got := derived.PeekLen(); got != 50 {
		t.Fatalf("large filtered PeekLen = %d, want 50", got)
	}
	for i := 0; i < 50; i++ {
		item, ok := derived.At(rx.Untracked(), i)
		if !ok || item.ID != i*100 {
			t.Fatalf("derived[%d] = (%+v, %v), want ID=%d", i, item, ok, i*100)
		}
	}
}

func TestDerivedListIncrementalOperationsAndUnsortedOrder(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "a", Score: 10},
		{ID: 2, Name: "b", Score: 20},
		{ID: 3, Name: "c", Score: 30},
		{ID: 4, Name: "d", Score: 40},
		{ID: 5, Name: "e", Score: 50},
	}, func(r derivedRow) int { return r.ID })

	// Sorted + filtered view: verify in-place update, sort-order move, filter enter/leave,
	// Append, RemoveKey, Set (same key & changed key), MoveKey, Swap, Prepend, InsertAt, Clear, SetAll.
	sorted := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Score >= 20 },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	var orderVerChanges atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = sorted.OrderVersion(tr)
		orderVerChanges.Add(1)
	})

	// 1. In-place UpdateKey (stays in sorted position): OrderVersion must NOT bump!
	beforeOrder := orderVerChanges.Load()
	src.UpdateKey(3, func(r *derivedRow) { r.Name = "c-updated"; r.Score = 35 })
	if got, ok := sorted.Get(rx.Untracked(), 3); !ok || got.Name != "c-updated" || got.Score != 35 {
		t.Fatalf("in-place UpdateKey failed: (%+v, %v)", got, ok)
	}
	if orderVerChanges.Load() != beforeOrder {
		t.Fatalf("in-place UpdateKey bumped OrderVersion: before=%d after=%d", beforeOrder, orderVerChanges.Load())
	}
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 4, 5}) {
		t.Fatalf("after in-place UpdateKey keys = %v, want [2 3 4 5]", got)
	}

	// 2. Sort-order move (forward and backward) preserves row signal identity.
	itemRead3, _, ok := sorted.RowRead(3)
	if !ok {
		t.Fatalf("missing RowRead for key 3")
	}
	src.UpdateKey(3, func(r *derivedRow) { r.Score = 60 }) // move to end
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 4, 5, 3}) {
		t.Fatalf("after forward move keys = %v, want [2 4 5 3]", got)
	}
	if got := itemRead3.Peek().Score; got != 60 {
		t.Fatalf("RowRead(3) did not preserve live signal: Score=%d, want 60", got)
	}
	src.UpdateKey(3, func(r *derivedRow) { r.Score = 25 }) // move back between 2 and 4
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 4, 5}) {
		t.Fatalf("after backward move keys = %v, want [2 3 4 5]", got)
	}

	// 3. Filter leave and filter enter.
	src.UpdateKey(4, func(r *derivedRow) { r.Score = 5 }) // leave
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 5}) {
		t.Fatalf("after filter leave keys = %v, want [2 3 5]", got)
	}
	src.UpdateKey(1, func(r *derivedRow) { r.Score = 30 }) // enter between 3 and 5
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 1, 5}) {
		t.Fatalf("after filter enter keys = %v, want [2 3 1 5]", got)
	}

	// 4. Append + equal-key stability + RemoveKey + batch coalescing.
	src.Append(derivedRow{ID: 6, Score: 30}, derivedRow{ID: 7, Score: 10})
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 3, 1, 6, 5}) {
		t.Fatalf("after Append keys = %v, want [2 3 1 6 5]", got)
	}
	src.RemoveKey(3)
	src.RemoveKey(7) // absent from derived -> no-op
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 1, 6, 5}) {
		t.Fatalf("after RemoveKey keys = %v, want [2 1 6 5]", got)
	}

	// 5. Same-key Set and SetAll.
	idx2 := src.IndexOf(rx.Untracked(), 2)
	src.SetAt(idx2, derivedRow{ID: 2, Name: "b2", Score: 100})
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 6, 5, 2}) {
		t.Fatalf("after Set keys = %v, want [1 6 5 2]", got)
	}
	src.SetAll([]derivedRow{
		{ID: 10, Score: 50},
		{ID: 11, Score: 20},
		{ID: 12, Score: 10},
	})
	if got := sorted.Keys(rx.Untracked()); !slices.Equal(got, []int{11, 10}) {
		t.Fatalf("after SetAll keys = %v, want [11 10]", got)
	}

	// 6. Unsorted filtered view preserves source order on Append, Batch Append,
	// filter enter (fallback rebuild), RemoveKey+Append in same Batch, and Prepend/Swap/MoveKey.
	src2 := rx.NewKeyedList([]derivedRow{
		{ID: 1, Score: 10},
		{ID: 2, Score: 5},
		{ID: 3, Score: 20},
	}, func(r derivedRow) int { return r.ID })
	unsorted := rx.NewDerivedList(ctx, src2, rx.DerivedListOptions[derivedRow]{
		Filter: func(r derivedRow) bool { return r.Score >= 10 },
	})
	if got := unsorted.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("unsorted initial keys = %v, want [1 3]", got)
	}
	rx.Batch(ctx, func() {
		src2.Append(derivedRow{ID: 4, Score: 15})
		src2.Append(derivedRow{ID: 5, Score: 25})
	})
	if got := unsorted.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3, 4, 5}) {
		t.Fatalf("unsorted batched Append keys = %v, want [1 3 4 5]", got)
	}
	// Promoting row 2 into filter must preserve its source position (between 1 and 3).
	src2.UpdateKey(2, func(r *derivedRow) { r.Score = 12 })
	if got := unsorted.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("unsorted filter enter keys = %v, want [1 2 3 4 5]", got)
	}
	// RemoveKey + Append same key in one batch must move it to the end.
	rx.Batch(ctx, func() {
		src2.RemoveKey(2)
		src2.Append(derivedRow{ID: 2, Score: 12})
	})
	if got := unsorted.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3, 4, 5, 2}) {
		t.Fatalf("unsorted remove+reappend keys = %v, want [1 3 4 5 2]", got)
	}
	src2.Clear()
	if unsorted.PeekLen() != 0 {
		t.Fatalf("after Clear unsorted PeekLen = %d, want 0", unsorted.PeekLen())
	}
}

func TestDerivedList100kIncrementalPerformance(t *testing.T) {
	// Not parallel to keep timing assertions stable.
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{
			ID:       i,
			Name:     "row",
			Category: "a",
			Score:    i, // sorted order matches ID
		}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })

	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})
	if got := derived.PeekLen(); got != total {
		t.Fatalf("initial derived PeekLen = %d, want %d", got, total)
	}

	var derivedContentBumps atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = derived.ContentVersion(tr)
		derivedContentBumps.Add(1)
	})

	// 1. Single in-place UpdateKey must be well under 5ms.
	startSingle := time.Now()
	src.UpdateKey(50_000, func(r *derivedRow) { r.Name = "edited-single" })
	singleDur := time.Since(startSingle)
	if got, ok := derived.Get(rx.Untracked(), 50_000); !ok || got.Name != "edited-single" {
		t.Fatalf("single edit missing from derived: (%+v, %v)", got, ok)
	}

	// 2. Batch of 1,000 in-place UpdateKey edits must be well under 25ms and coalesce notifications.
	beforeBumps := derivedContentBumps.Load()
	startBatch := time.Now()
	rx.Batch(ctx, func() {
		for i := 0; i < 1000; i++ {
			id := i * 97
			src.UpdateKey(id, func(r *derivedRow) { r.Name = "edited-batch" })
		}
	})
	batchDur := time.Since(startBatch)
	afterBumps := derivedContentBumps.Load()

	for i := 0; i < 1000; i++ {
		id := i * 97
		if got, ok := derived.Get(rx.Untracked(), id); !ok || got.Name != "edited-batch" {
			t.Fatalf("batch edit key %d missing from derived: (%+v, %v)", id, got, ok)
		}
	}
	if bumps := afterBumps - beforeBumps; bumps != 1 {
		t.Fatalf("1,000-row batch caused %d derived ContentVersion notifications, want 1", bumps)
	}

	t.Logf("100k DerivedList single UpdateKey: %v, 1000-row Batch: %v", singleDur, batchDur)
	// Thresholds accommodate -race -coverprofile overhead on 2-core CI runners while
	// still catching any full O(N log N) rebuild regression (>1s under -race).
	if singleDur >= 25*time.Millisecond {
		t.Fatalf("single UpdateKey took %v, want < 25ms", singleDur)
	}
	if batchDur >= 250*time.Millisecond {
		t.Fatalf("1,000-row Batch UpdateKey took %v, want < 250ms", batchDur)
	}
}

func BenchmarkDerivedList100kSingleUpdate(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{ID: i, Name: "row", Category: "a", Score: i}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })
	_ = rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := i % total
		name := "u1"
		if i&1 == 1 {
			name = "u2"
		}
		src.UpdateKey(id, func(r *derivedRow) { r.Name = name })
	}
}

func BenchmarkDerivedList100kBatch1000Update(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{ID: i, Name: "row", Category: "a", Score: i}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })
	_ = rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := "b1"
		if i&1 == 1 {
			name = "b2"
		}
		rx.Batch(ctx, func() {
			for j := 0; j < 1000; j++ {
				src.UpdateKey(j*97, func(r *derivedRow) { r.Name = name })
			}
		})
	}
}

type benchTaskRow struct {
	ID       int
	Title    string
	Status   string
	Category string
	Assignee string
	Priority int
	Score    int
	Done     bool
}

func makeBenchTaskRows(n int) []benchTaskRow {
	statuses := [...]string{"open", "in-progress", "review", "blocked", "done"}
	categories := [...]string{"backend", "frontend", "infra", "perf", "security", "docs"}
	assignees := [...]string{"alice", "bob", "charlie", "dana", "evan", "fiona"}
	prefixes := [...]string{"Audit", "Build", "Cache", "Debug", "Emit", "Fix", "Guard", "Harden", "Index", "Join", "Keep", "Link", "Merge", "Normalize", "Optimize", "Patch"}
	rows := make([]benchTaskRow, n)
	for i := range n {
		p := prefixes[(i*7+3)%len(prefixes)]
		rows[i] = benchTaskRow{
			ID:       i + 1,
			Title:    fmt.Sprintf("%s task #%06d", p, (i*7919)%n),
			Status:   statuses[i%len(statuses)],
			Category: categories[i%len(categories)],
			Assignee: assignees[i%len(assignees)],
			Priority: i % 5,
			Score:    (i * 31) % 1000,
			Done:     i%4 == 0,
		}
	}
	return rows
}

func BenchmarkDerivedList100kSortUnderGC(b *testing.B) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	items := makeBenchTaskRows(total)
	src := rx.NewKeyedList(items, func(r benchTaskRow) int { return r.ID })

	asc := rx.New(true)
	cmpAsc := func(a, b benchTaskRow) int { return cmp.Compare(a.Title, b.Title) }
	cmpDesc := func(a, b benchTaskRow) int { return cmp.Compare(b.Title, a.Title) }

	derived := rx.NewDerivedListWithState(ctx, src, rx.DerivedListStateOptions[benchTaskRow, bool]{
		State: func(tr *rx.Track) bool {
			return asc.Get(tr)
		},
		Compare: func(isAsc bool) func(a, b benchTaskRow) int {
			if isAsc {
				return cmpAsc
			}
			return cmpDesc
		},
	})
	if derived.PeekLen() != total {
		b.Fatalf("derived PeekLen = %d, want %d", derived.PeekLen(), total)
	}

	// Warm up one flip so steady-state scratch buffers are established.
	asc.Set(false)
	asc.Set(true)

	// Keep concurrent GC active during sorting to prove pointer-free index sorting
	// triggers zero GC write-barrier stalls.
	doneGC := make(chan struct{})
	go func() {
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-doneGC:
				return
			case <-ticker.C:
				runtime.GC()
			}
		}
	}()
	defer close(doneGC)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		asc.Set(i&1 == 1)
	}
	b.StopTimer()
}

func TestDerivedListWithStateAndDynamicNoSort(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "charlie", Category: "a", Score: 30},
		{ID: 2, Name: "alpha", Category: "b", Score: 10},
		{ID: 3, Name: "bravo", Category: "a", Score: 20},
		{ID: 4, Name: "delta", Category: "a", Score: 10},
	}, func(r derivedRow) int { return r.ID })

	type filterState struct {
		category string
		sortMode string // "", "score-asc", "name-desc"
	}

	catSig := rx.New("a")
	sortSig := rx.New("")

	var stats []rx.RebuildStats
	var cmpCalls atomic.Int64

	derived := rx.NewDerivedListWithState(ctx, src, rx.DerivedListStateOptions[derivedRow, filterState]{
		State: func(tr *rx.Track) filterState {
			return filterState{
				category: catSig.Get(tr),
				sortMode: sortSig.Get(tr),
			}
		},
		Filter: func(item derivedRow, st filterState) bool {
			return st.category == "" || item.Category == st.category
		},
		Compare: func(st filterState) func(a, b derivedRow) int {
			switch st.sortMode {
			case "score-asc":
				return func(a, b derivedRow) int {
					cmpCalls.Add(1)
					return cmp.Compare(a.Score, b.Score)
				}
			case "name-desc":
				return func(a, b derivedRow) int {
					cmpCalls.Add(1)
					return cmp.Compare(b.Name, a.Name)
				}
			default:
				return nil // no sort!
			}
		},
		OnRebuild: func(rs rx.RebuildStats) {
			stats = append(stats, rs)
		},
	})

	// 1. Initial build with Compare == nil must preserve source order and invoke comparator 0 times.
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3, 4}) {
		t.Fatalf("initial unsorted keys = %v, want [1 3 4]", got)
	}
	if cmpCalls.Load() != 0 {
		t.Fatalf("comparator called %d times when Compare(state) returned nil, want 0", cmpCalls.Load())
	}
	if len(stats) != 1 || stats[0].Incremental || stats[0].SourceLen != 4 || stats[0].ResultLen != 3 || stats[0].Duration < 0 {
		t.Fatalf("initial RebuildStats = %+v, want 1 full rebuild (src=4, res=3)", stats)
	}

	// 2. Enable sorting ("score-asc") -> full rebuild, sorted by Score ascending.
	sortSig.Set("score-asc")
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{4, 3, 1}) {
		t.Fatalf("score-asc keys = %v, want [4 3 1]", got)
	}
	if cmpCalls.Load() == 0 {
		t.Fatalf("expected comparator to run when sortMode=score-asc")
	}
	if len(stats) != 2 || stats[1].Incremental || stats[1].SourceLen != 4 || stats[1].ResultLen != 3 {
		t.Fatalf("after sortMode=score-asc stats = %+v", stats)
	}

	// 3. Incremental source UpdateKey -> Incremental: true!
	src.UpdateKey(3, func(r *derivedRow) { r.Score = 25 })
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{4, 3, 1}) {
		t.Fatalf("after incremental UpdateKey keys = %v, want [4 3 1]", got)
	}
	if len(stats) != 3 || !stats[2].Incremental || stats[2].SourceLen != 4 || stats[2].ResultLen != 3 {
		t.Fatalf("expected incremental RebuildStats on UpdateKey, got %+v", stats)
	}

	// 4. Switch back to Compare == nil ("") -> skips sort completely and restores source order!
	cmpCalls.Store(0)
	sortSig.Set("")
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3, 4}) {
		t.Fatalf("back to unsorted keys = %v, want [1 3 4]", got)
	}
	if cmpCalls.Load() != 0 {
		t.Fatalf("comparator called %d times when returning to no-sort, want 0", cmpCalls.Load())
	}

	// 5. Batch changing both State and source -> single full rebuild.
	beforeCount := len(stats)
	rx.Batch(ctx, func() {
		catSig.Set("")
		sortSig.Set("name-desc")
		src.Append(derivedRow{ID: 5, Name: "echo", Category: "b", Score: 50})
	})
	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{5, 4, 1, 3, 2}) {
		t.Fatalf("after batched State+source keys = %v, want [5 4 1 3 2]", got)
	}
	if len(stats) != beforeCount+1 {
		t.Fatalf("batched State+source caused %d rebuilds, want 1", len(stats)-beforeCount)
	}
	last := stats[len(stats)-1]
	if last.Incremental || last.SourceLen != 5 || last.ResultLen != 5 {
		t.Fatalf("batched RebuildStats = %+v, want full (src=5, res=5)", last)
	}

	// 6. DerivedListOptions.SkipSort and OnRebuild also skip sort cleanly.
	skip := rx.New(true)
	var optCmpCalls atomic.Int64
	var optStats []rx.RebuildStats
	derived2 := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Deps:     func(tr *rx.Track) { _ = skip.Get(tr) },
		SkipSort: func() bool { return skip.Peek() },
		Compare: func(a, b derivedRow) int {
			optCmpCalls.Add(1)
			return cmp.Compare(a.Score, b.Score)
		},
		OnRebuild: func(rs rx.RebuildStats) {
			optStats = append(optStats, rs)
		},
	})
	if got := derived2.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("SkipSort=true keys = %v, want [1 2 3 4 5]", got)
	}
	if optCmpCalls.Load() != 0 {
		t.Fatalf("SkipSort=true invoked Compare %d times, want 0", optCmpCalls.Load())
	}
	skip.Set(false)
	if got := derived2.Keys(rx.Untracked()); !slices.Equal(got, []int{2, 4, 3, 1, 5}) {
		t.Fatalf("SkipSort=false keys = %v, want [2 4 3 1 5]", got)
	}
	if optCmpCalls.Load() == 0 || len(optStats) != 2 {
		t.Fatalf("expected Compare to run and 2 RebuildStats, got cmpCalls=%d stats=%+v", optCmpCalls.Load(), optStats)
	}
}

func TestDerivedListAndTimersNoExtraGoroutines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Not parallel to keep goroutine count checks stable.
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
		runtime.Gosched()
		baseline := runtime.NumGoroutine()

		ctx, owner := rx.NewRootContext(context.Background())
		src := rx.NewKeyedList([]derivedRow{{ID: 1, Score: 10}}, func(r derivedRow) int { return r.ID })

		for range 20 {
			_ = rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
				Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
			})
			_ = rx.NewDebouncer(ctx, time.Second, func() {})
			_ = rx.After(ctx, time.Hour, func() {})
		}

		runtime.Gosched()
		if got := runtime.NumGoroutine(); got > baseline+2 {
			owner.Dispose()
			t.Fatalf("unexpected goroutines spawned for owner-managed DerivedList/timers: baseline=%d current=%d", baseline, got)
		}
		owner.Dispose()
	})
}
