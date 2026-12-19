package rx_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue27TimersStopWhenOwnerDisposes guards that releasing the per-owner timer
// bookkeeping of RX-04 still stops every pending After, Every and Debouncer when the owner
// disposes before they fire, and that a timer which already fired is not run again.
func TestBugfixIssue27TimersStopWhenOwnerDisposes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)
		var afterRuns, everyRuns, debounceRuns, firedRuns atomic.Int32
		childOwner := root.NewChild()
		childCtx := rx.WithOwner(ctx, childOwner)
		rx.After(childCtx, 50*time.Millisecond, func() { afterRuns.Add(1) })
		rx.Every(childCtx, 10*time.Millisecond, func() { everyRuns.Add(1) })
		deb := rx.NewDebouncer(childCtx, 20*time.Millisecond, func() { debounceRuns.Add(1) })
		deb.Trigger()
		rx.After(ctx, 5*time.Millisecond, func() { firedRuns.Add(1) })

		time.Sleep(10 * time.Millisecond)
		childOwner.Dispose()
		time.Sleep(time.Second)

		if got := firedRuns.Load(); got != 1 {
			t.Fatalf("After on the live owner ran %d times, want 1", got)
		}
		if got := afterRuns.Load(); got != 0 {
			t.Fatalf("After on the disposed owner ran %d times, want 0", got)
		}
		if got := everyRuns.Load(); got > 1 {
			t.Fatalf("Every ran %d times before the owner disposed, want at most 1", got)
		}
		if got := debounceRuns.Load(); got != 0 {
			t.Fatalf("Debouncer on the disposed owner ran %d times, want 0", got)
		}
	})
}

// TestBugfixIssue27CancelAfterOwnerDisposeIsNoOp checks that a cancel function returned
// after its owner disposed, or called twice, neither panics nor runs the timer.
func TestBugfixIssue27CancelAfterOwnerDisposeIsNoOp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		var runs atomic.Int32
		cancel := rx.After(ctx, time.Millisecond, func() { runs.Add(1) })
		root.Dispose()
		cancel()
		cancel()
		time.Sleep(time.Second)

		if got := runs.Load(); got != 0 {
			t.Fatalf("After ran %d times after its owner disposed, want 0", got)
		}
	})
}
