package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestTransitionAndIsPendingLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		urgent := rx.New("a")
		low := rx.New("a")
		pending := rx.TransitionPending(ctx)

		var (
			mu          sync.Mutex
			pendingHist []bool
		)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			mu.Lock()
			pendingHist = append(pendingHist, pending(tr))
			mu.Unlock()
		})

		if pending(rx.Untracked()) {
			t.Fatalf("expected IsPending false initially")
		}

		started := make(chan struct{})
		release := make(chan struct{})

		rx.Transition(ctx, func() {
			close(started)
			<-release
			low.Set("final")
		})

		// Urgent update commits synchronously while transition is queued/pending.
		urgent.Set("b")
		if got := urgent.Peek(); got != "b" {
			t.Fatalf("urgent = %q, want %q", got, "b")
		}
		if !pending(rx.Untracked()) {
			t.Fatalf("expected IsPending true immediately after Transition")
		}

		<-started

		if got := low.Peek(); got != "a" {
			t.Fatalf("low updated too early: got %q, want %q", got, "a")
		}
		close(release)
		synctest.Wait()

		if pending(rx.Untracked()) || low.Peek() != "final" {
			t.Fatalf("after completion: pending=%v low=%q, want false, %q", pending(rx.Untracked()), low.Peek(), "final")
		}

		mu.Lock()
		defer mu.Unlock()
		if len(pendingHist) < 3 || pendingHist[0] || !pendingHist[1] || pendingHist[len(pendingHist)-1] {
			t.Fatalf("unexpected IsPending history: %v", pendingHist)
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestTransitionCancellableSupersedesStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		t1Entered := make(chan struct{})
		t1Release := make(chan struct{})
		t1Aborted := make(chan struct{})
		t2Done := make(chan struct{})
		var t1SawStale atomic.Bool
		var t2SawStale atomic.Bool
		result := rx.New(0)

		rx.TransitionCancellable(ctx, func(stale func() bool) {
			close(t1Entered)
			<-t1Release
			if stale() {
				t1SawStale.Store(true)
				close(t1Aborted)
				return
			}
			result.Set(1)
		})

		<-t1Entered

		// Start a second transition while the first is in flight.
		rx.TransitionCancellable(ctx, func(stale func() bool) {
			t2SawStale.Store(stale())
			result.Set(2)
			close(t2Done)
		})
		close(t1Release)

		<-t1Aborted
		<-t2Done
		synctest.Wait()

		if !t1SawStale.Load() {
			t.Fatalf("expected t1 stale() == true")
		}
		if t2SawStale.Load() {
			t.Fatalf("expected t2 stale() == false")
		}
		if got := result.Peek(); got != 2 {
			t.Fatalf("result = %d, want 2", got)
		}
		if rx.TransitionPending(ctx)(rx.Untracked()) {
			t.Fatalf("IsPending = true, want false after superseding transition")
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestWithTransitionsIsolationAndDisposal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		defer rootOwner.Dispose()

		childOwner := rootOwner.NewChild()
		childCtx := rx.WithTransitions(rx.WithOwner(rootCtx, childOwner))

		gate := make(chan struct{})
		entered := make(chan struct{})
		rx.Transition(childCtx, func() {
			close(entered)
			<-gate
		})

		if !rx.TransitionPending(childCtx)(rx.Untracked()) {
			t.Fatalf("expected child IsPending true")
		}
		if rx.TransitionPending(rootCtx)(rx.Untracked()) {
			t.Fatalf("expected root IsPending false when child has isolated WithTransitions")
		}

		<-entered

		childOwner.Dispose()
		if rx.TransitionPending(childCtx)(rx.Untracked()) {
			t.Fatalf("expected child IsPending false after child disposal")
		}
		close(gate)
		synctest.Wait()
	})
	assertNoGoroutineLeaks(t)
}

