package rx_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCrossRuntimeSharedSignalConcurrency(t *testing.T) {
	const (
		numRuntimes   = 4
		numGoroutines = 8
		itersPerG     = 100
	)

	sig := rx.New(0)

	type runtimeHarness struct {
		ctx    context.Context
		root   *rx.Owner
		rt     *rx.Runtime
		memo   *rx.Memo[int]
		effVal atomic.Int64
		effCnt atomic.Int64
	}

	harnesses := make([]*runtimeHarness, numRuntimes)
	for i := 0; i < numRuntimes; i++ {
		ctx, root := rx.NewRootContext(context.Background())
		h := &runtimeHarness{
			ctx:  ctx,
			root: root,
			rt:   root.Runtime(),
		}
		h.memo = rx.NewMemo(ctx, func(tr *rx.Track) int {
			return sig.Get(tr) * 2
		})
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			v := h.memo.Get(tr)
			h.effVal.Store(int64(v))
			h.effCnt.Add(1)
		})
		harnesses[i] = h
	}
	t.Cleanup(func() {
		for _, h := range harnesses {
			h.root.Dispose()
		}
	})

	// Hammer Set(), Batch(), and Flush() across 8 goroutines sharing the 4 runtimes.
	var wg sync.WaitGroup
	for g := 0; g < numGoroutines; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			target := harnesses[gid%numRuntimes]
			for i := 1; i <= itersPerG; i++ {
				val := gid*itersPerG + i
				switch i % 3 {
				case 0:
					target.rt.Batch(func() {
						sig.Set(val)
						sig.Set(val + 1)
					})
				case 1:
					sig.Set(val)
				case 2:
					sig.Set(val)
					target.rt.Flush()
				}
				// Peek/Get(Untracked) must always observe a valid written value.
				_ = sig.Peek()
				_ = target.memo.Get(rx.Untracked())
			}
		}(g)
	}
	wg.Wait()

	// Final deterministic write must be immediately visible on Peek/Get and converge across all 4 runtimes.
	const finalVal = 999999
	sig.Set(finalVal)
	if got := sig.Peek(); got != finalVal {
		t.Fatalf("sig.Peek() = %d, want %d", got, finalVal)
	}
	if got := sig.Get(rx.Untracked()); got != finalVal {
		t.Fatalf("sig.Get(Untracked) = %d, want %d", got, finalVal)
	}
	for i, h := range harnesses {
		h.rt.Flush()
		if got := h.memo.Peek(); got != finalVal*2 {
			t.Fatalf("runtime[%d] memo.Peek() = %d, want %d", i, got, finalVal*2)
		}
		if got := h.effVal.Load(); got != finalVal*2 {
			t.Fatalf("runtime[%d] effect value = %d, want %d", i, got, finalVal*2)
		}
		if cnt := h.effCnt.Load(); cnt < 2 {
			t.Fatalf("runtime[%d] effect run count = %d, want >= 2", i, cnt)
		}
	}
}

func TestAfterFuncDisposalMountRace(t *testing.T) {
	const iterations = 400
	const childrenPerIter = 8

	for iter := 0; iter < iterations; iter++ {
		parentCtx, cancel := context.WithCancel(context.Background())
		reqCtx, root := rx.NewRootContext(parentCtx)
		rt := root.Runtime()

		var rootCleanups atomic.Int32
		var childCleanups [childrenPerIter]atomic.Int32
		var effectCleanups atomic.Int32

		// Synchronize cancellation goroutine to maximize overlap with BeginMount..EndMount.
		startCancel := make(chan struct{})
		cancelDone := make(chan struct{})
		go func() {
			<-startCancel
			cancel()
			close(cancelDone)
		}()

		rxinternal.BeginMount(rt)
		close(startCancel)

		root.OnCleanup(func() {
			rootCleanups.Add(1)
		})

		rx.Effect(reqCtx, func(effCtx context.Context, _ *rx.Track) {
			rx.OnCleanup(effCtx, func() {
				effectCleanups.Add(1)
			})
		})

		for c := 0; c < childrenPerIter; c++ {
			idx := c
			child := rx.NewChildOwner(root)
			child.OnCleanup(func() {
				childCleanups[idx].Add(1)
			})
			grand := rx.NewChildOwner(child)
			grand.OnCleanup(func() {
				childCleanups[idx].Add(1)
			})
		}

		rxinternal.EndMount(rt)
		<-cancelDone

		// Ensure disposal completes even if AfterFunc is still unwinding.
		root.Dispose()
		<-reqCtx.Done()

		if !root.Disposed() {
			t.Fatalf("iter %d: root.Disposed() = false, want true", iter)
		}
		if got := rootCleanups.Load(); got != 1 {
			t.Fatalf("iter %d: rootCleanups = %d, want 1", iter, got)
		}
		for c := 0; c < childrenPerIter; c++ {
			if got := childCleanups[c].Load(); got != 2 {
				t.Fatalf("iter %d: childCleanups[%d] = %d, want 2", iter, c, got)
			}
		}
		if got := effectCleanups.Load(); got > 1 {
			t.Fatalf("iter %d: effectCleanups = %d, want <= 1 (every run disposed at most once)", iter, got)
		}
	}
}

