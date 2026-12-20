//go:build js && wasm

package scheduler_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/scheduler"
)

func TestSchedulerWasmRejectsSyncEventDispatch(t *testing.T) {
	if devhook.Enabled {
		t.Skip("fwdev panics with FW-APP-BLOCKING-HANDLER before the production error is returned; see app/events_dispatch_scope_fwdev_wasm_test.go")
	}
	ctx := context.Background()

	func() {
		ctx, exitDispatch := jsutil.WithEventDispatch(ctx)
		defer exitDispatch()

		if err := scheduler.Yield(ctx); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("Yield inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if err := scheduler.PostTask(ctx, scheduler.PriorityUserVisible, func() {}); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("PostTask inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if _, err := scheduler.RequestIdle(ctx, 10*time.Millisecond); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("RequestIdle inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
		if err := scheduler.ForEachChunked(ctx, []int{1, 2, 3}, 1, func(_ int, _ int) error { return nil }); !errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			t.Fatalf("ForEachChunked inside event dispatch = %v, want ErrBlockingInEventHandler", err)
		}
	}()

	// Outside event dispatch, scheduler.Yield must complete cleanly.
	done := make(chan error, 1)
	go func() {
		done <- scheduler.Yield(ctx)
	}()
	if err := <-done; err != nil {
		t.Fatalf("Yield outside event dispatch error = %v", err)
	}
}
