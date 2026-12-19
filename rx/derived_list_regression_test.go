package rx_test

import (
	"cmp"
	"context"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"weak"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestDerivedListFallbackRebuildPreservesRowValues verifies that when flush() falls back
// from incremental applyBatch to a full rebuild() (for example when an unsorted filtered
// row enters the view ahead of another dirty surviving row in the same batch), the
// surviving row's updated value is NOT skipped as "valuesUnchanged".
func TestDerivedListFallbackRebuildPreservesRowValues(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := rx.NewKeyedList([]derivedRow{
		{ID: 1, Name: "r1", Score: 10},
		{ID: 2, Name: "r2", Score: 5},  // excluded initially
		{ID: 3, Name: "r3", Score: 20}, // included initially
	}, func(r derivedRow) int { return r.ID })

	var stats []rx.RebuildStats
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter: func(r derivedRow) bool { return r.Score >= 10 },
		OnRebuild: func(rs rx.RebuildStats) {
			stats = append(stats, rs)
		},
	})

	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("got initial keys %v, want [1 3]", got)
	}

	// Row 2 is added to dirtyOrder BEFORE row 3. On flush, applyOne(2) returns false
	// (unsorted filter enter) and aborts applyBatch before row 3 is updated.
	// The fallback rebuild() must still copy row 3's new Name into derived.
	rx.Batch(ctx, func() {
		src.UpdateKey(2, func(r *derivedRow) { r.Score = 15 })
		src.UpdateKey(3, func(r *derivedRow) { r.Name = "r3-updated" })
	})

	if got := derived.Keys(rx.Untracked()); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("got keys %v, want [1 2 3]", got)
	}
	if got, ok := derived.GetKey(rx.Untracked(), 3); !ok || got.Name != "r3-updated" {
		t.Fatalf("got row 3 = (%+v, %v), want Name=\"r3-updated\"", got, ok)
	}
	if last := stats[len(stats)-1]; last.Incremental {
		t.Fatalf("got last RebuildStats.Incremental = true, want false (fallback full rebuild)")
	}
}

// TestDerivedListFlushMoveBudgetBoundsWork verifies that a batch of many sort-key-moving
// updates on a large sorted list switches to the O(N + k log k) partial merge instead of
// executing hundreds of O(N) MoveKey shifts or an O(N log N) full sort, while in-place
// updates remain in the O(k) applyOne fast path.
func TestDerivedListFlushMoveBudgetBoundsWork(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 20_000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{ID: i, Name: "row", Category: "a", Score: i}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })

	var cmpCalls atomic.Int64
	var lastStats rx.RebuildStats
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter: func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int {
			cmpCalls.Add(1)
			return cmp.Compare(a.Score, b.Score)
		},
		OnRebuild: func(rs rx.RebuildStats) {
			lastStats = rs
		},
	})

	// 1. 300 in-place updates (Score unchanged) must stay in O(k) applyOne.
	cmpCalls.Store(0)
	rx.Batch(ctx, func() {
		for j := range 300 {
			src.UpdateKey(j*61, func(r *derivedRow) { r.Name = "in-place" })
		}
	})
	if !lastStats.Incremental {
		t.Fatalf("got 300 in-place updates Incremental=%v, want true", lastStats.Incremental)
	}
	if got := cmpCalls.Load(); got > 1000 {
		t.Fatalf("got %d Compare calls for 300 in-place updates, want <= 1000", got)
	}

	// 2. 300 full-span moving updates (Score flips low <-> high) must run the O(N + k log k)
	// galloping partial merge: Incremental=true and far fewer comparisons than a full O(N log N)
	// sort (~280k comparisons for 20k rows).
	cmpCalls.Store(0)
	rx.Batch(ctx, func() {
		for j := range 300 {
			id := j * 61
			score := total + j
			if j&1 == 1 {
				score = -j - 1
			}
			src.UpdateKey(id, func(r *derivedRow) {
				r.Score = score
				r.Name = "moved"
			})
		}
	})
	if !lastStats.Incremental {
		t.Fatalf("got 300 full-span moving updates Incremental=%v, want true (partial merge)", lastStats.Incremental)
	}
	if got := cmpCalls.Load(); got >= 20_000 {
		t.Fatalf("got %d Compare calls for 300 moving updates at N=20k, want < 20000 (O(N + k log k) merge)", got)
	}

	// Verify derived order is strictly non-decreasing by Score and every moved row kept its Name.
	prevScore := -1_000_000
	for i := range derived.PeekLen() {
		row, ok := derived.PeekAt(i)
		if !ok {
			t.Fatalf("missing row at %d", i)
		}
		if row.Score < prevScore {
			t.Fatalf("derived out of order at %d: prev=%d cur=%d", i, prevScore, row.Score)
		}
		prevScore = row.Score
	}
	for j := range 300 {
		id := j * 61
		row, ok := derived.GetKey(rx.Untracked(), id)
		if !ok || row.Name != "moved" {
			t.Fatalf("got row %d = (%+v, %v), want Name=\"moved\"", id, row, ok)
		}
	}
}

