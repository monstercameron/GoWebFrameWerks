package rx

import (
	"context"
	"testing"
)

// bugfixIssue26InternalRecover runs fn and returns the value it panicked with, or nil.
func bugfixIssue26InternalRecover(fn func()) (got any) {
	defer func() { got = recover() }()
	fn()
	return nil
}

// TestBugfixIssue26SuspenseBoundaryPublishesAfterPanic guards RX2-03 for SuspenseBoundary:
// a PendingCount subscriber that panics once must not stop later pending counts from
// being published.
func TestBugfixIssue26SuspenseBoundaryPublishesAfterPanic(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	ctx, sb := WithSuspenseBoundary(ctx)

	var last int
	var panicked bool
	WatchSync(ctx, func(tr *Track) {
		last = sb.PendingCount(tr)
		if last == 1 && !panicked {
			panicked = true
			panic("pending subscriber")
		}
	})

	got := bugfixIssue26InternalRecover(func() { sb.addPending(1) })
	if got != "pending subscriber" {
		t.Fatalf("first addPending re-raised panic = %v, want %q", got, "pending subscriber")
	}

	sb.addPending(1)
	if got := sb.PeekPending(); got != 2 {
		t.Fatalf("PeekPending() after second addPending = %d, want 2", got)
	}
	if last != 2 {
		t.Fatalf("subscriber saw PendingCount = %d, want 2", last)
	}
}
