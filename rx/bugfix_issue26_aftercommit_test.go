package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26AfterCommitPanicKeepsLaterCallbacks guards RX2-06: one AfterCommit
// callback panicking must not drop the callbacks queued after it in the same batch, and
// the queue must keep working afterwards. The first panic is re-raised.
func TestBugfixIssue26AfterCommitPanicKeepsLaterCallbacks(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	var ranAfter, ranNext bool
	got := bugfixIssue26Recover(func() {
		rx.Batch(ctx, func() {
			rx.AfterCommit(ctx, func() { panic("boom") })
			rx.AfterCommit(ctx, func() { ranAfter = true })
		})
	})

	if got != "boom" {
		t.Fatalf("re-raised panic = %v, want %q", got, "boom")
	}
	if !ranAfter {
		t.Fatalf("callback queued after the panicking one ran = false, want true")
	}

	rx.Batch(ctx, func() {
		rx.AfterCommit(ctx, func() { ranNext = true })
	})
	if !ranNext {
		t.Fatalf("AfterCommit after a recovered panic ran = false, want true")
	}
}