// TestDerivedListThrottleAndDepsSynctest deterministically tests throttled trailing-edge
// coalescing, Deps bypass cancelling a pending timer, and owner disposal without time.Sleep.
func TestDerivedListThrottleAndDepsSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		const total = 1000
		items := make([]derivedRow, total)
		for i := range total {
			items[i] = derivedRow{ID: i, Name: "init", Score: i}
		}
		src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })
		minScore := rx.New(0)

		var flushes atomic.Int64
		var rebuilds atomic.Int64
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
			Throttle: 150 * time.Millisecond,
			Deps:     func(tr *rx.Track) { _ = minScore.Get(tr) },
			Filter:   func(r derivedRow) bool { return r.Score >= minScore.Peek() },
			Compare:  func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
			OnRebuild: func(rs rx.RebuildStats) {
				if rs.Incremental {
					flushes.Add(1)
				} else {
					rebuilds.Add(1)
				}
			},
		})

		if got := rebuilds.Load(); got != 1 {
			t.Fatalf("got initial rebuilds %d, want 1", got)
		}

		// Burst 300 rapid UpdateKey calls across the 150ms window: 1 leading flush,
		// remaining 299 coalesce into a single trailing flush at t=150ms.
		for j := range 300 {
			src.UpdateKey(j, func(r *derivedRow) { r.Name = "tick" })
		}
		synctest.Wait()
		if got := flushes.Load(); got != 1 {
			t.Fatalf("got leading flushes %d, want 1", got)
		}
		if got, _ := derived.GetKey(rx.Untracked(), 299); got.Name != "init" {
			t.Fatalf("got key 299 Name=%q before trailing edge, want \"init\"", got.Name)
		}

		time.Sleep(150 * time.Millisecond)
		synctest.Wait()
		if got := flushes.Load(); got != 2 {
			t.Fatalf("got flushes after trailing edge %d, want 2", got)
		}
		if got, _ := derived.GetKey(rx.Untracked(), 299); got.Name != "tick" {
			t.Fatalf("got key 299 Name=%q after trailing edge, want \"tick\"", got.Name)
		}

		// Advance past cooldown so next UpdateKey hits leading edge cleanly.
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()

		// Trigger leading edge + pending trailing mutation, then fire Deps change at t=120ms.
		src.UpdateKey(500, func(r *derivedRow) { r.Name = "lead" })
		src.UpdateKey(501, func(r *derivedRow) { r.Name = "pending" })
		time.Sleep(120 * time.Millisecond)
		synctest.Wait()

		beforeRebuilds := rebuilds.Load()
		beforeFlushes := flushes.Load()
		minScore.Set(500)
		synctest.Wait()

		if got := rebuilds.Load(); got != beforeRebuilds+1 {
			t.Fatalf("got rebuilds after Deps %d, want %d", got, beforeRebuilds+1)
		}
		if got, _ := derived.GetKey(rx.Untracked(), 501); got.Name != "pending" {
			t.Fatalf("got key 501 Name=%q after Deps bypass, want \"pending\"", got.Name)
		}
		if got := derived.PeekLen(); got != 500 {
			t.Fatalf("got len after Deps filter %d, want 500", got)
		}

		// Advancing past the old 150ms trailing deadline must not fire a duplicate rebuild or flush.
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if got := rebuilds.Load(); got != beforeRebuilds+1 {
			t.Fatalf("got stale rebuilds %d, want %d", got, beforeRebuilds+1)
		}
		if got := flushes.Load(); got != beforeFlushes {
			t.Fatalf("got stale flushes %d, want %d", got, beforeFlushes)
		}
	})
}

