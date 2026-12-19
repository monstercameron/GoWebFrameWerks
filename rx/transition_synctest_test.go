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

func TestTransitionSynctestTwoTransitionsBothApplyAndPreserveOrder(t *testing.T) {
	t.Run("independent controls in same scope both apply", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			query := rx.New("")
			sortOrder := rx.New("asc")

			var (
				mu    sync.Mutex
				order []string
			)
			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, "query")
				mu.Unlock()
				query.Set("bolt")
			})
			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, "sort")
				mu.Unlock()
				sortOrder.Set("desc")
			})

			synctest.Wait()

			if got := query.Peek(); got != "bolt" {
				t.Fatalf("query = %q, want %q", got, "bolt")
			}
			if got := sortOrder.Peek(); got != "desc" {
				t.Fatalf("sortOrder = %q, want %q", got, "desc")
			}
			mu.Lock()
			gotOrder := append([]string(nil), order...)
			mu.Unlock()
			if len(gotOrder) != 2 || gotOrder[0] != "query" || gotOrder[1] != "sort" {
				t.Fatalf("execution order = %v, want [query sort]", gotOrder)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false after transitions settle")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("queued callbacks run in call order inside one batch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			a := rx.New(0)
			b := rx.New(0)

			type snapshot struct{ a, b int }
			var (
				mu        sync.Mutex
				snapshots []snapshot
				order     []int
			)
			rx.WatchSync(ctx, func(tr *rx.Track) {
				mu.Lock()
				snapshots = append(snapshots, snapshot{a: a.Get(tr), b: b.Get(tr)})
				mu.Unlock()
			})

			// Hold the first flush open so subsequent transitions deterministically
			// queue together before the next flush starts.
			entered := make(chan struct{})
			release := make(chan struct{})
			rx.Transition(ctx, func() {
				close(entered)
				<-release
			})
			<-entered

			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, 1)
				mu.Unlock()
				a.Set(10)
			})
			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, 2)
				mu.Unlock()
				b.Set(20)
			})
			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, 3)
				mu.Unlock()
				a.Set(30)
			})

			close(release)
			synctest.Wait()

			mu.Lock()
			gotOrder := append([]int(nil), order...)
			gotSnaps := append([]snapshot(nil), snapshots...)
			mu.Unlock()

			if len(gotOrder) != 3 || gotOrder[0] != 1 || gotOrder[1] != 2 || gotOrder[2] != 3 {
				t.Fatalf("order = %v, want [1 2 3]", gotOrder)
			}
			// Initial read {0, 0} plus exactly ONE batched commit {30, 20}.
			if len(gotSnaps) != 2 || gotSnaps[0] != (snapshot{0, 0}) || gotSnaps[1] != (snapshot{30, 20}) {
				t.Fatalf("batch snapshots = %v, want [{0 0} {30 20}]", gotSnaps)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false after batch completes")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("re-entrant transition runs once in order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var (
				count1, count2 atomic.Int32
				mu             sync.Mutex
				order          []int
			)
			rx.Transition(ctx, func() {
				count1.Add(1)
				mu.Lock()
				order = append(order, 1)
				mu.Unlock()
				rx.Transition(ctx, func() {
					count2.Add(1)
					mu.Lock()
					order = append(order, 2)
					mu.Unlock()
				})
			})

			synctest.Wait()

			if got := count1.Load(); got != 1 {
				t.Fatalf("count1 = %d, want 1", got)
			}
			if got := count2.Load(); got != 1 {
				t.Fatalf("count2 = %d, want 1", got)
			}
			mu.Lock()
			gotOrder := append([]int(nil), order...)
			mu.Unlock()
			if len(gotOrder) != 2 || gotOrder[0] != 1 || gotOrder[1] != 2 {
				t.Fatalf("order = %v, want [1 2]", gotOrder)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})
}

