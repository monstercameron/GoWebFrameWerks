package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26OptimisticPendingCountRecoversAfterPanic guards RX2-03: a PendingCount
// subscriber that panics once must not freeze the pending indicator of OptimisticValue.
func TestBugfixIssue26OptimisticPendingCountRecoversAfterPanic(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	base := rx.New(10)
	ov := rx.Optimistic(ctx, base.Get, func(cur, pending int) int { return cur + pending })

	var last int
	var panicked bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		last = ov.PendingCount(tr)
		if last == 1 && !panicked {
			panicked = true
			panic("pending subscriber")
		}
	})

	got := bugfixIssue26Recover(func() { ov.Add(5) })
	if got != "pending subscriber" {
		t.Fatalf("first Add re-raised panic = %v, want %q", got, "pending subscriber")
	}

	ov.Add(7)
	if last != 2 {
		t.Fatalf("PendingCount after second Add = %d, want 2", last)
	}
}