// TestDerivedListSortKeyChangeAllocCeiling guards against regression to O(N) heap
// allocations when switching sort keys on a 100k-row DerivedList.
func TestDerivedListSortKeyChangeAllocCeiling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	src := rx.NewKeyedList(makeDerivedBenchTasks(total), func(r benchTaskRow) int { return r.ID })
	sortKey := rx.New("id")
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[benchTaskRow]{
		Throttle: 150 * time.Millisecond,
		Deps:     func(tr *rx.Track) { _ = sortKey.Get(tr) },
		Compare: func(a, b benchTaskRow) int {
			return benchCompareByKey(sortKey.Peek())(a, b)
		},
	})
	if derived.PeekLen() != total {
		t.Fatalf("got derived len %d, want %d", derived.PeekLen(), total)
	}

	// Warm up both sort directions so scratch slices and map capacity stabilize.
	sortKey.Set("title")
	sortKey.Set("id")

	var flip int
	allocs := testing.AllocsPerRun(4, func() {
		if flip&1 == 0 {
			sortKey.Set("title")
		} else {
			sortKey.Set("id")
		}
		flip++
	})
	const maxAllocs = 4
	if allocs > maxAllocs {
		t.Fatalf("got %.1f allocs/run on 100k sort-key change, want <= %d", allocs, maxAllocs)
	}
	t.Logf("100k sort-key change allocs/run = %.1f (ceiling %d)", allocs, maxAllocs)
}

// TestDerivedListSortStabilityExhaustive verifies that NewDerivedList's buffered index
// merge sort matches slices.SortStableFunc exactly across boundary lengths (odd/even
// merge pass counts), duplicate keys, already-sorted, and reverse-sorted inputs.
func TestDerivedListSortStabilityExhaustive(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		n     int
		score func(i int) int
	}{
		{name: "len0", n: 0, score: func(i int) int { return i }},
		{name: "len1", n: 1, score: func(i int) int { return i }},
		{name: "len23_below_block", n: 23, score: func(i int) int { return (i * 17) % 5 }},
		{name: "len24_exact_block", n: 24, score: func(i int) int { return (i * 17) % 5 }},
		{name: "len25_one_merge_pass", n: 25, score: func(i int) int { return (i * 17) % 5 }},
		{name: "len48_one_merge_pass_exact", n: 48, score: func(i int) int { return 48 - i }},
		{name: "len49_two_merge_passes", n: 49, score: func(i int) int { return (i * 31) % 7 }},
		{name: "len100_three_merge_passes_odd", n: 100, score: func(i int) int { return (i * 7919) % 13 }},
		{name: "len200_four_merge_passes_even", n: 200, score: func(i int) int { return (i * 7919) % 19 }},
		{name: "len1000_all_equal", n: 1000, score: func(int) int { return 42 }},
		{name: "len1000_already_sorted", n: 1000, score: func(i int) int { return i / 3 }},
		{name: "len1000_reverse_sorted", n: 1000, score: func(i int) int { return 1000 - i }},
		{name: "len4097_pseudorandom_dups", n: 4097, score: func(i int) int { return (i*48271 + 17) % 101 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			items := make([]derivedRow, tc.n)
			for i := range tc.n {
				items[i] = derivedRow{ID: i + 1, Score: tc.score(i)}
			}
			want := slices.Clone(items)
			slices.SortStableFunc(want, func(a, b derivedRow) int {
				return cmp.Compare(a.Score, b.Score)
			})
			wantKeys := make([]int, len(want))
			for i, r := range want {
				wantKeys[i] = r.ID
			}

			src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })
			derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
				Compare: func(a, b derivedRow) int {
					return cmp.Compare(a.Score, b.Score)
				},
			})
			gotKeys := derived.Keys(rx.Untracked())
			if !slices.Equal(gotKeys, wantKeys) {
				t.Fatalf("got keys (len %d) != slices.SortStableFunc order (first diff)", len(gotKeys))
			}
		})
	}
}

