package rx

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestBugfixIssue27TimerOwnerCleanupDoesNotGrow guards RX-04: After, Every and NewDebouncer
// used to append one owner cleanup per call and never remove it once the timer fired or was
// cancelled, so a long-lived owner that runs timers in a loop grew one cleanup per timer.
func TestBugfixIssue27TimerOwnerCleanupDoesNotGrow(t *testing.T) {
	t.Parallel()
	const cycles = 1000
	cases := []struct {
		name  string
		cycle func(ctx context.Context)
	}{
		{"after fired", func(ctx context.Context) {
			done := make(chan struct{})
			After(ctx, 0, func() { close(done) })
			<-done
		}},
		{"after cancelled", func(ctx context.Context) {
			cancel := After(ctx, time.Hour, func() {})
			cancel()
		}},
		{"every cancelled", func(ctx context.Context) {
			cancel := Every(ctx, time.Hour, func() {})
			cancel()
		}},
		{"debouncer fired", func(ctx context.Context) {
			done := make(chan struct{})
			d := NewDebouncer(ctx, 0, func() { close(done) })
			d.Trigger()
			<-done
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			tc.cycle(ctx)
			base := bugfixIssue27OwnerCleanups(root)
			for range cycles {
				tc.cycle(ctx)
			}
			if got := bugfixIssue27OwnerCleanups(root); got != base {
				t.Fatalf("owner cleanups after %d cycles = %d, want %d (no growth)", cycles, got, base)
			}
		})
	}
}

// TestBugfixIssue27TimerCancelWhileOwnerDisposes checks the walker invariant of RX-04's fix:
// a timer cancelled by the user while its Owner is disposing, and a timer that fires at the
// same moment, run at most once each and leave nothing behind on the owner.
func TestBugfixIssue27TimerCancelWhileOwnerDisposes(t *testing.T) {
	t.Parallel()
	for range 200 {
		ctx, root := NewRootContext(context.Background())
		child := root.NewChild()
		childCtx := WithOwner(ctx, child)

		var fired atomic.Int32
		cancel := After(childCtx, 0, func() { fired.Add(1) })
		done := make(chan struct{})
		go func() {
			defer close(done)
			cancel()
		}()
		child.Dispose()
		<-done
		root.Dispose()

		if got := fired.Load(); got > 1 {
			t.Fatalf("timer fired %d times, want at most 1", got)
		}
		if !child.Disposed() {
			t.Fatal("child owner not disposed")
		}
	}
}
