package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26CycleBystanderRunsAfterPanic guards RX-02: when a dependency cycle raises
// FW-RX-CYCLE during a flush, a computation that was queued in the same flush but is not part
// of the cycle must still run on the next write.
func TestBugfixIssue26CycleBystanderRunsAfterPanic(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	on := rx.New(false)
	a := rx.New(0)
	b := rx.New(0)
	x := rx.New(0)

	// A and B form a cycle only while on is true; A also writes x.
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if !on.Get(tr) {
			return
		}
		v := a.Get(tr)
		x.Set(v)
		b.Set(v + 1)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if !on.Get(tr) {
			return
		}
		a.Set(b.Get(tr) + 1)
	})

	// The bystander reads x and is created last.
	var seen, runs int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seen = x.Get(tr)
		runs++
	})

	got := bugfixIssue26Recover(func() { on.Set(true) })
	if got == nil {
		t.Fatalf("on.Set(true) panicked = false, want the FW-RX-CYCLE panic")
	}

	on.Set(false)
	before := runs
	x.Set(-12345)
	if runs == before {
		t.Fatalf("bystander runs after the cycle panic = %d, want more than %d", runs, before)
	}
	if seen != -12345 {
		t.Fatalf("bystander saw x = %d, want -12345", seen)
	}
}
