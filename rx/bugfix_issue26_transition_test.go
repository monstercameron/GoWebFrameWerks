package rx_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26TransitionRecoversAfterPendingPanic guards RX2-02: a subscriber of
// IsPending that panics once must not leave the controller's publishing flag stuck, which
// would stop the controller from ever running queued transitions again.
func TestBugfixIssue26TransitionRecoversAfterPendingPanic(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)
		tctx := rx.WithTransitions(ctx)
		pending := rx.TransitionPending(tctx)

		var panicked bool
		rx.WatchSync(tctx, func(tr *rx.Track) {
			if pending(tr) && !panicked {
				panicked = true
				panic("pending subscriber")
			}
		})

		got := bugfixIssue26Recover(func() { rx.Transition(tctx, func() {}) })
		if got != nil && got != "pending subscriber" {
			t.Fatalf("unexpected panic = %v, want %q or none", got, "pending subscriber")
		}

		done := make(chan struct{})
		rx.Transition(tctx, func() { close(done) })
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("second Transition ran = false within 1s, want true after a recovered pending panic")
		}
	})
}
