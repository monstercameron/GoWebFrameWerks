package rx

import (
	"context"
	"testing"
)

// bugfixIssue27OwnerCleanups returns the number of cleanups registered on o. It takes the
// owner lock because the runtime drains microtasks on a timer goroutine on native builds.
func bugfixIssue27OwnerCleanups(o *Owner) int {
	o.lock()
	defer o.unlock()
	return len(o.cleanups)
}

// TestBugfixIssue27MicrotaskCleanupDoesNotGrowPerCycle guards RX2-07: every drain cycle used
// to register a fresh owner cleanup for ScheduleMicrotask, because the per-queue set of
// owners that already had one was reset on each drain. A long-lived owner that schedules a
// microtask each turn therefore grew one cleanup per turn until it was disposed.
func TestBugfixIssue27MicrotaskCleanupDoesNotGrowPerCycle(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	const cycles = 500
	ran := 0
	cycle := func() {
		ScheduleMicrotask(ctx, func() { ran++ })
		FlushMicrotasks(ctx)
	}
	cycle()
	base := bugfixIssue27OwnerCleanups(root)
	for range cycles {
		cycle()
	}

	if ran != cycles+1 {
		t.Fatalf("microtasks run = %d, want %d", ran, cycles+1)
	}
	if got := bugfixIssue27OwnerCleanups(root); got != base {
		t.Fatalf("owner cleanups after %d drain cycles = %d, want %d (no growth)", cycles, got, base)
	}
}

// TestBugfixIssue27MicrotaskStillCancelledOnDisposeAfterCycles checks the behaviour the
// single registration must keep: a microtask queued on an owner after many drain cycles is
// dropped when that owner disposes before the queue drains.
func TestBugfixIssue27MicrotaskStillCancelledOnDisposeAfterCycles(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	child := root.NewChild()
	childCtx := WithOwner(ctx, child)

	for range 50 {
		ScheduleMicrotask(ctx, func() {})
		FlushMicrotasks(ctx)
	}

	ranAfterDispose := false
	ScheduleMicrotask(childCtx, func() { ranAfterDispose = true })
	child.Dispose()
	FlushMicrotasks(ctx)
	root.Dispose()

	if ranAfterDispose {
		t.Fatal("microtask ran after its owner disposed, want it cancelled")
	}
}