// TestDerivedListFlushFallbackSingleNotification verifies that when flush() hits the
// shift budget mid-batch after applying earlier moves, the fallback rebuild() runs
// inside the same Batch so OrderVersion/ContentVersion fire once (glitch-free).
func TestDerivedListFlushFallbackSingleNotification(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 4096
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{ID: i, Score: i}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	var orderNotifies atomic.Int64
	var contentNotifies atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = derived.OrderVersion(tr)
		orderNotifies.Add(1)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = derived.ContentVersion(tr)
		contentNotifies.Add(1)
	})

	beforeOrder := orderNotifies.Load()
	beforeContent := contentNotifies.Load()

	// Move 50 keys full-span so the first move(s) execute before the 2*N shift budget
	// trips and switches to rebuild(). Watchers must see exactly 1 atomic update.
	rx.Batch(ctx, func() {
		for j := range 50 {
			score := total + j
			if j&1 == 1 {
				score = -j - 1
			}
			src.UpdateKey(j*79, func(r *derivedRow) { r.Score = score })
		}
	})

	if got := orderNotifies.Load() - beforeOrder; got != 1 {
		t.Fatalf("got %d OrderVersion notifications on fallback flush, want 1", got)
	}
	if got := contentNotifies.Load() - beforeContent; got != 1 {
		t.Fatalf("got %d ContentVersion notifications on fallback flush, want 1", got)
	}
}