func TestTransitionSynctestDisposedScopeRunsNeither(t *testing.T) {
	t.Run("root owner disposed while two transitions queued", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())

			entered := make(chan struct{})
			release := make(chan struct{})
			rx.Transition(ctx, func() {
				close(entered)
				<-release
			})
			<-entered

			var ran1, ran2 atomic.Bool
			rx.Transition(ctx, func() { ran1.Store(true) })
			rx.Transition(ctx, func() { ran2.Store(true) })

			owner.Dispose()
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false immediately after Dispose")
			}

			close(release)
			synctest.Wait()

			if ran1.Load() || ran2.Load() {
				t.Fatalf("queued callbacks ran after dispose: ran1=%v ran2=%v, want false, false", ran1.Load(), ran2.Load())
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("child owner disposed skips child callbacks but runs root callback", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, rootOwner := rx.NewRootContext(context.Background())
			defer rootOwner.Dispose()

			childOwner := rootOwner.NewChild()
			childCtx := rx.WithOwner(rootCtx, childOwner)

			entered := make(chan struct{})
			release := make(chan struct{})
			rx.Transition(rootCtx, func() {
				close(entered)
				<-release
			})
			<-entered

			var child1, child2, rootRan atomic.Bool
			rx.Transition(childCtx, func() { child1.Store(true) })
			rx.Transition(childCtx, func() { child2.Store(true) })
			rx.Transition(rootCtx, func() { rootRan.Store(true) })

			childOwner.Dispose()
			close(release)
			synctest.Wait()

			if child1.Load() || child2.Load() {
				t.Fatalf("disposed child transitions ran: child1=%v child2=%v, want false, false", child1.Load(), child2.Load())
			}
			if !rootRan.Load() {
				t.Fatalf("rootRan = false, want true")
			}
			if rx.TransitionPending(rootCtx)(rx.Untracked()) {
				t.Fatalf("IsPending(rootCtx) = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("already disposed owner runs neither", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			owner.Dispose()

			var ran1, ran2 atomic.Bool
			rx.Transition(ctx, func() { ran1.Store(true) })
			rx.Transition(ctx, func() { ran2.Store(true) })
			synctest.Wait()

			if ran1.Load() || ran2.Load() {
				t.Fatalf("disposed scope ran callbacks: ran1=%v ran2=%v, want false, false", ran1.Load(), ran2.Load())
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("cancelled WithTransitions context runs neither", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			baseCtx, cancel := context.WithCancel(context.Background())
			ctx := rx.WithTransitions(baseCtx)

			entered := make(chan struct{})
			release := make(chan struct{})
			rx.Transition(ctx, func() {
				close(entered)
				<-release
			})
			<-entered

			var ran1, ran2 atomic.Bool
			rx.Transition(ctx, func() { ran1.Store(true) })
			rx.Transition(ctx, func() { ran2.Store(true) })

			cancel()
			synctest.Wait()
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false after context cancel")
			}

			close(release)
			synctest.Wait()

			if ran1.Load() || ran2.Load() {
				t.Fatalf("cancelled scope ran callbacks: ran1=%v ran2=%v, want false, false", ran1.Load(), ran2.Load())
			}
		})
		assertNoGoroutineLeaks(t)
	})
}

