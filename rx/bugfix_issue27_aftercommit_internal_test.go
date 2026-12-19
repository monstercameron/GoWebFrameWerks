package rx

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

// TestBugfixIssue27AfterCommitCleanupDoesNotGrowPerCycle guards the sibling of RX2-07: the
// AfterCommit queue kept its per-owner "already has a cleanup" set only until the queue
// drained, so an owner that queues work during every mount registered one cleanup per cycle.
func TestBugfixIssue27AfterCommitCleanupDoesNotGrowPerCycle(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	rt := root.Runtime()

	const cycles = 500
	ran := 0
	cycle := func() {
		rxinternal.BeginMount(rt)
		AfterCommit(ctx, func() { ran++ })
		rxinternal.EndMount(rt)
	}
	cycle()
	base := bugfixIssue27OwnerCleanups(root)
	for range cycles {
		cycle()
	}

	if ran != cycles+1 {
		t.Fatalf("AfterCommit callbacks run = %d, want %d", ran, cycles+1)
	}
	if got := bugfixIssue27OwnerCleanups(root); got != base {
		t.Fatalf("owner cleanups after %d mount cycles = %d, want %d (no growth)", cycles, got, base)
	}
}

// TestBugfixIssue27AfterCommitStillCancelledOnDisposeAfterCycles checks that the single
// registration still drops a callback queued during a mount when its owner disposes first.
func TestBugfixIssue27AfterCommitStillCancelledOnDisposeAfterCycles(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	rt := root.Runtime()
	child := root.NewChild()
	childCtx := WithOwner(ctx, child)

	for range 20 {
		rxinternal.BeginMount(rt)
		AfterCommit(childCtx, func() {})
		rxinternal.EndMount(rt)
	}
	ran := false
	rxinternal.BeginMount(rt)
	AfterCommit(childCtx, func() { ran = true })
	child.Dispose()
	rxinternal.EndMount(rt)

	if ran {
		t.Fatal("AfterCommit callback ran after its owner disposed, want it dropped")
	}
}

// TestBugfixIssue27DebouncerIdleHoldsNothing checks that a Debouncer lists nothing on its
// owner once it is idle again, after a fire, a Cancel and a Flush.
func TestBugfixIssue27DebouncerIdleHoldsNothing(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	count := func() int {
		root.lock()
		defer root.unlock()
		n := 0
		for c := root.firstChild; c != nil; c = c.nextSibling {
			n++
		}
		return n
	}

	// The delay is long so the timer never fires during the test: with a zero
	// delay it could fire on its own goroutine before Flush and empty the
	// pending state, which made this test flaky under -race on Linux.
	d := NewDebouncer(ctx, time.Hour, func() {})
	d.Trigger()
	if got := count(); got != 1 {
		t.Fatalf("armed Debouncer scopes on owner = %d, want 1", got)
	}
	d.Cancel()
	if got := count(); got != 0 {
		t.Fatalf("cancelled Debouncer scopes on owner = %d, want 0", got)
	}
	d.Trigger()
	d.Trigger()
	if !d.Flush() {
		t.Fatal("Flush on an armed Debouncer = false, want true")
	}
	if got := count(); got != 0 {
		t.Fatalf("flushed Debouncer scopes on owner = %d, want 0", got)
	}
	d.Trigger()
	root.Dispose()
	if d.Pending() {
		t.Fatal("Debouncer still pending after its owner disposed")
	}
}
