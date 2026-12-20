//go:build !js || !wasm

package rx_test

import (
	"context"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertNoUnitGoroutineLeaks(t *testing.T) {
	t.Helper()
	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		return
	}
	if n := prof.Count(); n > 0 {
		t.Fatalf("got %d leaked goroutines, want 0", n)
	}
}

func TestUnitMemoWriteGuardAllowsConcurrentGoroutine(t *testing.T) {
	if isProductionBuild {
		t.Skip("memo-write guard is a no-op under -tags production")
	}

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	src := rx.New(1)
	other := rx.New(0)
	entered := make(chan struct{})
	release := make(chan struct{})

	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		v := src.Get(tr)
		close(entered)
		<-release
		return v * 2
	})

	done := make(chan int, 1)
	go func() {
		done <- m.Peek()
	}()

	<-entered
	// Concurrent Signal.Set on an unrelated goroutine MUST NOT trigger RXMemoWrite
	// even though activeMemoCount > 0.
	other.Set(42)
	close(release)

	if got := <-done; got != 2 {
		t.Fatalf("got m.Peek() = %v, want 2", got)
	}
	if got := other.Peek(); got != 42 {
		t.Fatalf("got other.Peek() = %v, want 42", got)
	}
}

func TestUnitConcurrentSignalSetAndTrackedGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		sig := rx.New(0)
		var wg sync.WaitGroup
		const writers = 4
		const readers = 4
		const iters = 100

		for w := range writers {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 1; i <= iters; i++ {
					val := id*iters + i
					switch i % 3 {
					case 0:
						sig.Set(val)
					case 1:
						sig.Update(func(cur int) int { return cur + 1 })
					case 2:
						rx.Batch(ctx, func() {
							sig.Set(val)
							sig.Set(val + 1)
						})
					}
				}
			}(w)
		}

		for range readers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range iters {
					child := root.NewChild()
					var seen atomic.Int64
					rx.WatchSync(rx.WithOwner(ctx, child), func(tr *rx.Track) {
						seen.Store(int64(sig.Get(tr)))
					})
					_ = seen.Load()
					child.Dispose()
				}
			}()
		}

		wg.Wait()
		synctest.Wait()

		const final = 123456
		var converged atomic.Int64
		rx.WatchSync(ctx, func(tr *rx.Track) {
			converged.Store(int64(sig.Get(tr)))
		})
		sig.Set(final)
		if got := converged.Load(); got != final {
			t.Fatalf("got converged=%v, want %v", got, final)
		}
		assertNoUnitGoroutineLeaks(t)
	})
}

// unitMemoEvalHarness runs one Memo evaluation on a background goroutine that
// stays blocked inside the compute function until release is closed, so a test
// can pin the exact interleaving of waiters, disposal and completion. It must
// be created inside a synctest bubble: synctest.Wait then proves a waiter is
// parked on the in-flight evaluation instead of guessing with scheduling.
type unitMemoEvalHarness struct {
	root    *rx.Owner
	m       *rx.Memo[int]
	release chan struct{}
	evalEnd chan struct{}
}

func newUnitMemoEvalHarness(t *testing.T, panicFirst bool) *unitMemoEvalHarness {
	t.Helper()
	ctx, root := rx.NewRootContext(context.Background())
	h := &unitMemoEvalHarness{
		root:    root,
		release: make(chan struct{}),
		evalEnd: make(chan struct{}),
	}
	src := rx.New(5)
	entered := make(chan struct{})
	var calls atomic.Int32
	h.m = rx.NewMemo(ctx, func(tr *rx.Track) int {
		v := src.Get(tr)
		if calls.Add(1) == 1 {
			close(entered)
			<-h.release
			if panicFirst {
				panic("first eval boom")
			}
		}
		return v * 10
	})
	go func() {
		defer close(h.evalEnd)
		defer func() { _ = recover() }()
		_ = h.m.Peek()
	}()
	<-entered
	return h
}

// peekAsync starts a Peek on its own goroutine and waits (via synctest) until
// it is parked, or finished, before returning.
func (h *unitMemoEvalHarness) peekAsync() <-chan int {
	out := make(chan int, 1)
	go func() { out <- h.m.Peek() }()
	synctest.Wait()
	return out
}

