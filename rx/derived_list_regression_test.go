package rx_test

import (
	"cmp"
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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
// updates on a large sorted list switches to a single full rebuild instead of executing
// hundreds of O(N) MoveKey shifts, while in-place updates remain fully incremental.
func TestDerivedListFlushMoveBudgetBoundsWork(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	const total = 20_000
	items := make([]derivedRow, total)
	for i := range total {
		items[i] = derivedRow{ID: i, Name: "row", Category: "a", Score: i}
	}
	src := rx.NewKeyedList(items, func(r derivedRow) int { return r.ID })

	var lastStats rx.RebuildStats
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[derivedRow]{
		Filter:  func(r derivedRow) bool { return r.Category == "a" },
		Compare: func(a, b derivedRow) int { return cmp.Compare(a.Score, b.Score) },
		OnRebuild: func(rs rx.RebuildStats) {
			lastStats = rs
		},
	})

	// 1. 300 in-place updates (Score unchanged) must stay 100% incremental.
	rx.Batch(ctx, func() {
		for j := range 300 {
			src.UpdateKey(j*61, func(r *derivedRow) { r.Name = "in-place" })
		}
	})
	if !lastStats.Incremental {
		t.Fatalf("got 300 in-place updates Incremental=%v, want true", lastStats.Incremental)
	}

	// 2. 300 full-span moving updates (Score flips low <-> high) must fall back to one
	// full rebuild once the cumulative shift budget is exceeded, preserving exact order
	// and updated values for every row.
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
	if lastStats.Incremental {
		t.Fatalf("got 300 full-span moving updates Incremental=%v, want false (bounded rebuild fallback)", lastStats.Incremental)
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
