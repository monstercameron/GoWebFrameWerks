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
					matched.Store(sel.Is(tr, key))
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
		active.Store(sel.Is(tr, 42))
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
