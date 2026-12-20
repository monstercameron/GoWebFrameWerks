package rx_test

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type incrementalSortRow struct {
	id   int
	rank int
}

func compareIncrementalSortRow(a, b incrementalSortRow) int {
	if c := cmp.Compare(a.rank, b.rank); c != 0 {
		return c
	}
	return cmp.Compare(a.id, b.id)
}

// TestBugfixIssue26IncrementalSortReadsOnlyCopies guards the incremental sorted merge
// of a derived list (rx/derived_sort.go). A batch moves one row far enough that the
// flush leaves the per-key path and merges the dirty keys in bulk. The merge's filter is
// parked, and another goroutine then removes and updates source rows. Those writes must
// not wait on the parked merge, because the merge must hold no source lock while user
// code runs, and the merge must never read a zeroed, recycled row. After release the
// derived list must match the source, so the concurrent writes are not lost.
func TestBugfixIssue26IncrementalSortReadsOnlyCopies(t *testing.T) {
	t.Parallel()
	const n = 200
	initial := make([]incrementalSortRow, 0, n)
	for i := 1; i <= n; i++ {
		initial = append(initial, incrementalSortRow{id: i, rank: i * 10})
	}
	ctx, root := rx.NewRootContext(nil)
	t.Cleanup(root.Dispose)

	src := rx.NewKeyedList(initial, func(r incrementalSortRow) int { return r.id })

	// The batch moves row 2 by more than half the list, so applyOne asks for the merge.
	// Row 2 is filtered once by the per-key attempt and once by the merge: park on the
	// second call. parkFrom is armed only after NewDerivedList returns, because its first
	// build runs on the test goroutine.
	var armed atomic.Bool
	var row2Calls atomic.Int32
	var sawZero atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	filter := func(r incrementalSortRow) bool {
		if r.id == 0 {
			sawZero.Store(true)
		}
		if r.id == 2 && armed.Load() && row2Calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return true
	}
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[incrementalSortRow]{
		Filter:  filter,
		Compare: compareIncrementalSortRow,
	})
	armed.Store(true)

	batchDone := make(chan struct{})
	go func() {
		defer close(batchDone)
		rx.Batch(ctx, func() {
			src.UpdateKey(1, func(r *incrementalSortRow) { r.rank = 15 })
			src.UpdateKey(2, func(r *incrementalSortRow) { r.rank = 1_000_000 })
		})
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("incremental merge never reached its filter")
	}

	writesDone := make(chan struct{})
	go func() {
		defer close(writesDone)
		src.RemoveKey(n)
		src.UpdateKey(3, func(r *incrementalSortRow) { r.rank = 5 })
	}()
	select {
	case <-writesDone:
	case <-time.After(10 * time.Second):
		t.Fatal("source writes blocked on an incremental merge parked in its filter")
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-batchDone:
	case <-time.After(10 * time.Second):
		t.Fatal("incremental merge did not finish after release")
	}

	if sawZero.Load() {
		t.Fatal("filter saw a zero value from a row removed during the merge, want only copied live values")
	}
	want := src.PeekAll()
	slices.SortFunc(want, compareIncrementalSortRow)
	got := derived.PeekAll()
	if !slices.Equal(got, want) {
		t.Fatalf("derived PeekAll got %v, want %v (concurrent source write lost)", got, want)
	}
}

// TestBugfixIssue26IncrementalSortFallsBackWhenDerivedRestructured guards the fallback of
// the incremental merge. The merge is parked in its filter (after it copied the derived
// rows, before it applies), and the derived list is restructured in the
// meantime (a row removal bumps its order version). The parked merge must notice, apply nothing from
// its stale plan, and fall back to a rebuild, so the final list equals a fresh sort of
// the source with no row lost or duplicated.
func TestBugfixIssue26IncrementalSortFallsBackWhenDerivedRestructured(t *testing.T) {
	t.Parallel()
	const n = 200
	initial := make([]incrementalSortRow, 0, n)
	for i := 1; i <= n; i++ {
		initial = append(initial, incrementalSortRow{id: i, rank: i * 10})
	}
	ctx, root := rx.NewRootContext(nil)
	t.Cleanup(root.Dispose)

	src := rx.NewKeyedList(initial, func(r incrementalSortRow) int { return r.id })

	var armed atomic.Bool
	var row2Calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	filter := func(r incrementalSortRow) bool {
		if r.id == 2 && armed.Load() && row2Calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return true
	}
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[incrementalSortRow]{
		Filter:  filter,
		Compare: compareIncrementalSortRow,
	})
	armed.Store(true)

	batchDone := make(chan struct{})
	go func() {
		defer close(batchDone)
		rx.Batch(ctx, func() {
			src.UpdateKey(1, func(r *incrementalSortRow) { r.rank = 15 })
			src.UpdateKey(2, func(r *incrementalSortRow) { r.rank = 1_000_000 })
		})
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("incremental merge never reached its filter")
	}

	restructured := make(chan struct{})
	go func() {
		defer close(restructured)
		derived.RemoveKey(50)
	}()
	select {
	case <-restructured:
	case <-time.After(10 * time.Second):
		t.Fatal("derived restructuring blocked on an incremental merge parked in its filter")
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-batchDone:
	case <-time.After(10 * time.Second):
		t.Fatal("incremental merge did not finish after release")
	}

	want := src.PeekAll()
	slices.SortFunc(want, compareIncrementalSortRow)
	got := derived.PeekAll()
	if !slices.Equal(got, want) {
		t.Fatalf("derived PeekAll got %d rows %v, want %d rows %v", len(got), got, len(want), want)
	}
}