func TestTransitionSynctestCancellableSupersession(t *testing.T) {
	t.Run("in-flight cancellable sees stale when superseded", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			t1Entered := make(chan struct{})
			t1Release := make(chan struct{})
			var t1SawStale, t2SawStale atomic.Bool
			result := rx.New(0)

			rx.TransitionCancellable(ctx, func(stale func() bool) {
				close(t1Entered)
				<-t1Release
				if stale() {
					t1SawStale.Store(true)
					return
				}
				result.Set(1)
			})
			<-t1Entered

			rx.TransitionCancellable(ctx, func(stale func() bool) {
				t2SawStale.Store(stale())
				result.Set(2)
			})
			close(t1Release)
			synctest.Wait()

			if !t1SawStale.Load() {
				t.Fatalf("t1SawStale = false, want true")
			}
			if t2SawStale.Load() {
				t.Fatalf("t2SawStale = true, want false")
			}
			if got := result.Peek(); got != 2 {
				t.Fatalf("result = %d, want 2", got)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("queued cancellable skipped without dropping plain Transition", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			entered := make(chan struct{})
			release := make(chan struct{})
			rx.Transition(ctx, func() {
				close(entered)
				<-release
			})
			<-entered

			var (
				t1Ran      atomic.Bool
				t2SawStale atomic.Bool
				mu         sync.Mutex
				order      []string
			)
			rx.TransitionCancellable(ctx, func(_ func() bool) {
				t1Ran.Store(true)
				mu.Lock()
				order = append(order, "c1")
				mu.Unlock()
			})
			rx.Transition(ctx, func() {
				mu.Lock()
				order = append(order, "plain")
				mu.Unlock()
			})
			rx.TransitionCancellable(ctx, func(stale func() bool) {
				t2SawStale.Store(stale())
				mu.Lock()
				order = append(order, "c2")
				mu.Unlock()
			})

			close(release)
			synctest.Wait()

			if t1Ran.Load() {
				t.Fatalf("superseded queued TransitionCancellable ran, want skipped")
			}
			if t2SawStale.Load() {
				t.Fatalf("latest TransitionCancellable saw stale = true, want false")
			}
			mu.Lock()
			gotOrder := append([]string(nil), order...)
			mu.Unlock()
			if len(gotOrder) != 2 || gotOrder[0] != "plain" || gotOrder[1] != "c2" {
				t.Fatalf("order = %v, want [plain c2]", gotOrder)
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("plain Transition does not supersede TransitionCancellable", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			t1Entered := make(chan struct{})
			t1Release := make(chan struct{})
			var t1SawStale, t1Applied, plainApplied atomic.Bool

			rx.TransitionCancellable(ctx, func(stale func() bool) {
				close(t1Entered)
				<-t1Release
				if stale() {
					t1SawStale.Store(true)
					return
				}
				t1Applied.Store(true)
			})
			<-t1Entered

			rx.Transition(ctx, func() {
				plainApplied.Store(true)
			})
			close(t1Release)
			synctest.Wait()

			if t1SawStale.Load() {
				t.Fatalf("t1SawStale = true, want false when followed by plain Transition")
			}
			if !t1Applied.Load() || !plainApplied.Load() {
				t.Fatalf("applied = (%v, %v), want (true, true)", t1Applied.Load(), plainApplied.Load())
			}
		})
		assertNoGoroutineLeaks(t)
	})
}

func TestTransitionSynctestIsPendingTogglesOnceForBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		pending := rx.TransitionPending(ctx)
		var (
			mu          sync.Mutex
			pendingHist []bool
			order       []int
			allPending  = true
		)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			mu.Lock()
			pendingHist = append(pendingHist, pending(tr))
			mu.Unlock()
		})

		entered := make(chan struct{})
		release := make(chan struct{})
		rx.Transition(ctx, func() {
			close(entered)
			<-release
		})
		<-entered

		for i := 1; i <= 5; i++ {
			idx := i
			rx.Transition(ctx, func() {
				mu.Lock()
				if !pending(rx.Untracked()) {
					allPending = false
				}
				order = append(order, idx)
				mu.Unlock()
				if idx == 3 {
					rx.Transition(ctx, func() {
						mu.Lock()
						if !pending(rx.Untracked()) {
							allPending = false
						}
						order = append(order, 6)
						mu.Unlock()
					})
				}
			})
		}

		close(release)
		synctest.Wait()

		mu.Lock()
		gotHist := append([]bool(nil), pendingHist...)
		gotOrder := append([]int(nil), order...)
		gotAllPending := allPending
		mu.Unlock()

		wantHist := []bool{false, true, false}
		if len(gotHist) != len(wantHist) || gotHist[0] != wantHist[0] || gotHist[1] != wantHist[1] || gotHist[2] != wantHist[2] {
			t.Fatalf("IsPending history = %v, want %v", gotHist, wantHist)
		}
		if !gotAllPending {
			t.Fatalf("IsPending became false before the last queued callback finished")
		}
		wantOrder := []int{1, 2, 3, 4, 5, 6}
		if len(gotOrder) != len(wantOrder) {
			t.Fatalf("order = %v, want %v", gotOrder, wantOrder)
		}
		for i := range wantOrder {
			if gotOrder[i] != wantOrder[i] {
				t.Fatalf("order = %v, want %v", gotOrder, wantOrder)
			}
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestTransitionSynctestNestedWithTransitionsIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		defer rootOwner.Dispose()

		childOwner := rootOwner.NewChild()
		childCtx := rx.WithTransitions(rx.WithOwner(rootCtx, childOwner))

		grandOwner := childOwner.NewChild()
		grandCtx := rx.WithTransitions(rx.WithOwner(childCtx, grandOwner))

		childEntered := make(chan struct{})
		childRelease := make(chan struct{})
		rx.Transition(childCtx, func() {
			close(childEntered)
			<-childRelease
		})
		<-childEntered

		if !rx.TransitionPending(childCtx)(rx.Untracked()) {
			t.Fatalf("IsPending(childCtx) = false, want true")
		}
		if rx.TransitionPending(rootCtx)(rx.Untracked()) {
			t.Fatalf("IsPending(rootCtx) = true, want false")
		}
		if rx.TransitionPending(grandCtx)(rx.Untracked()) {
			t.Fatalf("IsPending(grandCtx) = true, want false")
		}

		// Root and grandchild scopes flush independently while child is blocked.
		var rootRan, grandRan atomic.Bool
		rx.Transition(rootCtx, func() { rootRan.Store(true) })
		rx.Transition(grandCtx, func() { grandRan.Store(true) })
		synctest.Wait()

		if !rootRan.Load() || !grandRan.Load() {
			t.Fatalf("rootRan=%v grandRan=%v, want true, true", rootRan.Load(), grandRan.Load())
		}
		if !rx.TransitionPending(childCtx)(rx.Untracked()) {
			t.Fatalf("IsPending(childCtx) = false, want true while blocked")
		}
		if rx.TransitionPending(rootCtx)(rx.Untracked()) || rx.TransitionPending(grandCtx)(rx.Untracked()) {
			t.Fatalf("unexpected pending on root/grandchild: root=%v grand=%v",
				rx.TransitionPending(rootCtx)(rx.Untracked()), rx.TransitionPending(grandCtx)(rx.Untracked()))
		}

		// TransitionCancellable in root does not affect child and vice versa.
		rootEntered := make(chan struct{})
		rootRelease := make(chan struct{})
		var rootSawStale atomic.Bool
		rx.TransitionCancellable(rootCtx, func(stale func() bool) {
			close(rootEntered)
			<-rootRelease
			rootSawStale.Store(stale())
		})
		<-rootEntered

		var childQueuedRan atomic.Bool
		rx.TransitionCancellable(childCtx, func(_ func() bool) {
			childQueuedRan.Store(true)
		})

		close(rootRelease)
		synctest.Wait()
		if rootSawStale.Load() {
			t.Fatalf("root TransitionCancellable marked stale by child scope")
		}

		// Disposing childOwner cancels child's queued work without affecting root.
		childOwner.Dispose()
		close(childRelease)
		synctest.Wait()

		if childQueuedRan.Load() {
			t.Fatalf("childQueuedRan = true, want false after childOwner.Dispose()")
		}
		if rx.TransitionPending(childCtx)(rx.Untracked()) {
			t.Fatalf("IsPending(childCtx) = true, want false after dispose")
		}

		var rootAfterChildDispose atomic.Bool
		rx.Transition(rootCtx, func() { rootAfterChildDispose.Store(true) })
		synctest.Wait()
		if !rootAfterChildDispose.Load() {
			t.Fatalf("rootAfterChildDispose = false, want true")
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestDeferredSynctestFinalValueAndPendingLifecycle(t *testing.T) {
	t.Run("update during in-flight commit is never dropped or overwritten", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			src := rx.New(0)
			def := rx.Deferred(ctx, src.Get)

			var triggered atomic.Bool
			rx.WatchSync(ctx, func(tr *rx.Track) {
				if def(tr) == 1 && triggered.CompareAndSwap(false, true) {
					// Trigger a newer source value while commit(1) is actively applying.
					src.Set(2)
				}
			})

			src.Set(1)
			synctest.Wait()

			if got := def(rx.Untracked()); got != 2 {
				t.Fatalf("def = %d, want 2", got)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("DeferredEqual does not drop revert during in-flight commit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			src := rx.New(1)
			def := rx.DeferredEqual(ctx, src.Get, func(a, b int) bool { return a == b })

			var reverted atomic.Bool
			rx.WatchSync(ctx, func(tr *rx.Track) {
				if def(tr) == 2 && reverted.CompareAndSwap(false, true) {
					src.Set(1)
				}
			})

			src.Set(2)
			synctest.Wait()

			if got := def(rx.Untracked()); got != 1 {
				t.Fatalf("def = %d, want 1", got)
			}
			if rx.TransitionPending(ctx)(rx.Untracked()) {
				t.Fatalf("IsPending = true, want false")
			}
		})
		assertNoGoroutineLeaks(t)
	})

	t.Run("child Deferred disposal releases root IsPending without leak", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, rootOwner := rx.NewRootContext(context.Background())
			defer rootOwner.Dispose()

			childOwner := rootOwner.NewChild()
			childCtx := rx.WithOwner(rootCtx, childOwner)

			src := rx.New("init")
			def := rx.Deferred(childCtx, src.Get, rx.DeferredOptions{MaxDelay: 50 * time.Millisecond})

			src.Set("pending")
			if !rx.TransitionPending(rootCtx)(rx.Untracked()) {
				t.Fatalf("IsPending(rootCtx) = false, want true while child Deferred is pending")
			}

			childOwner.Dispose()
			synctest.Wait()

			if rx.TransitionPending(rootCtx)(rx.Untracked()) {
				t.Fatalf("IsPending(rootCtx) = true, want false after child Deferred disposal")
			}
			if got := def(rx.Untracked()); got != "init" {
				t.Fatalf("def = %q, want %q after disposal", got, "init")
			}
		})
		assertNoGoroutineLeaks(t)
	})
}