func TestCrossRuntimeMemoConcurrency(t *testing.T) {
	const (
		numGoroutines = 6
		itersPerG     = 80
	)

	sig := rx.New(1)

	ctxA, rootA := rx.NewRootContext(context.Background())
	defer rootA.Dispose()
	ctxB, rootB := rx.NewRootContext(context.Background())
	defer rootB.Dispose()
	ctxC, rootC := rx.NewRootContext(context.Background())
	defer rootC.Dispose()

	// memoA lives on rtA; memoB lives on rtB and depends on memoA (cross-runtime memo pull).
	memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
		return sig.Get(tr) * 3
	})
	memoB := rx.NewMemo(ctxB, func(tr *rx.Track) int {
		return memoA.Get(tr) + 1
	})

	var effBVal, effCVal atomic.Int64
	rx.Effect(ctxB, func(_ context.Context, tr *rx.Track) {
		effBVal.Store(int64(memoB.Get(tr)))
	})
	rx.Effect(ctxC, func(_ context.Context, tr *rx.Track) {
		effCVal.Store(int64(memoA.Get(tr) + memoB.Get(tr)))
	})

	var wg sync.WaitGroup
	for g := 0; g < numGoroutines; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 1; i <= itersPerG; i++ {
				val := gid*itersPerG + i
				switch i % 3 {
				case 0:
					rootB.Runtime().Batch(func() {
						sig.Set(val)
						sig.Set(val + 1)
					})
				case 1:
					sig.Set(val)
				case 2:
					sig.Set(val)
					rootA.Runtime().Flush()
					rootC.Runtime().Flush()
				}
				_ = memoA.Get(rx.Untracked())
				_ = memoB.Get(rx.Untracked())
			}
		}(g)
	}
	wg.Wait()

	const finalVal = 777
	sig.Set(finalVal)
	rootA.Runtime().Flush()
	rootB.Runtime().Flush()
	rootC.Runtime().Flush()

	wantA := finalVal * 3
	wantB := wantA + 1
	wantC := wantA + wantB
	if got := memoA.Peek(); got != wantA {
		t.Fatalf("memoA.Peek() = %d, want %d", got, wantA)
	}
	if got := memoB.Peek(); got != wantB {
		t.Fatalf("memoB.Peek() = %d, want %d", got, wantB)
	}
	if got := effBVal.Load(); got != int64(wantB) {
		t.Fatalf("effBVal = %d, want %d", got, wantB)
	}
	if got := effCVal.Load(); got != int64(wantC) {
		t.Fatalf("effCVal = %d, want %d", got, wantC)
	}
}

func TestSelectorConcurrentIsAndDispose(t *testing.T) {
	const numWorkers = 6
	const iters = 150

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	selected := rx.New(0)
	sel := rx.NewSelector(ctx, selected.Get)

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				key := (wid*7 + i) % 8
				child := rx.NewChildOwner(root)
				childCtx := rx.WithOwner(ctx, child)
				var matched atomic.Bool
				rx.WatchSync(childCtx, func(tr *rx.Track) {
					matched.Store(sel.IsSelected(tr, key))
				})
				if i%3 == 0 {
					selected.Set(key)
				}
				child.Dispose()
				_ = matched.Load()
			}
		}(w)
	}
	wg.Wait()

	// After concurrent churn, a fresh watcher on a clean key must still track accurately.
	selected.Set(100)
	var active atomic.Bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		active.Store(sel.IsSelected(tr, 42))
	})
	if active.Load() {
		t.Fatalf("expected active=false for key 42")
	}
	selected.Set(42)
	if !active.Load() {
		t.Fatalf("expected active=true after selecting 42")
	}
}

func TestKeyedListConcurrentIndexSync(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	list := rx.NewKeyedList([]int{1, 2, 3, 4, 5}, func(v int) int { return v })
	_, idxRead3, ok := list.RowRead(3)
	if !ok {
		t.Fatalf("RowRead(3) returned false")
	}

	var watchedIdx atomic.Int64
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchedIdx.Store(int64(idxRead3.Get(tr)))
	})

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch (gid + i) % 5 {
				case 0:
					list.Swap(0, 4)
				case 1:
					list.MoveKey(3, i%5)
				case 2:
					list.Prepend(100 + gid*100 + i)
					list.RemoveKey(100 + gid*100 + i)
				case 3:
					list.InsertAt(1, 200+gid*100+i)
					list.RemoveKey(200 + gid*100 + i)
				case 4:
					_ = idxRead3.Peek()
				}
			}
		}(g)
	}
	wg.Wait()

	// Final deterministic ordering must sync both IndexOf and watched lazy Index signal.
	list.SetAll([]int{5, 4, 3, 2, 1})
	if got := list.IndexOf(rx.Untracked(), 3); got != 2 {
		t.Fatalf("IndexOf(3) = %d, want 2", got)
	}
	if got := idxRead3.Peek(); got != 2 {
		t.Fatalf("idxRead3.Peek() = %d, want 2", got)
	}
	if got := watchedIdx.Load(); got != 2 {
		t.Fatalf("watchedIdx = %d, want 2", got)
	}
}

