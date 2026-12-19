package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26CleanupPanicKeepsComputationAlive guards RX2-01: a Track.OnCleanup
// callback that panics must surface as an ordinary panic, leave the runtime lock state
// correct, run the computation's other cleanups, and keep the computation subscribed so it
// runs again. Before the fix the panic unlocked an unlocked mutex on native (fatal error).
func TestBugfixIssue26CleanupPanicKeepsComputationAlive(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	s := rx.New(0)
	var runs, cleaned int
	var boomed bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = s.Get(tr)
		runs++
		tr.OnCleanup(func() { cleaned++ })
		tr.OnCleanup(func() {
			if !boomed {
				boomed = true
				panic("cleanup boom")
			}
		})
	})

	got := bugfixIssue26Recover(func() { s.Set(1) })
	if got != "cleanup boom" {
		t.Fatalf("Set(1) re-raised panic = %v, want %q", got, "cleanup boom")
	}
	if cleaned != 1 {
		t.Fatalf("remaining cleanups run = %d, want 1", cleaned)
	}

	s.Set(2)
	if runs != 2 {
		t.Fatalf("computation runs after recovered cleanup panic = %d, want 2", runs)
	}
	s.Set(3)
	if runs != 3 {
		t.Fatalf("computation runs after second write = %d, want 3", runs)
	}
}