func TestUnitConcurrentMemoEvalWaiterEdges(t *testing.T) {
	// Contract: a reader already parked on an in-flight evaluation is woken when
	// that evaluation ends and observes the freshly computed value, even if the
	// owner was disposed meanwhile. A reader arriving after disposal never
	// blocks and observes the cached value (zero if the memo never completed).
	t.Run("BlockedWaiterObservesFreshValueAfterOwnerDisposedMidEval", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newUnitMemoEvalHarness(t, false)
			waiter := h.peekAsync()
			select {
			case got := <-waiter:
				t.Fatalf("got waiter m.Peek() = %v before evaluation finished, want it blocked", got)
			default:
			}
			h.root.Dispose()
			close(h.release)
			<-h.evalEnd
			if got := <-waiter; got != 50 {
				t.Fatalf("got waiter m.Peek() = %v, want 50", got)
			}
		})
	})

	t.Run("ReaderArrivingAfterDisposeMidEvalDoesNotBlockAndSeesCachedZero", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newUnitMemoEvalHarness(t, false)
			h.root.Dispose()
			if got := <-h.peekAsync(); got != 0 {
				t.Fatalf("got late m.Peek() = %v, want cached zero value", got)
			}
			close(h.release)
			<-h.evalEnd
			if got := h.m.Peek(); got != 50 {
				t.Fatalf("got m.Peek() after eval = %v, want 50", got)
			}
		})
	})

	t.Run("ReaderArrivingAfterDisposedEvalFinishedSeesFreshValue", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newUnitMemoEvalHarness(t, false)
			h.root.Dispose()
			close(h.release)
			<-h.evalEnd
			if got := <-h.peekAsync(); got != 50 {
				t.Fatalf("got m.Peek() = %v, want 50", got)
			}
		})
	})

	t.Run("BlockedWaiterRecomputesWhenFirstEvaluatorPanics", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newUnitMemoEvalHarness(t, true)
			defer h.root.Dispose()
			waiter := h.peekAsync()
			close(h.release)
			<-h.evalEnd
			if got := <-waiter; got != 50 {
				t.Fatalf("got waiter m.Peek() = %v, want 50", got)
			}
		})
	})

	t.Run("ReaderArrivingAfterEvaluatorPanicRecomputes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newUnitMemoEvalHarness(t, true)
			defer h.root.Dispose()
			close(h.release)
			<-h.evalEnd
			if got := <-h.peekAsync(); got != 50 {
				t.Fatalf("got m.Peek() = %v, want 50", got)
			}
		})
	})
}

func TestUnitMicrotaskConcurrentDrainWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		entered := make(chan struct{})
		release := make(chan struct{})
		var done atomic.Bool

		rx.ScheduleMicrotask(ctx, func() {
			close(entered)
			<-release
			done.Store(true)
		})

		g1Done := make(chan struct{})
		go func() {
			rx.FlushMicrotasks(ctx)
			close(g1Done)
		}()

		synctest.Wait()
		<-entered

		g2Done := make(chan struct{})
		go func() {
			rx.FlushMicrotasks(ctx)
			if !done.Load() {
				t.Error("got done=false when second FlushMicrotasks returned, want true")
			}
			close(g2Done)
		}()

		synctest.Wait()
		close(release)
		<-g1Done
		<-g2Done
		assertNoUnitGoroutineLeaks(t)
	})
}

func TestUnitWithOwnerConcurrentAlloc(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				c := rx.WithOwner(ctx, root)
				if o, ok := rx.OwnerFromContext(c); !ok || o != root {
					t.Errorf("got OwnerFromContext = (%v, %v), want (%v, true)", o, ok, root)
				}
			}
		}()
	}
	wg.Wait()
}

func TestUnitMicrotaskDeterministicSynctest(t *testing.T) {
	t.Run("NilContextAndIsolation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctxA, rootA := rx.NewRootContext(context.Background())
			defer rootA.Dispose()
			ctxB, rootB := rx.NewRootContext(context.Background())
			defer rootB.Dispose()

			var ranA, ranNil atomic.Bool
			rx.ScheduleMicrotask(ctxA, func() { ranA.Store(true) })
			nilDone := make(chan struct{})
			rx.ScheduleMicrotask(nil, func() { ranNil.Store(true); close(nilDone) })

			// Flushing ctxB must NOT drain ctxA or nil runtime queue.
			rx.FlushMicrotasks(ctxB)
			if ranA.Load() || ranNil.Load() {
				t.Fatalf("got (ranA=%v, ranNil=%v), want (false, false)", ranA.Load(), ranNil.Load())
			}

			rx.FlushMicrotasks(ctxA)
			if !ranA.Load() || ranNil.Load() {
				t.Fatalf("got (ranA=%v, ranNil=%v), want (true, false)", ranA.Load(), ranNil.Load())
			}
			// A nil context has no Runtime to flush, so its private queue runs on the
			// automatic drain timer rather than on FlushMicrotasks(nil).
			<-nilDone
			if !ranNil.Load() {
				t.Fatal("got ranNil=false after the automatic drain, want true")
			}
		})
	})

	t.Run("CancelledMidQueueAndOwnerDisposedDuringDrain", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			parentCtx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			cancelMid, stopMid := context.WithCancel(parentCtx)
			var cancelMidRan, victimSecondRan atomic.Bool
			rx.ScheduleMicrotask(cancelMid, func() { cancelMidRan.Store(true) })
			stopMid()

			// Disposing child during drain skips later task owned by same child.
			victim := root.NewChild()
			victimCtx := rx.WithOwner(parentCtx, victim)
			rx.ScheduleMicrotask(victimCtx, func() { victim.Dispose() })
			rx.ScheduleMicrotask(victimCtx, func() { victimSecondRan.Store(true) })

			rx.FlushMicrotasks(parentCtx)
			if cancelMidRan.Load() || victimSecondRan.Load() {
				t.Fatalf("got (mid=%v, victim2=%v), want (false, false)",
					cancelMidRan.Load(), victimSecondRan.Load())
			}
		})
	})

	t.Run("PanicInMicrotaskLeavesRemainingQueuedForNextFlush", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			var secondRan atomic.Bool
			rx.ScheduleMicrotask(ctx, func() { panic("microtask boom") })
			rx.ScheduleMicrotask(ctx, func() { secondRan.Store(true) })

			func() {
				defer func() {
					if r := recover(); r == nil {
						t.Fatal("got panic nil, want microtask boom")
					}
				}()
				rx.FlushMicrotasks(ctx)
			}()

			rx.FlushMicrotasks(ctx)
			if !secondRan.Load() {
				t.Fatal("got secondRan=false after next FlushMicrotasks, want true")
			}
		})
	})
}
