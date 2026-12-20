package rx_test

import (
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26DerivedRebuildReadsOnlyCopies guards RX-01 and RX2-05. A full derived
// rebuild (triggered by SetAll) is parked inside its filter, and another goroutine
// removes a source row the rebuild has not filtered yet. The rebuild must keep reading
// the copies it took under the source locks, so its filter never sees the zero value a
// recycled row holds, and the removal does not wait on the rebuild.
func TestBugfixIssue26DerivedRebuildReadsOnlyCopies(t *testing.T) {
	t.Parallel()
	const n = 8
	initial := make([]int, 0, n)
	for i := 1; i <= n; i++ {
		initial = append(initial, i)
	}
	ctx, root := rx.NewRootContext(nil)
	t.Cleanup(root.Dispose)

	src := rx.NewKeyedList(initial, func(v int) int { return v })

	// parking is armed only after NewDerivedList returns, because its first build
	// runs synchronously on the test goroutine.
	var parking atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	var sawZero atomic.Bool
	filter := func(v int) bool {
		if v == 0 {
			sawZero.Store(true)
		}
		if parking.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return true
	}
	rx.NewDerivedList(ctx, src, rx.DerivedListOptions[int]{Filter: filter})
	parking.Store(true)

	rebuildDone := make(chan struct{})
	go func() {
		defer close(rebuildDone)
		src.SetAll(initial[1:])
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("derived rebuild never reached its filter")
	}

	removeDone := make(chan struct{})
	go func() {
		defer close(removeDone)
		src.RemoveKey(n)
	}()
	select {
	case <-removeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("source removal blocked on a derived rebuild parked in its filter")
	}
	close(release)
	select {
	case <-rebuildDone:
	case <-time.After(10 * time.Second):
		t.Fatal("derived rebuild did not finish after release")
	}
	if sawZero.Load() {
		t.Fatal("filter saw a zero value from a row removed during the rebuild, want only copied live values")
	}
}

// TestBugfixIssue26RebuildThenSourceMutationIsNotLost checks that a source mutation made
// while a rebuild is between its copy and its apply is reflected in the derived list.
// The filter parks the rebuild at that point, the source drops its last row, and the
// rebuild is released. The runtime serializes the queued flush after the rebuild's
// apply, which is what this test guards.
func TestBugfixIssue26RebuildThenSourceMutationIsNotLost(t *testing.T) {
	t.Parallel()
	const n = 8
	initial := make([]int, 0, n)
	for i := 1; i <= n; i++ {
		initial = append(initial, i)
	}
	ctx, root := rx.NewRootContext(nil)
	t.Cleanup(root.Dispose)

	src := rx.NewKeyedList(initial, func(v int) int { return v })

	var parking atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	filter := func(int) bool {
		if parking.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return true
	}
	derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[int]{Filter: filter})
	parking.Store(true)

	rebuildDone := make(chan struct{})
	go func() {
		defer close(rebuildDone)
		src.SetAll(initial[1:])
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("derived rebuild never reached its filter")
	}

	mutateDone := make(chan struct{})
	go func() {
		defer close(mutateDone)
		src.RemoveKey(n)
	}()
	select {
	case <-mutateDone:
	case <-time.After(10 * time.Second):
		t.Fatal("source mutation blocked on a derived rebuild parked in its filter")
	}
	close(release)
	select {
	case <-rebuildDone:
	case <-time.After(10 * time.Second):
		t.Fatal("derived rebuild did not finish after release")
	}

	want := []int{2, 3, 4, 5, 6, 7}
	if got := derived.PeekAll(); !reflect.DeepEqual(got, want) {
		t.Fatalf("derived PeekAll got %v, want %v (source mutation lost)", got, want)
	}
}
