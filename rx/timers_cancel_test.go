package rx_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Cancel prevents any fire that has not started. When no callback is in flight,
// no fire starts after Cancel returns.
func TestCancelStopsDebouncerFireThatHasNotStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		var fires atomic.Int32
		d := rx.NewDebouncer(ctx, 10*time.Millisecond, func() { fires.Add(1) })
		d.Trigger()
		d.Cancel()
		time.Sleep(time.Second)
		synctest.Wait()
		if got := fires.Load(); got != 0 {
			t.Fatalf("got %d debouncer fires after Cancel with none in flight, want 0", got)
		}
	})
}

func TestCancelStopsAfterThatHasNotStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		var fires atomic.Int32
		cancel := rx.After(ctx, 10*time.Millisecond, func() { fires.Add(1) })
		cancel()
		time.Sleep(time.Second)
		synctest.Wait()
		if got := fires.Load(); got != 0 {
			t.Fatalf("got %d After fires after cancel with none in flight, want 0", got)
		}
	})
}