func TestTransitionSynctestFallbackAndGuards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Nil and zero-value TransitionController guards.
		var nilTC *rx.TransitionController
		nilTC.Transition(func() { t.Error("nil TransitionController ran callback") })
		nilTC.TransitionCancellable(func(_ func() bool) { t.Error("nil TransitionController ran cancellable callback") })
		if nilTC.IsPending(rx.Untracked()) {
			t.Fatalf("nilTC.IsPending() = true, want false")
		}

		var zeroTC rx.TransitionController
		if zeroTC.IsPending(rx.Untracked()) {
			t.Fatalf("zeroTC.IsPending() = true, want false")
		}
		var zeroRan atomic.Bool
		zeroTC.Transition(func() { zeroRan.Store(true) })
		synctest.Wait()
		if !zeroRan.Load() {
			t.Fatalf("zeroTC.Transition ran = false, want true")
		}

		// Nil fn is a safe no-op.
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		rx.Transition(ctx, nil)
		rx.TransitionCancellable(ctx, nil)
		if rx.TransitionPending(ctx)(rx.Untracked()) {
			t.Fatalf("IsPending = true after nil callbacks, want false")
		}

		// Context without Owner or WithTransitions runs both transitions unless cancelled.
		var count atomic.Int32
		rx.Transition(context.Background(), func() { count.Add(1) })
		rx.Transition(context.Background(), func() { count.Add(1) })
		synctest.Wait()
		if got := count.Load(); got != 2 {
			t.Fatalf("fallback transition count = %d, want 2", got)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		var ranCanceled atomic.Bool
		rx.Transition(canceledCtx, func() { ranCanceled.Store(true) })
		rx.TransitionCancellable(canceledCtx, func(_ func() bool) { ranCanceled.Store(true) })
		synctest.Wait()
		if ranCanceled.Load() {
			t.Fatalf("cancelled context without owner ran callback")
		}
	})
	assertNoGoroutineLeaks(t)
}