// TestDerivedListRowPoolNoResurrectionAndNoLeak verifies that:
//  1. Evicted rows ever observed via RowRead, RowsSnapshot, or tracked At/GetKey/IndexOf
//     (even after their watcher's Owner disposes) are NEVER recycled into rowPool, so
//     stale readers/owners can never observe resurrected keys or phantom updates.
//  2. Unexposed evicted rows ARE safely pooled with their payloads zeroed so heap objects
//     referenced by evicted rows can be garbage collected with zero leaks.
func TestDerivedListRowPoolNoResurrectionAndNoLeak(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type payloadRow struct {
		ID      int
		Group   string
		Score   int
		Payload *[64]byte
	}

	// Build src in a separate frame with a >16-byte payload (above Go's tiny allocator)
	// so GC can collect it immediately once no live or pooled row references it.
	var weakPayload weak.Pointer[[64]byte]
	src := func() *rx.KeyedList[int, payloadRow] {
		evictedPayload := new([64]byte)
		evictedPayload[0] = 77
		weakPayload = weak.Make(evictedPayload)
		return rx.NewKeyedListEqual([]payloadRow{
			{ID: 1, Group: "drop", Score: 10},
			{ID: 2, Group: "drop", Score: 20},
			{ID: 3, Group: "drop", Score: 30, Payload: evictedPayload},
			{ID: 4, Group: "keep", Score: 40},
		}, func(r payloadRow) int { return r.ID }, func(a, b payloadRow) bool {
			return a.ID == b.ID && a.Group == b.Group && a.Score == b.Score && a.Payload == b.Payload
		})
	}()

	keepOnly := rx.New(false)
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[payloadRow]{
		Deps:    func(tr *rx.Track) { _ = keepOnly.Get(tr) },
		Filter:  func(r payloadRow) bool { return !keepOnly.Peek() || r.Group == "keep" },
		Compare: func(a, b payloadRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	// 1. Expose row 1 via RowRead and watch it with a live owner.
	oldItem1, oldIdx1, ok := derived.RowRead(1)
	if !ok {
		t.Fatalf("missing RowRead(1)")
	}
	var oldItem1Fires atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = oldItem1.Get(tr)
		_ = oldIdx1.Get(tr)
		oldItem1Fires.Add(1)
	})

	// 2. Expose row 2 via tracked GetKey under a child owner, then dispose that child owner
	// BEFORE row 2 is evicted. Row 2 must still never be recycled.
	childCtx, childOwner := rx.NewRootContext(context.Background())
	var oldItem2Fires atomic.Int64
	rx.WatchSync(childCtx, func(tr *rx.Track) {
		_, _ = derived.GetKey(tr, 2)
		oldItem2Fires.Add(1)
	})
	childOwner.Dispose()

	// Evict rows 1, 2, 3 from derived (only row 4 remains). Also remove row 3 from source
	// so the only possible reference to evictedPayload would be a leaky pooled row.
	keepOnly.Set(true)
	src.RemoveKey(3)
	if got := derived.PeekLen(); got != 1 {
		t.Fatalf("got filtered len %d, want 1", got)
	}

	// Trigger GC and verify evictedPayload was zeroed out of rowPool (no memory leak).
	for range 4 {
		runtime.GC()
	}
	if weakPayload.Value() != nil {
		t.Fatalf("evicted pooled row retained reference to payload after GC (memory leak)")
	}

	// Re-introduce new rows and re-enable rows 1 & 2.
	beforeOld1Fires := oldItem1Fires.Load()
	beforeOld2Fires := oldItem2Fires.Load()
	src.Append(payloadRow{ID: 100, Group: "keep", Score: 5})
	src.UpdateKey(1, func(r *payloadRow) { r.Score = 99 })
	keepOnly.Set(false)
	src.UpdateKey(1, func(r *payloadRow) { r.Score = 101 })
	src.UpdateKey(2, func(r *payloadRow) { r.Score = 202 })

	// Stale readers/watchers from before eviction must NEVER fire or observe resurrected data.
	if got := oldItem1Fires.Load(); got != beforeOld1Fires {
		t.Fatalf("stale RowRead(1) fired %d extra times after eviction/re-entry, want 0", got-beforeOld1Fires)
	}
	if got := oldItem1.Peek().Score; got != 10 {
		t.Fatalf("stale RowRead(1).Peek().Score = %d, want 10 (must not resurrect)", got)
	}
	if got := oldItem2Fires.Load(); got != beforeOld2Fires {
		t.Fatalf("disposed child watcher for row 2 fired %d times, want 0", got-beforeOld2Fires)
	}

	// New RowRead(1) must reflect live updates cleanly.
	newItem1, _, ok := derived.RowRead(1)
	if !ok || newItem1.Peek().Score != 101 {
		t.Fatalf("got live RowRead(1) = (%+v, %v), want Score=101", newItem1, ok)
	}
}

// TestDerivedListClearFilterAllocCeiling guards against regression to O(N) keyedRow
// allocations when clearing an active filter on a 100k-row DerivedList.
func TestDerivedListClearFilterAllocCeiling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 100_000
	src := rx.NewKeyedList(makeDerivedBenchTasks(total), func(r benchTaskRow) int { return r.ID })
	query := rx.New("")
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[benchTaskRow]{
		Deps: func(tr *rx.Track) { _ = query.Get(tr) },
		Filter: func(r benchTaskRow) bool {
			q := query.Peek()
			return q == "" || strings.Contains(r.Title, q)
		},
		Compare: func(a, b benchTaskRow) int {
			if c := cmp.Compare(a.Title, b.Title); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		},
	})

	// Warm up one filter + clear cycle so rowPool and double-buffered rowsScratch stabilize.
	query.Set("Audit")
	query.Set("")

	allocs := testing.AllocsPerRun(3, func() {
		query.Set("Audit")
		query.Set("")
	})
	if got := derived.PeekLen(); got != total {
		t.Fatalf("got derived len %d, want %d", got, total)
	}
	const maxAllocs = 8
	if allocs > maxAllocs {
		t.Fatalf("got %.1f allocs/run on 100k Filter+Clear cycle, want <= %d", allocs, maxAllocs)
	}
	t.Logf("100k Filter+Clear cycle allocs/run = %.1f (ceiling %d)", allocs, maxAllocs)
}

