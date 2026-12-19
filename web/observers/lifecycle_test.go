package observers

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func testLifecycleCtx(t *testing.T) (context.Context, *LifecycleHooks, *rx.Owner) {
	t.Helper()
	hooks := NewLifecycleHooks()
	ctx, owner := rx.NewRootContext(WithLifecycleHooks(context.Background(), hooks))
	t.Cleanup(owner.Dispose)
	return ctx, hooks, owner
}

func TestOnPageHideFlushesDirtyDraftBeforeReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, hooks, _ := testLifecycleCtx(t)

		// Simulate an editor draft with a 700ms autosave debounce timer.
		const debounceDelay = 700 * time.Millisecond

		var mu sync.Mutex
		var draftText string
		var dirty bool
		var persisted string
		var flushCount int
		var debounceTimer *time.Timer

		flushSync := func() {
			mu.Lock()
			if debounceTimer != nil {
				debounceTimer.Stop()
				debounceTimer = nil
			}
			if !dirty {
				mu.Unlock()
				return
			}
			persisted = draftText
			dirty = false
			flushCount++
			mu.Unlock()
		}

		typeInput := func(text string) {
			mu.Lock()
			draftText = text
			dirty = true
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(debounceDelay, flushSync)
			mu.Unlock()
		}

		OnPageHide(ctx, flushSync)

		// User types into the draft; debounce won't fire for 700ms.
		typeInput("critical unsaved note before reload")

		// Wait 200ms (still well before the 700ms debounce) — nothing persisted yet.
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		beforeReload := persisted
		mu.Unlock()
		if beforeReload != "" {
			t.Fatalf("expected empty persisted draft before 700ms debounce, got %q", beforeReload)
		}

		// Simulate user hitting Reload / closing tab at 200ms -> synchronous PageHide flush!
		hooks.TriggerPageHide()

		mu.Lock()
		afterReload := persisted
		flushesAfterPageHide := flushCount
		stillDirty := dirty
		mu.Unlock()

		if afterReload != "critical unsaved note before reload" {
			t.Fatalf("persisted draft after PageHide got %q, want %q", afterReload, "critical unsaved note before reload")
		}
		if stillDirty {
			t.Fatal("expected draft to be marked clean after synchronous PageHide flush")
		}
		if flushesAfterPageHide != 1 {
			t.Fatalf("flushCount got %d, want 1", flushesAfterPageHide)
		}

		// Triggering visibilitychange -> hidden when already clean does not double-flush.
		hooks.TriggerVisibilityHidden()
		mu.Lock()
		flushesAfterNoOp := flushCount
		mu.Unlock()
		if flushesAfterNoOp != 1 {
			t.Fatalf("expected no duplicate flush when clean, got %d", flushesAfterNoOp)
		}

		// Typing again and switching tabs (visibilitychange -> hidden) flushes synchronously too.
		typeInput("updated text before tab switch")
		hooks.TriggerVisibilityHidden()

		mu.Lock()
		afterHidden := persisted
		flushesAfterHidden := flushCount
		mu.Unlock()
		if afterHidden != "updated text before tab switch" || flushesAfterHidden != 2 {
			t.Fatalf("visibility hidden flush got (%q, %d), want (%q, 2)", afterHidden, flushesAfterHidden, "updated text before tab switch")
		}
	})
}

func TestOnBeforeUnloadDirtyPrompt(t *testing.T) {
	ctx, hooks, _ := testLifecycleCtx(t)

	dirty := false
	cleanCalls := 0
	dirtyCalls := 0

	OnBeforeUnload(ctx, func() bool {
		cleanCalls++
		return false
	})
	OnBeforeUnload(ctx, func() bool {
		dirtyCalls++
		return dirty
	})

	if hooks.TriggerBeforeUnload() {
		t.Fatal("expected prompted=false when draft is clean")
	}
	if cleanCalls != 1 || dirtyCalls != 1 {
		t.Fatalf("expected both handlers invoked, got (%d, %d)", cleanCalls, dirtyCalls)
	}

	dirty = true
	if !hooks.TriggerBeforeUnload() {
		t.Fatal("expected prompted=true when draft is dirty")
	}
	if cleanCalls != 2 || dirtyCalls != 2 {
		t.Fatalf("expected both handlers invoked on second trigger, got (%d, %d)", cleanCalls, dirtyCalls)
	}
}

func TestLifecycleOwnerDisposeCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hooks := NewLifecycleHooks()
		ctx, owner := rx.NewRootContext(WithLifecycleHooks(context.Background(), hooks))

		pageHideCalls := 0
		beforeUnloadCalls := 0

		OnPageHide(ctx, func() {
			pageHideCalls++
		})
		OnBeforeUnload(ctx, func() bool {
			beforeUnloadCalls++
			return true
		})

		// Nil callbacks are safe no-ops.
		OnPageHide(ctx, nil)
		OnBeforeUnload(ctx, nil)

		hooks.TriggerPageHide()
		if pageHideCalls != 1 {
			t.Fatalf("pageHideCalls got %d, want 1", pageHideCalls)
		}
		if !hooks.TriggerBeforeUnload() || beforeUnloadCalls != 1 {
			t.Fatalf("beforeUnloadCalls got %d, want 1", beforeUnloadCalls)
		}

		// Disposing Owner must unregister both PageHide and BeforeUnload listeners.
		owner.Dispose()

		hooks.TriggerPageHide()
		hooks.TriggerVisibilityHidden()
		if hooks.TriggerBeforeUnload() {
			t.Fatal("expected prompted=false after Owner.Dispose()")
		}
		if pageHideCalls != 1 || beforeUnloadCalls != 1 {
			t.Fatalf("listeners fired after Owner.Dispose(): pageHide=%d beforeUnload=%d", pageHideCalls, beforeUnloadCalls)
		}

		// Registering on an already-disposed Owner is a safe no-op.
		OnPageHide(ctx, func() { pageHideCalls++ })
		OnBeforeUnload(ctx, func() bool { beforeUnloadCalls++; return true })
		hooks.TriggerPageHide()
		if hooks.TriggerBeforeUnload() || pageHideCalls != 1 || beforeUnloadCalls != 1 {
			t.Fatal("expected no-op registration on disposed Owner")
		}

		// Context cancellation also unregisters listeners cleanly.
		cancelCtx, cancel := context.WithCancel(WithLifecycleHooks(context.Background(), hooks))
		cancelHits := 0
		OnPageHide(cancelCtx, func() { cancelHits++ })
		hooks.TriggerPageHide()
		if cancelHits != 1 {
			t.Fatalf("cancelHits got %d, want 1", cancelHits)
		}
		cancel()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			hooks.mu.Lock()
			n := len(hooks.pageHide)
			hooks.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		hooks.TriggerPageHide()
		if cancelHits != 1 {
			t.Fatalf("expected no callback after ctx cancel, got %d", cancelHits)
		}
	})
}

func TestRegisterCleanupCtxDoneWithOwner(t *testing.T) {
	t.Run("ctx_cancel_runs_before_owner_dispose_once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hooks := NewLifecycleHooks()
			rootCtx, owner := rx.NewRootContext(WithLifecycleHooks(context.Background(), hooks))
			ctx, cancel := context.WithCancel(rootCtx)

			var cleanups atomic.Int32
			done := make(chan struct{})
			registerCleanup(ctx, func() {
				cleanups.Add(1)
				close(done)
			})

			var hits atomic.Int32
			OnPageHide(ctx, func() { hits.Add(1) })

			hooks.TriggerPageHide()
			if hits.Load() != 1 {
				t.Fatalf("hits got %d, want 1", hits.Load())
			}

			// Canceling the derived ctx must trigger cleanup even though rootOwner is still alive.
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("cleanup did not run on ctx cancel when rx.Owner was present")
			}
			if owner.Disposed() {
				t.Fatal("rootOwner should still be alive after derived ctx cancel")
			}

			// Wait briefly for OnPageHide's AfterFunc cleanup to detach.
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				hooks.mu.Lock()
				n := len(hooks.pageHide)
				hooks.mu.Unlock()
				if n == 0 {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			hooks.TriggerPageHide()
			if hits.Load() != 1 {
				t.Fatalf("OnPageHide fired after ctx cancel: hits=%d", hits.Load())
			}

			// Disposing owner afterwards must NOT double-run cleanup.
			owner.Dispose()
			if got := cleanups.Load(); got != 1 {
				t.Fatalf("cleanups got %d, want 1", got)
			}
		})
	})

	t.Run("owner_dispose_stops_afterfunc_once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, owner := rx.NewRootContext(context.Background())
			ctx, cancel := context.WithCancel(rootCtx)

			var cleanups atomic.Int32
			registerCleanup(ctx, func() {
				cleanups.Add(1)
			})

			owner.Dispose()
			if got := cleanups.Load(); got != 1 {
				t.Fatalf("cleanups after Dispose got %d, want 1", got)
			}

			cancel()
			time.Sleep(20 * time.Millisecond)
			if got := cleanups.Load(); got != 1 {
				t.Fatalf("cleanups after subsequent cancel got %d, want 1", got)
			}
		})
	})

	t.Run("concurrent_cancel_and_dispose_race", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			rootCtx, owner := rx.NewRootContext(context.Background())
			ctx, cancel := context.WithCancel(rootCtx)

			var cleanups atomic.Int32
			registerCleanup(ctx, func() {
				cleanups.Add(1)
			})

			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				cancel()
			}()
			go func() {
				defer wg.Done()
				owner.Dispose()
			}()
			wg.Wait()

			if got := cleanups.Load(); got != 1 {
				t.Fatalf("iter %d: cleanups got %d, want 1", i, got)
			}
		}
	})
}
