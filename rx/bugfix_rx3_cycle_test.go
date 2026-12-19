package rx_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixRx3TwoNodeCycleStillPanics proves the cycle guard still detects a real A->B->A loop.
func TestBugfixRx3TwoNodeCycleStillPanics(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	a := rx.New(0)
	b := rx.New(0)
	assertErrCode(t, func() {
		rx.WatchSync(ctx, func(tr *rx.Track) { b.Set(a.Get(tr) + 1) })
		rx.WatchSync(ctx, func(tr *rx.Track) { a.Set(b.Get(tr) + 1) })
	}, errcode.RXCycle)
}

// TestBugfixRx3ConcurrentWritersNotACycle proves a long flush kept busy by other goroutines'
// writes is not reported as a cycle.
func TestBugfixRx3ConcurrentWritersNotACycle(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	sig := rx.New(0)
	var runs atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		sig.Get(tr)
		runs.Add(1)
	})

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 1; i <= 2000; i++ {
				sig.Set(g*100000 + i)
			}
		}(g)
	}
	wg.Wait()
	if runs.Load() < 2 {
		t.Fatalf("got %d runs, want at least 2", runs.Load())
	}
}