// TestDerivedListStaleHandleInertAndEvictedSignalsReleased verifies that:
//  1. Handles obtained before eviction (RowRead, RowsSnapshot, tracked GetKey/IndexOf/At)
//     can never observe a recycled row after eviction and re-population; reads stay
//     frozen, writes through a type-asserted stale *Signal or UpdateKey/RemoveKey on
//     the evicted key are inert/return false, and disposing the stale owner is inert.
//  2. Owners, lazy index signals, and row signals of evicted rows are released for GC.
func TestDerivedListStaleHandleInertAndEvictedSignalsReleased(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type handleRow struct {
		ID      int
		Group   string
		Score   int
		Payload *[64]byte
	}

	var weakExposedPayload weak.Pointer[[64]byte]
	var weakPooledPayload weak.Pointer[[64]byte]
	src := func() *rx.KeyedList[int, handleRow] {
		pExposed := new([64]byte)
		pExposed[0] = 11
		weakExposedPayload = weak.Make(pExposed)
		pPooled := new([64]byte)
		pPooled[0] = 22
		weakPooledPayload = weak.Make(pPooled)
		return rx.NewKeyedListEqual([]handleRow{
			{ID: 1, Group: "drop", Score: 10},
			{ID: 2, Group: "drop", Score: 20},
			{ID: 3, Group: "drop", Score: 30, Payload: pExposed},
			{ID: 4, Group: "drop", Score: 40, Payload: pPooled},
			{ID: 5, Group: "keep", Score: 50},
		}, func(r handleRow) int { return r.ID }, func(a, b handleRow) bool {
			return a.ID == b.ID && a.Group == b.Group && a.Score == b.Score && a.Payload == b.Payload
		})
	}()

	keepOnly := rx.New(false)
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[handleRow]{
		Deps:    func(tr *rx.Track) { _ = keepOnly.Get(tr) },
		Filter:  func(r handleRow) bool { return !keepOnly.Peek() || r.Group == "keep" },
		Compare: func(a, b handleRow) int { return cmp.Compare(a.Score, b.Score) },
	})

	// Capture stale handles across RowRead (key 1), RowsSnapshot (separate derived over
	// same source for key 2 so key 3 stays subscriber-only and key 4 stays unexposed),
	// and tracked GetKey + IndexOf under a child owner (key 3).
	staleItem1, staleIdx1, ok := derived.RowRead(1)
	if !ok {
		t.Fatalf("missing RowRead(1)")
	}
	snapDerived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[handleRow]{
		Deps:    func(tr *rx.Track) { _ = keepOnly.Get(tr) },
		Filter:  func(r handleRow) bool { return r.ID != 3 && r.ID != 4 && (!keepOnly.Peek() || r.Group == "keep") },
		Compare: func(a, b handleRow) int { return cmp.Compare(a.Score, b.Score) },
	})
	var staleSnapItem2 rx.Read[handleRow]
	var staleSnapIdx2 rx.Read[int]
	for _, sr := range snapDerived.RowsSnapshot(rx.Untracked()) {
		if sr.Key == 2 {
			staleSnapItem2 = sr.Item
			staleSnapIdx2 = sr.Index
			break
		}
	}
	if staleSnapItem2 == nil {
		t.Fatalf("missing RowsSnapshot entry for key 2")
	}

	// Row 3: watch via tracked GetKey + IndexOf (allocating lazy r.index) under a child owner,
	// tracking the owner via weak.Pointer to verify owners/signals of evicted rows are GC'd.
	var stale3Fires atomic.Int64
	var weakRow3Owner weak.Pointer[rx.Owner]
	disposeRow3Watcher := func() func() {
		cCtx, cOwner := rx.NewRootContext(context.Background())
		weakRow3Owner = weak.Make(cOwner)
		rx.WatchSync(cCtx, func(tr *rx.Track) {
			_, _ = derived.GetKey(tr, 3)
			_ = derived.IndexOf(tr, 3)
			stale3Fires.Add(1)
		})
		return cOwner.Dispose
	}()

	// Evict rows 1, 2, 3, 4 via filter change (only row 5 stays).
	keepOnly.Set(true)
	if got := derived.PeekLen(); got != 1 {
		t.Fatalf("got filtered len %d, want 1", got)
	}

	// Documented miss behavior on evicted keys.
	if derived.UpdateKey(1, func(r *handleRow) { r.Score = 999 }) {
		t.Fatalf("UpdateKey on evicted key 1 returned true, want false")
	}
	if _, removed := derived.RemoveKey(1); removed {
		t.Fatalf("RemoveKey on evicted key 1 returned true, want false")
	}
	if _, found := derived.GetKey(rx.Untracked(), 1); found {
		t.Fatalf("GetKey on evicted key 1 returned true, want false")
	}
	if idx := derived.IndexOf(rx.Untracked(), 1); idx != -1 {
		t.Fatalf("got IndexOf on evicted key 1 = %d, want -1", idx)
	}

	// Remove rows 3 and 4 from source and dispose row 3's watcher owner; both the exposed
	// row's signal/index/owner and the lazily-pooled row's payload must be released for GC.
	src.RemoveKey(3)
	src.RemoveKey(4)
	disposeRow3Watcher()
	// Also test disposing the stale owner a second time is inert.
	disposeRow3Watcher()
	disposeRow3Watcher = nil
	// Clear snapDerived so its RowsSnapshot backing slab does not hold pExposed/pPooled.
	snapDerived.Clear()

	for range 4 {
		runtime.GC()
	}
	if weakRow3Owner.Value() != nil {
		t.Fatalf("disposed child owner for evicted row 3 was retained after GC")
	}
	if weakExposedPayload.Value() != nil {
		t.Fatalf("evicted exposed row signal/owner retained payload after disposal and GC")
	}
	if weakPooledPayload.Value() != nil {
		t.Fatalf("evicted lazily-pooled row retained payload after source removal and GC")
	}

	// Populate brand-new rows and re-introduce keys 1 and 2 (triggering pool reuse).
	src.Append(
		handleRow{ID: 100, Group: "keep", Score: 1},
		handleRow{ID: 101, Group: "keep", Score: 2},
		handleRow{ID: 102, Group: "keep", Score: 3},
	)
	keepOnly.Set(false)
	src.UpdateKey(1, func(r *handleRow) { r.Score = 111 })
	src.UpdateKey(2, func(r *handleRow) { r.Score = 222 })

	// Stale handles from before eviction must remain frozen and never observe recycled rows.
	if got := staleItem1.Peek().Score; got != 10 {
		t.Fatalf("got stale RowRead(1).Peek().Score = %d, want 10", got)
	}
	if got := staleIdx1.Peek(); got != 0 {
		t.Fatalf("got stale RowRead(1) index = %d, want 0", got)
	}
	if got := staleSnapItem2.Peek().Score; got != 20 {
		t.Fatalf("got stale RowsSnapshot(2).Peek().Score = %d, want 20", got)
	}
	if got := staleSnapIdx2.Peek(); got != 1 {
		t.Fatalf("got stale RowsSnapshot(2) index = %d, want 1", got)
	}

	// Writing directly to a type-asserted stale *Signal must not corrupt the live derived row.
	if staleSig, ok := staleItem1.(*rx.Signal[handleRow]); ok {
		staleSig.Set(handleRow{ID: 1, Group: "corrupted", Score: 9999})
	}
	if live, ok := derived.GetKey(rx.Untracked(), 1); !ok || live.Score != 111 || live.Group != "drop" {
		t.Fatalf("write to stale handle corrupted live derived row 1: (%+v, %v)", live, ok)
	}
	if live2, ok := derived.GetKey(rx.Untracked(), 2); !ok || live2.Score != 222 {
		t.Fatalf("got live derived row 2 = (%+v, %v), want Score=222", live2, ok)
	}
}
