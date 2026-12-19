package app_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func TestOnBeforeUnloadFlushMultipleAndOrder(t *testing.T) {
	hooks := observers.NewLifecycleHooks()
	ctx, owner := rx.NewRootContext(observers.WithLifecycleHooks(context.Background(), hooks))
	defer owner.Dispose()

	var order []int
	app.OnBeforeUnload(ctx, func() { order = append(order, 1) })
	app.OnBeforeUnload(ctx, func() { order = append(order, 2) })
	app.OnBeforeUnload(ctx, nil) // safe no-op

	app.FlushBeforeUnload(ctx)
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("FlushBeforeUnload order = %v, want [1 2]", order)
	}

	// Wired automatically to observers.OnPageHide and observers.OnBeforeUnload.
	hooks.TriggerPageHide()
	if len(order) != 4 || order[2] != 1 || order[3] != 2 {
		t.Fatalf("TriggerPageHide order = %v, want [1 2 1 2]", order)
	}

	if prompted := hooks.TriggerBeforeUnload(); prompted {
		t.Fatalf("TriggerBeforeUnload prompted = true, want false")
	}
	if len(order) != 6 || order[4] != 1 || order[5] != 2 {
		t.Fatalf("TriggerBeforeUnload order = %v, want [1 2 1 2 1 2]", order)
	}
}

func TestOnBeforeUnloadCancelAndOwnerDispose(t *testing.T) {
	hooks := observers.NewLifecycleHooks()
	ctx, owner := rx.NewRootContext(observers.WithLifecycleHooks(context.Background(), hooks))

	var first, second int
	cancelFirst := app.OnBeforeUnload(ctx, func() { first++ })
	app.OnBeforeUnload(ctx, func() { second++ })

	// Cancel first handler; idempotent on repeated calls.
	cancelFirst()
	cancelFirst()

	app.FlushBeforeUnload(ctx)
	if first != 0 || second != 1 {
		t.Fatalf("after cancelFirst: first=%d second=%d, want 0, 1", first, second)
	}

	// Disposing Owner cleans up remaining handlers and detaches observer hooks.
	owner.Dispose()

	app.FlushBeforeUnload(ctx)
	hooks.TriggerPageHide()
	hooks.TriggerBeforeUnload()
	if first != 0 || second != 1 {
		t.Fatalf("after Owner.Dispose(): first=%d second=%d, want 0, 1", first, second)
	}

	// Registering on an already-disposed Owner is a safe no-op.
	called := 0
	cancel := app.OnBeforeUnload(ctx, func() { called++ })
	cancel()
	app.FlushBeforeUnload(ctx)
	if called != 0 {
		t.Fatalf("called on disposed owner = %d, want 0", called)
	}
}

func TestOnBeforeUnloadChildOwnerDoesNotDetachSibling(t *testing.T) {
	hooks := observers.NewLifecycleHooks()
	rootCtx, rootOwner := rx.NewRootContext(observers.WithLifecycleHooks(context.Background(), hooks))
	defer rootOwner.Dispose()

	childOwner1 := rx.NewChildOwner(rootOwner)
	childCtx1 := rx.WithOwner(rootCtx, childOwner1)
	childOwner2 := rx.NewChildOwner(rootOwner)
	childCtx2 := rx.WithOwner(rootCtx, childOwner2)
	defer childOwner2.Dispose()

	var c1, c2 int
	app.OnBeforeUnload(childCtx1, func() { c1++ })
	app.OnBeforeUnload(childCtx2, func() { c2++ })

	// Dispose the first child owner (which triggered initial wiring).
	childOwner1.Dispose()

	// Sibling callback must still fire on PageHide and FlushBeforeUnload.
	hooks.TriggerPageHide()
	app.FlushBeforeUnload(rootCtx)

	if c1 != 0 || c2 != 2 {
		t.Fatalf("got c1=%d c2=%d, want 0, 2", c1, c2)
	}
}

func TestOnBeforeUnloadContextCancelCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hooks := observers.NewLifecycleHooks()
		baseCtx, cancel := context.WithCancel(observers.WithLifecycleHooks(context.Background(), hooks))
		ctx, owner := rx.NewRootContext(baseCtx)
		defer owner.Dispose()

		var hits atomic.Int32
		app.OnBeforeUnload(ctx, func() { hits.Add(1) })

		app.FlushBeforeUnload(ctx)
		if hits.Load() != 1 {
			t.Fatalf("hits = %d, want 1", hits.Load())
		}

		cancel()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			before := hits.Load()
			app.FlushBeforeUnload(ctx)
			if hits.Load() == before {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("callback was not unregistered after context cancellation")
	})
}

func TestFlushBeforeUnloadPanicRecoveryAndIsolation(t *testing.T) {
	ctx1, owner1 := rx.NewRootContext(context.Background())
	defer owner1.Dispose()
	ctx2, owner2 := rx.NewRootContext(context.Background())
	defer owner2.Dispose()

	var reportedErr error
	var mu sync.Mutex
	owner1.SetErrorHandler(func(err error) bool {
		mu.Lock()
		reportedErr = err
		mu.Unlock()
		return true
	})

	afterPanicRan := false
	otherRuntimeRan := false

	app.OnBeforeUnload(ctx1, func() { panic("boom during flush") })
	app.OnBeforeUnload(ctx1, func() { afterPanicRan = true })
	app.OnBeforeUnload(ctx2, func() { otherRuntimeRan = true })

	app.FlushBeforeUnload(ctx1)

	if !afterPanicRan {
		t.Fatal("subsequent callback did not run after earlier callback panicked")
	}
	if otherRuntimeRan {
		t.Fatal("FlushBeforeUnload(ctx1) leaked into isolated ctx2 runtime")
	}
	mu.Lock()
	gotErr := reportedErr
	mu.Unlock()
	if gotErr == nil {
		t.Fatal("expected recovered panic to be reported to owner error handler")
	}
}

func TestOnBeforeUnloadConcurrentRegisterAndCleanupNoOrphan(t *testing.T) {
	hooks := observers.NewLifecycleHooks()
	ctx, owner := rx.NewRootContext(observers.WithLifecycleHooks(context.Background(), hooks))
	defer owner.Dispose()

	const workers = 8
	const iters = 200
	var wg sync.WaitGroup
	var lost atomic.Int32

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				var fired atomic.Bool
				cancel := app.OnBeforeUnload(ctx, func() {
					fired.Store(true)
				})
				app.FlushBeforeUnload(ctx)
				if !fired.Load() {
					lost.Add(1)
				}
				cancel()
			}
		}()
	}
	wg.Wait()

	if n := lost.Load(); n != 0 {
		t.Fatalf("lost %d OnBeforeUnload registrations due to concurrent registry cleanup race", n)
	}
}
