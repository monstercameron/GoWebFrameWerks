package rx_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestAfterFiresAndCancelsOnDisposeOrContext(t *testing.T) {
	t.Run("fires once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			fired := make(chan struct{}, 2)
			var count atomic.Int32
			cancel := rx.After(ctx, 15*time.Millisecond, func() {
				count.Add(1)
				fired <- struct{}{}
			})
			// Safe to call cancel after firing too.
			defer func() {
				cancel()
				cancel()
			}()

			select {
			case <-fired:
			case <-time.After(2 * time.Second):
				t.Fatal("After callback did not fire")
			}
			if got := count.Load(); got != 1 {
				t.Fatalf("After fired %d times, want 1", got)
			}
		})
	})

	t.Run("owner dispose before firing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var ran atomic.Bool
			_ = rx.After(ctx, 30*time.Millisecond, func() {
				ran.Store(true)
			})
			owner.Dispose()
			time.Sleep(60 * time.Millisecond)
			if ran.Load() {
				t.Fatal("After callback ran after Owner.Dispose()")
			}
		})
	})

	t.Run("context cancel without owner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancelCtx := context.WithCancel(context.Background())
			var ran atomic.Bool
			cancel := rx.After(ctx, 30*time.Millisecond, func() {
				ran.Store(true)
			})
			cancelCtx()
			time.Sleep(60 * time.Millisecond)
			cancel()
			cancel()
			if ran.Load() {
				t.Fatal("After callback ran after ctx cancel")
			}
		})
	})

	t.Run("manual cancel and nil/disposed guards", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Nil fn & nil ctx are safe.
			c0 := rx.After(nil, 10*time.Millisecond, nil)
			c0()
			c0()

			// Already-disposed owner does not schedule.
			ctx, owner := rx.NewRootContext(context.Background())
			owner.Dispose()
			var ran atomic.Bool
			c1 := rx.After(ctx, 5*time.Millisecond, func() { ran.Store(true) })
			c1()

			// Manual cancel before firing prevents callback.
			ctx2, owner2 := rx.NewRootContext(context.Background())
			defer owner2.Dispose()
			c2 := rx.After(ctx2, 30*time.Millisecond, func() { ran.Store(true) })
			c2()
			c2()

			time.Sleep(50 * time.Millisecond)
			if ran.Load() {
				t.Fatal("cancelled/disposed After callback ran")
			}
		})
	})
}

func TestEveryTicksAndStopsCleanlyOnDispose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		var ticks atomic.Int32
		reached := make(chan struct{})
		var once sync.Once
		cancel := rx.Every(ctx, 10*time.Millisecond, func() {
			if ticks.Add(1) >= 3 {
				once.Do(func() { close(reached) })
			}
		})

		select {
		case <-reached:
		case <-time.After(2 * time.Second):
			t.Fatalf("Every did not tick 3 times (got %d)", ticks.Load())
		}

		owner.Dispose()
		cancel()
		cancel()

		afterDispose := ticks.Load()
		time.Sleep(45 * time.Millisecond)
		if got := ticks.Load(); got != afterDispose {
			t.Fatalf("Every continued ticking after Owner.Dispose(): before=%d after=%d", afterDispose, got)
		}

		// The bubble only returns once every goroutine in it has exited, so a
		// leaked Every goroutine would hang here instead of passing silently.
		synctest.Wait()
	})
}

func TestEveryContextCancelSelfCancelAndGuards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Invalid duration / nil fn guards.
		rx.Every(context.Background(), 0, func() { t.Error("should not run for d=0") })()
		rx.Every(context.Background(), -time.Millisecond, func() { t.Error("should not run for d<0") })()
		rx.Every(nil, 10*time.Millisecond, nil)()

		// Self-cancel inside callback must not deadlock and must stop ticking.
		ctx, cancelCtx := context.WithCancel(context.Background())
		defer cancelCtx()

		var count atomic.Int32
		done := make(chan struct{})
		ready := make(chan struct{})
		var stop func()
		stop = rx.Every(ctx, 10*time.Millisecond, func() {
			<-ready
			if count.Add(1) == 2 {
				stop()
				close(done)
			}
		})
		close(ready)

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("self-cancelling Every did not finish")
		}
		time.Sleep(35 * time.Millisecond)
		if got := count.Load(); got != 2 {
			t.Fatalf("self-cancelling Every count=%d, want 2", got)
		}

		// Context cancellation without an Owner stops cleanly.
		ctx2, cancelCtx2 := context.WithCancel(context.Background())
		var count2 atomic.Int32
		ticked := make(chan struct{})
		var once sync.Once
		_ = rx.Every(ctx2, 10*time.Millisecond, func() {
			count2.Add(1)
			once.Do(func() { close(ticked) })
		})
		select {
		case <-ticked:
		case <-time.After(2 * time.Second):
			t.Fatal("Every without owner did not tick")
		}
		cancelCtx2()
		time.Sleep(25 * time.Millisecond)
		frozen := count2.Load()
		time.Sleep(35 * time.Millisecond)
		if got := count2.Load(); got != frozen {
			t.Fatalf("Every kept ticking after ctx cancel: frozen=%d got=%d", frozen, got)
		}
	})
}