func TestTransitionQueuedCancelledOnDispose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		entered := make(chan struct{})
		release := make(chan struct{})
		rx.Transition(ctx, func() {
			close(entered)
			<-release
		})
		<-entered

		var ran atomic.Bool
		rx.Transition(ctx, func() {
			ran.Store(true)
		})
		owner.Dispose()
		if rx.TransitionPending(ctx)(rx.Untracked()) {
			t.Fatalf("IsPending = true, want false after dispose")
		}

		close(release)
		synctest.Wait()

		if ran.Load() {
			t.Fatalf("ran = true, want false after Owner.Dispose()")
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestDeferredCoalescesRapidUpdates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		src := rx.New("init")
		def := rx.Deferred(ctx, src.Get, rx.DeferredOptions{MaxDelay: 25 * time.Millisecond})

		if got := def(rx.Untracked()); got != "init" {
			t.Fatalf("initial deferred = %q, want %q", got, "init")
		}

		var (
			mu   sync.Mutex
			seen []string
		)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			mu.Lock()
			seen = append(seen, def(tr))
			mu.Unlock()
		})

		rx.Batch(ctx, func() {
			for _, v := range []string{"a", "ab", "abc", "abcd", "abcde"} {
				src.Set(v)
			}
		})

		// Still trailing behind urgent source immediately after synchronous writes.
		if got := def(rx.Untracked()); got != "init" {
			t.Fatalf("deferred updated synchronously to %q, want %q", got, "init")
		}

		<-time.After(25 * time.Millisecond)
		synctest.Wait()

		if got := def(rx.Untracked()); got != "abcde" {
			t.Fatalf("deferred = %q, want %q", got, "abcde")
		}
		if rx.TransitionPending(ctx)(rx.Untracked()) {
			t.Fatalf("IsPending = true, want false after deferred settles")
		}

		mu.Lock()
		defer mu.Unlock()
		if len(seen) != 2 || seen[0] != "init" || seen[1] != "abcde" {
			t.Fatalf("expected coalesced [init abcde], got %v", seen)
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestDeferredMaxDelayAndDisposal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		src := rx.New(0)
		def := rx.Deferred(ctx, src.Get, rx.DeferredOptions{MaxDelay: 25 * time.Millisecond})

		src.Set(1)
		src.Set(2)
		src.Set(3)

		<-time.After(5 * time.Millisecond)
		synctest.Wait()
		if got := def(rx.Untracked()); got != 0 {
			t.Fatalf("deferred with MaxDelay updated too early: got %d, want 0", got)
		}

		<-time.After(20 * time.Millisecond)
		synctest.Wait()
		if got := def(rx.Untracked()); got != 3 {
			t.Fatalf("deferred with MaxDelay = %d, want 3", got)
		}

		// Verify cleanup on disposal stops pending update.
		src.Set(99)
		owner.Dispose()
		<-time.After(40 * time.Millisecond)
		synctest.Wait()
		if got := def(rx.Untracked()); got != 3 {
			t.Fatalf("deferred updated after Owner.Dispose(): got %d, want 3", got)
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestDeferredNotDroppedByUnrelatedTransition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		query := rx.New("")
		defQuery := rx.Deferred(ctx, query.Get)
		tab := rx.New("home")

		query.Set("golang")
		rx.Transition(ctx, func() {
			tab.Set("search")
		})

		synctest.Wait()

		if got := defQuery(rx.Untracked()); got != "golang" {
			t.Fatalf("defQuery = %q, want %q", got, "golang")
		}
		if got := tab.Peek(); got != "search" {
			t.Fatalf("tab = %q, want %q", got, "search")
		}
		if rx.TransitionPending(ctx)(rx.Untracked()) {
			t.Fatalf("IsPending = true, want false after both commit")
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestDeferredEqualSuppressesDuplicates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		type item struct {
			id   int
			note string
		}
		src := rx.NewEqual(item{id: 1, note: "a"}, func(_, _ item) bool { return false })
		def := rx.DeferredEqual(ctx, src.Get, func(a, b item) bool { return a.id == b.id })

		var updates atomic.Int32
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = def(tr)
			updates.Add(1)
		})
		if got := updates.Load(); got != 1 {
			t.Fatalf("initial updates = %d, want 1", got)
		}

		// Same id should be suppressed by eq.
		src.Set(item{id: 1, note: "b"})
		synctest.Wait()
		if got := updates.Load(); got != 1 {
			t.Fatalf("expected equal update to be suppressed, got %d updates", got)
		}

		// Different id propagates.
		src.Set(item{id: 2, note: "c"})
		synctest.Wait()
		if got := def(rx.Untracked()).id; got != 2 {
			t.Fatalf("def.id = %d, want 2", got)
		}
		if got := updates.Load(); got != 2 {
			t.Fatalf("updates = %d, want 2", got)
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestOptimisticStackedOutOfOrderAndIdempotent(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	base := rx.New("start")
	opt := rx.Optimistic(ctx, base.Get, func(cur string, patch string) string {
		return cur + patch
	})

	var (
		seenVal   string
		seenPend  bool
		seenCount int
	)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seenVal = opt.Get(tr)
		seenPend = opt.IsPending(tr)
		seenCount = opt.PendingCount(tr)
	})

	if seenVal != "start" || seenPend || seenCount != 0 {
		t.Fatalf("initial optimistic state = (%q, %v, %d)", seenVal, seenPend, seenCount)
	}

	commitA, rollbackA := opt.Add("+A")
	commitB, rollbackB := opt.Add("+B")
	commitC, _ := opt.Add("+C")

	if seenVal != "start+A+B+C" || !seenPend || seenCount != 3 {
		t.Fatalf("after 3 adds = (%q, %v, %d), want (%q, true, 3)", seenVal, seenPend, seenCount, "start+A+B+C")
	}

	// Out-of-order rollback of middle patch B preserves insertion order [A, C].
	rollbackB()
	if seenVal != "start+A+C" || !seenPend || seenCount != 2 {
		t.Fatalf("after rollbackB = (%q, %v, %d), want (%q, true, 2)", seenVal, seenPend, seenCount, "start+A+C")
	}

	// Idempotency: calling rollbackB or commitB again must be a no-op.
	rollbackB()
	commitB()
	if seenVal != "start+A+C" || seenCount != 2 {
		t.Fatalf("after duplicate settle B = (%q, %d), want (%q, 2)", seenVal, seenCount, "start+A+C")
	}

	// Authoritative base update + commitA in a single Batch.
	rx.Batch(ctx, func() {
		base.Set("start+A")
		commitA()
	})
	if seenVal != "start+A+C" || seenCount != 1 {
		t.Fatalf("after batched base+commitA = (%q, %d), want (%q, 1)", seenVal, seenCount, "start+A+C")
	}

	// Calling rollbackA after commitA must be a no-op.
	rollbackA()
	if seenVal != "start+A+C" || seenCount != 1 {
		t.Fatalf("after rollbackA post-commit = (%q, %d)", seenVal, seenCount)
	}

	commitC()
	if seenVal != "start+A" || seenPend || seenCount != 0 {
		t.Fatalf("after commitC = (%q, %v, %d), want (%q, false, 0)", seenVal, seenPend, seenCount, "start+A")
	}
}

