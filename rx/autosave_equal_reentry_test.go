package rx_test

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// An Equal callback that re-enters the controller must not deadlock: Equal runs
// without the controller lock held.
func TestAutoSaveEqualCallbackMayReenterController(t *testing.T) {
	// No deferred Dispose: after a deadlock the controller lock stays held, so a
	// dispose would hang the failure report.
	ctx, _ := rx.NewRootContext(context.Background())

	src := rx.New("a")
	var as *rx.AutoSaveController[string]
	as = rx.AutoSave(ctx, src.Get, time.Hour, func(context.Context, string) error { return nil },
		rx.AutoSaveOptions[string]{
			Equal: func(a, b string) bool {
				as.Cancel()
				return a == b
			},
		})

	done := make(chan struct{})
	go func() {
		src.Set("b")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("got a deadlock: Equal re-entered the AutoSave controller while its lock was held, want no deadlock")
	}
}