func TestEffectOwnerDisposeConcurrency(t *testing.T) {
	const iterations = 250

	for iter := 0; iter < iterations; iter++ {
		ctx, root := rx.NewRootContext(context.Background())
		sig := rx.New(0)
		var cleanupRuns atomic.Int32
		var effectRuns atomic.Int32

		rx.Effect(ctx, func(effCtx context.Context, tr *rx.Track) {
			_ = sig.Get(tr)
			effectRuns.Add(1)
			rx.OnCleanup(effCtx, func() {
				cleanupRuns.Add(1)
			})
		})

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			for i := 1; i <= 10; i++ {
				sig.Set(i)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			root.Dispose()
		}()
		close(start)
		wg.Wait()
		root.Dispose()

		if gotRuns, gotCleanups := effectRuns.Load(), cleanupRuns.Load(); gotCleanups != gotRuns {
			t.Fatalf("iter %d: cleanupRuns=%d != effectRuns=%d (effOwner leaked or double-disposed)", iter, gotCleanups, gotRuns)
		}
	}
}

func TestCrossRuntimeMemoDisposeConcurrency(t *testing.T) {
	const iterations = 150

	for iter := 0; iter < iterations; iter++ {
		sig := rx.New(1)
		ctxA, rootA := rx.NewRootContext(context.Background())
		ctxB, rootB := rx.NewRootContext(context.Background())

		memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
			return sig.Get(tr) * 5
		})
		memoB := rx.NewMemo(ctxB, func(tr *rx.Track) int {
			return memoA.Get(tr) + 1
		})

		var effVal atomic.Int64
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			effVal.Store(int64(memoB.Get(tr)))
		})

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-start
			for i := 2; i <= 15; i++ {
				sig.Set(i)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 15; i++ {
				_ = memoB.Peek()
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			rootA.Dispose()
		}()
		close(start)
		wg.Wait()

		rootB.Dispose()
		rootA.Dispose()
		_ = effVal.Load()
	}
}

func TestConcurrentMemoGetWaitsForInFlightEval(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	sig := rx.New(5)
	enteredEval := make(chan struct{})
	releaseEval := make(chan struct{})
	var evalCount atomic.Int32

	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		v := sig.Get(tr)
		if evalCount.Add(1) == 1 {
			close(enteredEval)
			<-releaseEval
		}
		return v * 10
	})

	// Goroutine 1 starts initial evaluation of m and pauses inside m.evaluate().
	var g1Val atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		g1Val.Store(int64(m.Peek()))
	}()

	<-enteredEval

	// Goroutine 2 (Peek) and Goroutine 3 (tracked WatchSync) call m.Get concurrently while
	// m.evaluate() is in flight. Both must wait for evalDone and observe fresh value 50 (not 0).
	var g2Val, g3Val atomic.Int64
	var g3Runs atomic.Int32
	g2Started := make(chan struct{})
	g3Started := make(chan struct{})
	g2Done := make(chan struct{})
	g3Done := make(chan struct{})

	go func() {
		close(g2Started)
		g2Val.Store(int64(m.Peek()))
		close(g2Done)
	}()
	go func() {
		close(g3Started)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			g3Val.Store(int64(m.Get(tr)))
			g3Runs.Add(1)
		})
		close(g3Done)
	}()

	<-g2Started
	<-g3Started

	// Release the in-flight evaluation.
	close(releaseEval)
	wg.Wait()
	<-g2Done
	<-g3Done

	if got := g1Val.Load(); got != 50 {
		t.Fatalf("g1Val = %d, want 50", got)
	}
	if got := g2Val.Load(); got != 50 {
		t.Fatalf("g2Val (concurrent Peek) = %d, want 50 (stale/zero read)", got)
	}
	if got := g3Val.Load(); got != 50 {
		t.Fatalf("g3Val (concurrent WatchSync) = %d, want 50 (stale/zero read)", got)
	}
	if got := evalCount.Load(); got != 1 {
		t.Fatalf("evalCount = %d, want 1 (memo evaluated once)", got)
	}

	// Verify Goroutine 3's WatchSync subscribed to the fresh version and re-runs on signal update.
	sig.Set(8)
	if got := g3Val.Load(); got != 80 {
		t.Fatalf("g3Val after sig.Set(8) = %d, want 80", got)
	}
	if got := g3Runs.Load(); got != 2 {
		t.Fatalf("g3Runs = %d, want 2", got)
	}
}
