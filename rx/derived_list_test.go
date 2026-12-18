package rx_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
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
		_, _ = derived.GetKey(tr, 2)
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
	t.Parallel()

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
	t.Parallel()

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
