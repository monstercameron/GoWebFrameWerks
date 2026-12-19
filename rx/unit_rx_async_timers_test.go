package rx_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitRxAsyncAfterFakeTime(t *testing.T) {
	t.Run("exact boundary and zero/negative duration", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var fired atomic.Int32
			_ = rx.After(ctx, 100*time.Millisecond, func() {
				fired.Add(1)
			})

			time.Sleep(99 * time.Millisecond)
			synctest.Wait()
			if got := fired.Load(); got != 0 {
				t.Fatalf("at 99ms fired got %d, want 0", got)
			}

			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			if got := fired.Load(); got != 1 {
				t.Fatalf("at 100ms fired got %d, want 1", got)
			}

			// Negative duration clamps to 0 and fires immediately on Wait.
			var negFired atomic.Int32
			_ = rx.After(ctx, -50*time.Millisecond, func() {
				negFired.Add(1)
			})
			synctest.Wait()
			if got := negFired.Load(); got != 1 {
				t.Fatalf("negative duration fired got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("ancestor owner dispose and wrapping ctx cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			mid := root.NewChild()
			leaf := mid.NewChild()
			leafCtx := rx.WithOwner(rootCtx, leaf)

			var fired atomic.Int32
			_ = rx.After(leafCtx, 50*time.Millisecond, func() {
				fired.Add(1)
			})
			// Disposing ancestor cancels leaf's timer.
			root.Dispose()
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			if got := fired.Load(); got != 0 {
				t.Fatalf("after ancestor dispose fired got %d, want 0", got)
			}

			// Wrapping cancellable ctx cancels After even when owner stays alive.
			rootCtx2, root2 := rx.NewRootContext(context.Background())
			t.Cleanup(root2.Dispose)
			wrapCtx, wrapCancel := context.WithCancel(rootCtx2)
			_ = rx.After(wrapCtx, 50*time.Millisecond, func() {
				fired.Add(1)
			})
			wrapCancel()
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			if got := fired.Load(); got != 0 {
				t.Fatalf("after wrapping ctx cancel fired got %d, want 0", got)
			}

			// Pre-cancelled ctx does not fire.
			_ = rx.After(wrapCtx, 10*time.Millisecond, func() {
				fired.Add(1)
			})
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			if got := fired.Load(); got != 0 {
				t.Fatalf("pre-cancelled ctx fired got %d, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("re-entrant cancel inside callback does not deadlock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var cancel func()
			var count atomic.Int32
			cancel = rx.After(ctx, 10*time.Millisecond, func() {
				count.Add(1)
				cancel()
				cancel()
			})
			time.Sleep(10 * time.Millisecond)
			synctest.Wait()
			if got := count.Load(); got != 1 {
				t.Fatalf("count got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncEveryFakeTime(t *testing.T) {
	t.Run("exact tick counts and cancel stops cleanly", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var ticks atomic.Int32
			cancel := rx.Every(ctx, 25*time.Millisecond, func() {
				ticks.Add(1)
			})

			time.Sleep(24 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 0 {
				t.Fatalf("at 24ms ticks got %d, want 0", got)
			}

			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 1 {
				t.Fatalf("at 25ms ticks got %d, want 1", got)
			}

			time.Sleep(50 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 3 {
				t.Fatalf("at 75ms ticks got %d, want 3", got)
			}

			cancel()
			cancel()
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 3 {
				t.Fatalf("after cancel ticks got %d, want 3", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("pre-cancelled ctx and ancestor dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cancelledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			var ticks atomic.Int32
			rx.Every(cancelledCtx, 10*time.Millisecond, func() {
				ticks.Add(1)
			})()
			time.Sleep(30 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 0 {
				t.Fatalf("pre-cancelled Every ticks got %d, want 0", got)
			}

			rootCtx, root := rx.NewRootContext(context.Background())
			child := root.NewChild()
			childCtx := rx.WithOwner(rootCtx, child)
			wrapCtx, wrapCancel := context.WithCancel(childCtx)
			t.Cleanup(wrapCancel)

			_ = rx.Every(wrapCtx, 20*time.Millisecond, func() {
				ticks.Add(1)
			})
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 1 {
				t.Fatalf("before dispose ticks got %d, want 1", got)
			}

			root.Dispose()
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			if got := ticks.Load(); got != 1 {
				t.Fatalf("after ancestor dispose ticks got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncDebouncerFakeTime(t *testing.T) {
	t.Run("exact boundary reset on rapid trigger", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var calls atomic.Int32
			deb := rx.NewDebouncer(ctx, 100*time.Millisecond, func() {
				calls.Add(1)
			})

			deb.Trigger()
			time.Sleep(99 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 0 || !deb.Pending() {
				t.Fatalf("at 99ms got (calls=%d, pending=%v), want (0, true)", got, deb.Pending())
			}

			// Re-trigger pushes deadline to 199ms.
			deb.Trigger()
			time.Sleep(99 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 0 || !deb.Pending() {
				t.Fatalf("at 198ms got (calls=%d, pending=%v), want (0, true)", got, deb.Pending())
			}

			time.Sleep(1 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 1 || deb.Pending() {
				t.Fatalf("at 199ms got (calls=%d, pending=%v), want (1, false)", got, deb.Pending())
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("negative delay fires on wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			deb := rx.NewDebouncer(context.Background(), -10*time.Millisecond, nil)
			deb.Trigger()
			if deb.Pending() {
				t.Fatal("nil-fn debouncer Pending got true, want false")
			}

			var calls atomic.Int32
			deb2 := rx.NewDebouncer(context.Background(), -10*time.Millisecond, func() {
				calls.Add(1)
			})
			deb2.Trigger()
			synctest.Wait()
			if got := calls.Load(); got != 1 {
				t.Fatalf("negative delay calls got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("pre-cancelled ctx and wrapping ctx cancel disable Trigger and Flush", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			preCtx, preCancel := context.WithCancel(context.Background())
			preCancel()
			preDeb := rx.NewDebouncer(preCtx, 10*time.Millisecond, func() { calls.Add(1) })
			preDeb.Trigger()
			if preDeb.Pending() || preDeb.Flush() {
				t.Fatal("pre-cancelled debouncer should not be pending or flush")
			}

			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			wrapCtx, wrapCancel := context.WithCancel(rootCtx)
			deb := rx.NewDebouncer(wrapCtx, 50*time.Millisecond, func() { calls.Add(1) })
			deb.Trigger()
			wrapCancel()
			if deb.Flush() {
				t.Fatal("Flush after wrapCancel got true, want false")
			}
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 0 {
				t.Fatalf("calls after wrapCancel got %d, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("re-entrant Trigger and Flush inside callback", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var calls atomic.Int32
			var flushInside bool
			var deb *rx.Debouncer
			deb = rx.NewDebouncer(ctx, 20*time.Millisecond, func() {
				n := calls.Add(1)
				if n == 1 {
					flushInside = deb.Flush()
					deb.Trigger()
				}
			})

			deb.Trigger()
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			if flushInside {
				t.Fatal("re-entrant Flush inside callback got true, want false")
			}
			if got := calls.Load(); got != 1 || !deb.Pending() {
				t.Fatalf("after first fire got (calls=%d, pending=%v), want (1, true)", got, deb.Pending())
			}

			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 2 || deb.Pending() {
				t.Fatalf("after re-triggered fire got (calls=%d, pending=%v), want (2, false)", got, deb.Pending())
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}