func TestDebouncerCoalesceFlushCancelAndDispose(t *testing.T) {
	t.Run("rapid trigger coalesces", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var calls atomic.Int32
			fired := make(chan struct{}, 4)
			deb := rx.NewDebouncer(ctx, 35*time.Millisecond, func() {
				calls.Add(1)
				fired <- struct{}{}
			})

			if deb.Pending() {
				t.Fatal("expected Pending()=false initially")
			}
			for i := 0; i < 6; i++ {
				deb.Trigger()
				if !deb.Pending() {
					t.Fatal("expected Pending()=true right after Trigger")
				}
				time.Sleep(8 * time.Millisecond)
			}
			if calls.Load() != 0 {
				t.Fatalf("debouncer fired early during rapid triggers: calls=%d", calls.Load())
			}

			select {
			case <-fired:
			case <-time.After(2 * time.Second):
				t.Fatal("debouncer did not fire after quiet window")
			}
			time.Sleep(50 * time.Millisecond)
			if got := calls.Load(); got != 1 {
				t.Fatalf("debouncer calls=%d, want 1", got)
			}
			if deb.Pending() {
				t.Fatal("expected Pending()=false after firing")
			}
		})
	})

	t.Run("flush runs synchronously once and clears pending", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var calls atomic.Int32
			var pendingDuringCallback bool
			var deb *rx.Debouncer
			deb = rx.NewDebouncer(ctx, 80*time.Millisecond, func() {
				pendingDuringCallback = deb.Pending()
				calls.Add(1)
			})

			if deb.Flush() {
				t.Fatal("Flush returned true when nothing was pending")
			}

			deb.Trigger()
			if !deb.Pending() {
				t.Fatal("expected Pending()=true after Trigger")
			}
			if !deb.Flush() {
				t.Fatal("Flush returned false when trigger was pending")
			}
			if calls.Load() != 1 {
				t.Fatalf("Flush calls=%d, want 1", calls.Load())
			}
			if pendingDuringCallback {
				t.Fatal("expected Pending()=false inside Flush callback")
			}
			if deb.Pending() {
				t.Fatal("expected Pending()=false after Flush")
			}
			if deb.Flush() {
				t.Fatal("second Flush returned true")
			}

			// Original timer must not fire after Flush.
			time.Sleep(110 * time.Millisecond)
			if got := calls.Load(); got != 1 {
				t.Fatalf("timer fired again after Flush: calls=%d, want 1", got)
			}
		})
	})

	t.Run("cancel suppresses current trigger but stays reusable", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var calls atomic.Int32
			fired := make(chan struct{}, 2)
			deb := rx.NewDebouncer(ctx, 25*time.Millisecond, func() {
				calls.Add(1)
				fired <- struct{}{}
			})

			deb.Trigger()
			deb.Cancel()
			if deb.Pending() {
				t.Fatal("expected Pending()=false after Cancel")
			}
			time.Sleep(45 * time.Millisecond)
			if calls.Load() != 0 {
				t.Fatalf("cancelled debouncer fired: calls=%d", calls.Load())
			}

			// Reusable after Cancel.
			deb.Trigger()
			select {
			case <-fired:
			case <-time.After(2 * time.Second):
				t.Fatal("debouncer did not fire on second Trigger after Cancel")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("calls=%d, want 1", got)
			}
		})
	})

	t.Run("owner dispose cancels pending and disables future triggers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var calls atomic.Int32
			deb := rx.NewDebouncer(ctx, 25*time.Millisecond, func() {
				calls.Add(1)
			})

			deb.Trigger()
			owner.Dispose()
			if deb.Pending() {
				t.Fatal("expected Pending()=false after Owner.Dispose()")
			}
			deb.Trigger()
			if deb.Pending() {
				t.Fatal("Trigger after dispose should be a no-op")
			}
			if deb.Flush() {
				t.Fatal("Flush after dispose should return false")
			}
			time.Sleep(50 * time.Millisecond)
			if got := calls.Load(); got != 0 {
				t.Fatalf("disposed debouncer fired: calls=%d", got)
			}
		})
	})

	t.Run("nil safety", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var nilDeb *rx.Debouncer
			nilDeb.Trigger()
			nilDeb.Cancel()
			if nilDeb.Flush() || nilDeb.Pending() {
				t.Fatal("nil Debouncer returned true")
			}

			deb := rx.NewDebouncer(nil, 10*time.Millisecond, nil)
			deb.Trigger()
			if deb.Pending() || deb.Flush() {
				t.Fatal("nil-fn Debouncer should not be pending or flush")
			}
			deb.Cancel()
		})
	})
}

func TestTimersConcurrentSafety(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		var debCalls atomic.Int64
		deb := rx.NewDebouncer(ctx, 5*time.Millisecond, func() {
			debCalls.Add(1)
		})

		var afterCalls atomic.Int64
		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 0; i < 30; i++ {
					switch (id + i) % 4 {
					case 0:
						deb.Trigger()
					case 1:
						_ = deb.Pending()
					case 2:
						deb.Flush()
					case 3:
						deb.Cancel()
					}
					c := rx.After(ctx, 2*time.Millisecond, func() {
						afterCalls.Add(1)
					})
					if i%2 == 0 {
						c()
					}
				}
			}(g)
		}

		time.Sleep(15 * time.Millisecond)
		owner.Dispose()
		wg.Wait()

		// After disposal + wg completion, timers must be quiescent.
		time.Sleep(30 * time.Millisecond)
		frozenDeb := debCalls.Load()
		frozenAfter := afterCalls.Load()
		time.Sleep(30 * time.Millisecond)
		if debCalls.Load() != frozenDeb || afterCalls.Load() != frozenAfter {
			t.Fatalf("callbacks continued firing after Owner.Dispose(): deb=%d->%d after=%d->%d",
				frozenDeb, debCalls.Load(), frozenAfter, afterCalls.Load())
		}
	})
}