func TestOptimisticEqualAndOwnerDispose(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())

	base := rx.New(10)
	opt := rx.OptimisticEqual(ctx, base.Get, func(a, b int) bool { return a == b }, func(cur, delta int) int {
		return cur + delta
	})

	var runs atomic.Int32
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = opt.Get(tr)
		runs.Add(1)
	})
	if got := runs.Load(); got != 1 {
		t.Fatalf("initial runs = %d, want 1", got)
	}

	// Adding +5 makes it 15.
	commit, _ := opt.Add(5)
	if got := runs.Load(); got != 2 || opt.Peek() != 15 {
		t.Fatalf("after +5: runs=%d val=%d", got, opt.Peek())
	}

	// Authoritative value becomes 15 while committing +5: folded value stays 15 -> eq suppresses re-run.
	rx.Batch(ctx, func() {
		base.Set(15)
		commit()
	})
	if got := runs.Load(); got != 2 || opt.Peek() != 15 {
		t.Fatalf("expected equal batched commit to suppress re-run: runs=%d val=%d", got, opt.Peek())
	}

	// Active patch cleared on Owner.Dispose().
	commit2, rollback2 := opt.Add(100)
	if opt.PendingCount(rx.Untracked()) != 1 {
		t.Fatalf("expected pending count 1")
	}
	owner.Dispose()
	if opt.IsPending(rx.Untracked()) || opt.PendingCount(rx.Untracked()) != 0 {
		t.Fatalf("expected pending cleared after dispose")
	}
	// Post-dispose commit/rollback are safe no-ops.
	commit2()
	rollback2()
}

func TestUseResourceAndUseResourceTracked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		// Nil safety.
		if s := rx.UseResource[string](ctx, nil); s.Ready || s.Loading || s.Err != nil || s.Value != "" {
			t.Fatalf("unexpected nil resource snapshot: %+v", s)
		}

		gates := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		var attempt atomic.Int32
		var failNext atomic.Bool
		wantErr := errors.New("boom")

		res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
			idx := int(attempt.Add(1)) - 1
			<-gates[idx]
			if failNext.Load() {
				return "", wantErr
			}
			return "hello", nil
		}, rx.WithKeepPrevious[string]())

		var (
			mu   sync.Mutex
			snap rx.ResourceSnapshot[string]
		)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			mu.Lock()
			snap = rx.UseResourceTracked(tr, res)
			mu.Unlock()
		})

		mu.Lock()
		if !snap.Loading || snap.Ready || snap.Err != nil {
			t.Fatalf("expected loading snapshot, got %+v", snap)
		}
		mu.Unlock()

		close(gates[0])
		synctest.Wait()

		if s := rx.UseResource(ctx, res); !s.Ready || s.Loading || s.Value != "hello" || s.Err != nil {
			t.Fatalf("resource ready snapshot mismatch: got %+v", s)
		}

		mu.Lock()
		if !snap.Ready || snap.Loading || snap.Value != "hello" || snap.Err != nil {
			t.Fatalf("tracked snapshot mismatch: %+v", snap)
		}
		mu.Unlock()

		// KeepPrevious during refresh preserves Ready + Value while Loading is true.
		failNext.Store(true)
		res.Refetch()
		synctest.Wait()

		mu.Lock()
		if !snap.Loading || !snap.Ready || snap.Value != "hello" {
			t.Fatalf("refreshing snapshot with keepPrevious mismatch: got %+v", snap)
		}
		mu.Unlock()

		// Error state clears Ready and populates Err.
		close(gates[1])
		synctest.Wait()

		mu.Lock()
		if snap.Loading || snap.Ready || !errors.Is(snap.Err, wantErr) {
			t.Fatalf("errored snapshot mismatch: got %+v", snap)
		}
		mu.Unlock()
	})
	assertNoGoroutineLeaks(t)
}
