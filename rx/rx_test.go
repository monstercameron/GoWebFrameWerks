package rx_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertErrCode(t *testing.T, fn func(), want errcode.Code) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic with code %s, got nil", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T (%v)", r, r)
		}
		got, ok := errcode.CodeOf(err)
		if !ok || got != want {
			t.Fatalf("got panic code %q (ok=%v), want %q (err=%v)", got, ok, want, err)
		}
	}()
	fn()
}

func TestOwnerContextAndCleanup(t *testing.T) {
	t.Parallel()

	parentCtx, cancelParent := context.WithCancel(context.Background())
	ctx, root := rx.NewRootContext(parentCtx)

	if got, ok := rx.OwnerFromContext(ctx); !ok || got != root {
		t.Fatalf("OwnerFromContext got (%v, %v), want (%v, true)", got, ok, root)
	}
	if rt, ok := rx.RuntimeFromContext(ctx); !ok || rt != root.Runtime() {
		t.Fatalf("RuntimeFromContext got (%v, %v), want (%v, true)", rt, ok, root.Runtime())
	}

	child := rx.NewChildOwner(root)
	childCtx := rx.WithOwner(ctx, child)
	if child.Depth() != 1 {
		t.Fatalf("child.Depth() got %d, want 1", child.Depth())
	}

	var mu sync.Mutex
	var order []string
	rootDone := make(chan struct{})
	root.OnCleanup(func() {
		mu.Lock()
		order = append(order, "root1")
		mu.Unlock()
		close(rootDone)
	})
	rx.OnCleanup(ctx, func() {
		mu.Lock()
		order = append(order, "root2")
		mu.Unlock()
	})
	child.OnCleanup(func() {
		mu.Lock()
		order = append(order, "child1")
		mu.Unlock()
	})
	rx.OnCleanup(childCtx, func() {
		mu.Lock()
		order = append(order, "child2")
		mu.Unlock()
	})

	// Cancelling parentCtx should trigger root.Dispose() -> child.Dispose() -> cleanups LIFO.
	cancelParent()

	<-childCtx.Done()
	select {
	case <-rootDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for parentCtx AfterFunc root.Dispose() cleanups")
	}
	if !root.Disposed() || !child.Disposed() {
		t.Fatalf("expected root and child to be disposed")
	}
	if childCtx.Err() != context.Canceled {
		t.Fatalf("got childCtx.Err() = %v, want context.Canceled", childCtx.Err())
	}

	wantOrder := []string{"child2", "child1", "root2", "root1"}
	mu.Lock()
	gotOrder := append([]string(nil), order...)
	mu.Unlock()
	if len(gotOrder) != len(wantOrder) {
		t.Fatalf("cleanup order got %v, want %v", gotOrder, wantOrder)
	}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("cleanup order[%d] got %q, want %q", i, gotOrder[i], wantOrder[i])
		}
	}

	// Already-disposed Done() returns shared pre-closed channel without panic.
	select {
	case <-ctx.Done():
	default:
		t.Fatalf("expected ctx.Done() closed")
	}
}

func TestOwnerErrorBoundaryEscalation(t *testing.T) {
	t.Parallel()

	_, root := rx.NewRootContext(context.Background())
	mid := rx.NewChildOwner(root)
	leaf := rx.NewChildOwner(mid)
	defer root.Dispose()

	var caught error
	root.SetErrorHandler(func(err error) bool {
		caught = err
		return true
	})
	mid.SetErrorHandler(func(err error) bool {
		// Decline handling so it escalates to root.
		return false
	})

	sentinel := errors.New("boom")
	if !leaf.ReportError(sentinel) {
		t.Fatalf("ReportError got false, want true")
	}
	if !errors.Is(caught, sentinel) {
		t.Fatalf("caught error got %v, want %v", caught, sentinel)
	}
}

func TestSignalAndEquality(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	c := rx.Const(42)
	if c(rx.Untracked()) != 42 || c(rx.Untracked()) != 42 {
		t.Fatalf("Const got (%d, %d), want (42, 42)", c(rx.Untracked()), c(rx.Untracked()))
	}

	sig := rx.New(10)
	runs := 0
	var last int
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		runs++
		last = sig.Get(t)
	})
	if runs != 1 || last != 10 {
		t.Fatalf("initial effect got (runs=%d, last=%d), want (1, 10)", runs, last)
	}

	// Setting equal value should not trigger re-run.
	sig.Set(10)
	if runs != 1 {
		t.Fatalf("equal Set triggered re-run: runs=%d, want 1", runs)
	}

	sig.Update(func(cur int) int { return cur + 5 })
	if runs != 2 || last != 15 || sig.Peek() != 15 {
		t.Fatalf("after Update got (runs=%d, last=%d, peek=%d), want (2, 15, 15)", runs, last, sig.Peek())
	}
}

func TestTrackSafetyAndCleanups(t *testing.T) {
	t.Parallel()

	sig := rx.New(1)

	if !isProductionBuild {
		assertErrCode(t, func() {
			sig.Get(nil)
		}, errcode.RXStaleTrack)
	} else if got := sig.Get(nil); got != 1 {
		t.Fatalf("production sig.Get(nil) = %d, want 1", got)
	}

	ctx, root := rx.NewRootContext(context.Background())
	var escaped *rx.Track
	cleanups := 0
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		escaped = tr
		_ = sig.Get(tr)
		if tr.Owner() == nil || tr.Runtime() == nil {
			t.Fatalf("expected non-nil Owner and Runtime on Track")
		}
		tr.OnCleanup(func() {
			cleanups++
		})
	})

	if !isProductionBuild {
		assertErrCode(t, func() {
			sig.Get(escaped)
		}, errcode.RXStaleTrack)
	} else if got := sig.Get(escaped); got != 1 {
		t.Fatalf("production sig.Get(escaped) = %d, want 1", got)
	}

	sig.Set(2)
	if cleanups != 1 {
		t.Fatalf("got %d cleanups before re-run, want 1", cleanups)
	}

	root.Dispose()
	if cleanups != 2 {
		t.Fatalf("got %d cleanups after dispose, want 2", cleanups)
	}
}

func TestMemoWritePanic(t *testing.T) {
	t.Parallel()
	if isProductionBuild {
		t.Skip("memo-write guard is a no-op under -tags production")
	}

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	s := rx.New(0)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		s.Set(1)
		return s.Get(tr)
	})

	assertErrCode(t, func() {
		_ = m.Peek()
	}, errcode.RXMemoWrite)
}

func TestDiamondGlitchFreeAndEarlyCutoff(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// Diamond: S -> M -> {E1, E2}, and S -> {M1, M2} -> E
	s := rx.New(1)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		return s.Get(tr) * 2
	})
	mParity := rx.NewMemo(ctx, func(tr *rx.Track) bool {
		return s.Get(tr)%2 == 0
	})

	var e1Vals, e2Vals []int
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		e1Vals = append(e1Vals, s.Get(tr)+m.Get(tr))
	})
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		e2Vals = append(e2Vals, m.Get(tr))
	})

	parityRuns := 0
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		_ = mParity.Get(tr)
		parityRuns++
	})

	s.Set(2) // 2 + 4 = 6; parity changes false -> true (parityRuns = 2)
	s.Set(4) // 4 + 8 = 12; parity stays true -> early cutoff! (parityRuns stays 2)

	wantE1 := []int{3, 6, 12}
	wantE2 := []int{2, 4, 8}
	if len(e1Vals) != len(wantE1) || len(e2Vals) != len(wantE2) {
		t.Fatalf("diamond runs got E1=%v E2=%v, want E1=%v E2=%v", e1Vals, e2Vals, wantE1, wantE2)
	}
	for i := range wantE1 {
		if e1Vals[i] != wantE1[i] || e2Vals[i] != wantE2[i] {
			t.Fatalf("diamond values[%d] got (%d, %d), want (%d, %d)", i, e1Vals[i], e2Vals[i], wantE1[i], wantE2[i])
		}
	}
	if parityRuns != 2 {
		t.Fatalf("early cutoff parityRuns got %d, want 2", parityRuns)
	}
}

func TestZombieChildDisposal(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	show := rx.New(true)
	item := rx.New[*string](nil)
	s := "hello"
	item.Set(&s)

	childReads := 0
	var childOwner *rx.Owner

	rx.WatchSync(ctx, func(tr *rx.Track) {
		if !show.Get(tr) {
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
			return
		}
		childOwner = rx.NewChildOwner(root)
		childCtx := rx.WithOwner(ctx, childOwner)
		rx.WatchSync(childCtx, func(ctr *rx.Track) {
			p := item.Get(ctr)
			if p == nil {
				t.Fatalf("zombie child executed with nil pointer!")
			}
			_ = *p
			childReads++
		})
	})

	if childReads != 1 {
		t.Fatalf("initial childReads got %d, want 1", childReads)
	}

	// Update both show=false and item=nil in a Batch: parent Watch (depth 0)
	// MUST run before child Watch (depth 1) and dispose it, preventing nil deref!
	rx.Batch(ctx, func() {
		item.Set(nil)
		show.Set(false)
	})

	if childReads != 1 {
		t.Fatalf("after batch childReads got %d, want 1 (zombie child should not run)", childReads)
	}
}

func TestCycleGuard(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	sig := rx.New(0)
	assertErrCode(t, func() {
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			v := sig.Get(tr)
			sig.Set(v + 1)
		})
	}, errcode.RXCycle)
}

func TestBatchAndPostMountDeferral(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	rt := root.Runtime()

	a := rx.New(1)
	b := rx.New(2)

	rxinternal.BeginMount(rt)
	effRuns := 0
	watchRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchRuns++
		_ = a.Get(tr)
	})
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		effRuns++
		_ = a.Get(tr) + b.Get(tr)
	})

	if watchRuns != 1 {
		t.Fatalf("WatchSync should run immediately during mount: got %d, want 1", watchRuns)
	}
	if effRuns != 0 {
		t.Fatalf("Effect must be deferred during mount: got %d, want 0", effRuns)
	}

	rxinternal.EndMount(rt)
	if effRuns != 1 {
		t.Fatalf("Effect should flush on EndMount: got %d, want 1", effRuns)
	}

	rx.Batch(ctx, func() {
		rx.Batch(ctx, func() {
			a.Set(10)
		})
		b.Set(20)
		if effRuns != 1 {
			t.Fatalf("Effect should not run inside Batch: got %d, want 1", effRuns)
		}
	})
	if effRuns != 2 {
		t.Fatalf("Effect should run once after outermost Batch: got %d, want 2", effRuns)
	}
}

func TestScopedDI(t *testing.T) {
	t.Parallel()

	k1 := rx.NewKey[string]()
	k2 := rx.NewKey[int]()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	if _, ok := rx.Use(ctx, k1); ok {
		t.Fatalf("expected missing key")
	}
	assertErrCode(t, func() {
		_ = rx.MustUse(ctx, k2)
	}, errcode.RXNoOwner)

	ctx = rx.Provide(ctx, k1, "hello")
	child := rx.NewChildOwner(root)
	childCtx := rx.WithOwner(ctx, child)
	childCtx = rx.Provide(childCtx, k2, 8080)

	if v, ok := rx.Use(childCtx, k1); !ok || v != "hello" {
		t.Fatalf("Use(k1) got (%q, %v), want (\"hello\", true)", v, ok)
	}
	if v := rx.MustUse(childCtx, k2); v != 8080 {
		t.Fatalf("MustUse(k2) got %d, want 8080", v)
	}
}

func BenchmarkSignalMemoEffect(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	s := rx.New(0)
	m := rx.NewMemo(ctx, func(tr *rx.Track) int {
		return s.Get(tr) * 2
	})
	var sink int
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		sink = m.Get(tr)
	})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 1; i <= b.N; i++ {
		s.Set(i)
	}
	_ = sink
}

func TestPanicRecoveryDoesNotBrickRuntime(t *testing.T) {
	t.Parallel()

	t.Run("WatchPanicInFlushAndInitial", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		sig := rx.New(0)
		other := rx.New(10)
		otherRuns := 0
		otherVal := 0

		// Initial Watch panic must unwind rt.evaluating back to 0 and flush buffered updates.
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic from initial Watch")
				}
			}()
			rx.WatchSync(ctx, func(tr *rx.Track) {
				other.Set(20)
				if sig.Get(tr) == 0 {
					panic("initial watch boom")
				}
			})
		}()

		rx.WatchSync(ctx, func(tr *rx.Track) {
			otherRuns++
			otherVal = other.Get(tr)
		})
		if otherRuns != 1 || otherVal != 20 {
			t.Fatalf("other WatchSync got (runs=%d, val=%d), want (1, 20)", otherRuns, otherVal)
		}

		// Subsequent updates must flush normally and recover the panicked Watch too!
		sig.Set(1)
		other.Set(30)
		if otherRuns != 2 || otherVal != 30 {
			t.Fatalf("after recovery other WatchSync got (runs=%d, val=%d), want (2, 30)", otherRuns, otherVal)
		}

		// Watch panic during flushLocked must NOT leave rt.flushing=true or c.executing=true.
		shouldPanic := true
		watchRuns := 0
		lastWatched := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			watchRuns++
			lastWatched = sig.Get(tr)
			if shouldPanic && lastWatched == 2 {
				panic("flush watch boom")
			}
		})

		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic during flushLocked")
				}
			}()
			sig.Set(2)
		}()

		// Now disable panic and update sig again: both the previously panicked Watch
		// and other Watchers must continue working cleanly.
		shouldPanic = false
		sig.Set(3)
		if lastWatched != 3 || watchRuns != 3 {
			t.Fatalf("panicked Watch did not recover: lastWatched=%d watchRuns=%d, want (3, 3)", lastWatched, watchRuns)
		}
		other.Set(40)
		if otherVal != 40 || otherRuns != 4 {
			t.Fatalf("other Watch after flush panic got (val=%d, runs=%d), want (40, 4)", otherVal, otherRuns)
		}
	})

	t.Run("MemoEqPanicAndBufferedFlush", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		sig := rx.New(1)
		other := rx.New(100)
		otherSeen := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			otherSeen = other.Get(tr)
		})

		panicEq := false
		m := rx.NewMemoEqual(ctx, func(a, b int) bool {
			// Buffer an update on other while m is evaluating!
			other.Set(b * 10)
			if panicEq {
				panic("eq boom")
			}
			return a == b
		}, func(tr *rx.Track) int {
			return sig.Get(tr) * 2
		})

		// First evaluation short-circuits ver == 0 before calling eq.
		if got := m.Peek(); got != 2 {
			t.Fatalf("initial memo Peek() = %d, want 2", got)
		}
		if otherSeen != 100 {
			t.Fatalf("otherSeen = %d, want 100", otherSeen)
		}

		// Trigger Memo.evaluate where m.eq panics; m.mu must unlock, rt.evaluating must
		// return to 0, and buffered inbox/queue updates (other.Set(40)) must flush.
		panicEq = true
		sig.Set(2)
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic from Memo eq")
				}
			}()
			_ = m.Peek()
		}()

		if otherSeen != 40 {
			t.Fatalf("buffered update after Memo eq panic was not flushed: otherSeen=%d, want 40", otherSeen)
		}

		// m.mu must NOT be deadlocked, and subsequent updates must work cleanly.
		panicEq = false
		sig.Set(3)
		if got := m.Peek(); got != 6 {
			t.Fatalf("memo Peek() after recovery = %d, want 6", got)
		}
		if otherSeen != 60 {
			t.Fatalf("otherSeen after recovery = %d, want 60", otherSeen)
		}
	})
}

func TestNewChildOwnersSlabAndDisposal(t *testing.T) {
	t.Parallel()

	t.Run("ParentAndIndividualAndNestedDisposal", func(t *testing.T) {
		_, root := rx.NewRootContext(context.Background())

		if got := rxinternal.NewChildOwners(root, 0).([]rx.Owner); got != nil {
			t.Fatalf("NewChildOwners(root, 0) = %v, want nil", got)
		}

		var order []int
		standaloneBefore := rx.NewChildOwner(root)
		standaloneBefore.OnCleanup(func() { order = append(order, -1) })

		slab := rxinternal.NewChildOwners(root, 5).([]rx.Owner)
		if len(slab) != 5 {
			t.Fatalf("len(slab) = %d, want 5", len(slab))
		}
		for i := range slab {
			idx := i
			if slab[i].Depth() != 1 {
				t.Fatalf("slab[%d].Depth() = %d, want 1", i, slab[i].Depth())
			}
			if slab[i].Runtime() != root.Runtime() {
				t.Fatalf("slab[%d].Runtime() mismatch", i)
			}
			slab[i].OnCleanup(func() { order = append(order, idx) })
		}

		// Nested children (both standalone and slab) under slab[1] and slab[3].
		nestedSingle := slab[1].NewChild()
		if nestedSingle.Depth() != 2 {
			t.Fatalf("nestedSingle.Depth() = %d, want 2", nestedSingle.Depth())
		}
		nestedSingle.OnCleanup(func() { order = append(order, 101) })

		nestedSlab := rxinternal.NewChildOwners(&slab[3], 2).([]rx.Owner)
		for j := range nestedSlab {
			jIdx := 300 + j
			if nestedSlab[j].Depth() != 2 {
				t.Fatalf("nestedSlab[%d].Depth() = %d, want 2", j, nestedSlab[j].Depth())
			}
			nestedSlab[j].OnCleanup(func() { order = append(order, jIdx) })
		}

		standaloneAfter := rx.NewChildOwner(root)
		standaloneAfter.OnCleanup(func() { order = append(order, -2) })

		// Individually dispose first, middle, and last slab entries.
		slab[0].Dispose()
		slab[2].Dispose()
		slab[4].Dispose()
		if !slab[0].Disposed() || !slab[2].Disposed() || !slab[4].Disposed() {
			t.Fatalf("individually disposed slab entries should report Disposed()=true")
		}
		if slab[1].Disposed() || slab[3].Disposed() {
			t.Fatalf("remaining slab entries should still be active")
		}

		// Disposing parent must dispose all remaining children and nested children once.
		root.Dispose()
		for i := range slab {
			if !slab[i].Disposed() {
				t.Fatalf("slab[%d].Disposed() = false after root.Dispose()", i)
			}
		}
		if !nestedSingle.Disposed() || !nestedSlab[0].Disposed() || !nestedSlab[1].Disposed() {
			t.Fatalf("nested children should be disposed after root.Dispose()")
		}
		if !standaloneBefore.Disposed() || !standaloneAfter.Disposed() {
			t.Fatalf("standalone siblings should be disposed after root.Dispose()")
		}

		// Every cleanup must have run exactly once.
		counts := make(map[int]int)
		for _, id := range order {
			counts[id]++
		}
		for _, wantID := range []int{-2, -1, 0, 1, 2, 3, 4, 101, 300, 301} {
			if counts[wantID] != 1 {
				t.Fatalf("cleanup id %d ran %d times, want 1 (order=%v)", wantID, counts[wantID], order)
			}
		}
	})

	t.Run("AlreadyDisposedParentAndNilParent", func(t *testing.T) {
		_, root := rx.NewRootContext(context.Background())
		root.Dispose()

		disposedSlab := rxinternal.NewChildOwners(root, 3).([]rx.Owner)
		if len(disposedSlab) != 3 {
			t.Fatalf("len(disposedSlab) = %d, want 3", len(disposedSlab))
		}
		for i := range disposedSlab {
			if !disposedSlab[i].Disposed() {
				t.Fatalf("disposedSlab[%d] should already be disposed", i)
			}
		}

		nilParentSlab := rxinternal.NewChildOwners(nil, 2).([]rx.Owner)
		if len(nilParentSlab) != 2 {
			t.Fatalf("len(nilParentSlab) = %d, want 2", len(nilParentSlab))
		}
		if nilParentSlab[0].Runtime() == nil || nilParentSlab[1].Runtime() == nil {
			t.Fatalf("nil-parent slab owners should have initialized runtimes")
		}
		nilParentSlab[0].Dispose()
		if !nilParentSlab[0].Disposed() || nilParentSlab[1].Disposed() {
			t.Fatalf("disposing nilParentSlab[0] should not dispose nilParentSlab[1]")
		}
		nilParentSlab[1].Dispose()
	})
}

func TestWatchWithOwnerAndInlineDepLifecycle(t *testing.T) {
	t.Parallel()

	assertErrCode(t, func() {
		rxinternal.WatchWithOwner(nil, func(*rx.Track) {})
	}, errcode.RXNoOwner)

	_, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// nil fn is a no-op.
	rxinternal.WatchWithOwner(root, nil)

	// Disposed owner is a no-op.
	disposedChild := root.NewChild()
	disposedChild.Dispose()
	ranDisposed := false
	rxinternal.WatchWithOwner(disposedChild, func(*rx.Track) { ranDisposed = true })
	if ranDisposed {
		t.Fatalf("WatchWithOwner on disposed owner must not run")
	}

	// Dynamic dep switching: 1 dep (inline) -> 2 deps -> 1 dep (other) -> back to 1 dep (reusing inlineDep).
	mode := rx.New(0)
	extra := rx.New(10)
	third := rx.New(100)

	child := root.NewChild()
	var seen int
	runs := 0
	rxinternal.WatchWithOwner(child, func(tr *rx.Track) {
		runs++
		switch mode.Get(tr) {
		case 0:
			seen = 1
		case 1:
			seen = extra.Get(tr)
		case 2:
			seen = third.Get(tr)
		}
	})
	if runs != 1 || seen != 1 {
		t.Fatalf("initial WatchWithOwner got (runs=%d, seen=%d), want (1, 1)", runs, seen)
	}

	mode.Set(1)
	if runs != 2 || seen != 10 {
		t.Fatalf("mode=1 got (runs=%d, seen=%d), want (2, 10)", runs, seen)
	}
	extra.Set(20)
	if runs != 3 || seen != 20 {
		t.Fatalf("extra=20 got (runs=%d, seen=%d), want (3, 20)", runs, seen)
	}

	mode.Set(2)
	if runs != 4 || seen != 100 {
		t.Fatalf("mode=2 got (runs=%d, seen=%d), want (4, 100)", runs, seen)
	}
	// extra should now be unsubscribed.
	extra.Set(30)
	if runs != 4 {
		t.Fatalf("unsubscribed extra triggered run: runs=%d, want 4", runs)
	}

	// Switch back to mode=0 (unlinks third, leaving only inlineDep on mode).
	mode.Set(0)
	if runs != 5 || seen != 1 {
		t.Fatalf("mode=0 got (runs=%d, seen=%d), want (5, 1)", runs, seen)
	}
	third.Set(200)
	if runs != 5 {
		t.Fatalf("unsubscribed third triggered run: runs=%d, want 5", runs)
	}

	// Disposing child unsubscribes remaining inlineDep cleanly.
	child.Dispose()
	mode.Set(1)
	if runs != 5 {
		t.Fatalf("disposed WatchWithOwner still ran: runs=%d, want 5", runs)
	}
}

func TestSetAfterFlush(t *testing.T) {
	t.Parallel()

	var nilRT *rx.Runtime
	rxinternal.SetAfterFlush(nilRT, func() {}) // safe no-op

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	rt := root.Runtime()

	sigA := rx.New(1)
	sigB := rx.New(2)
	var sum int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		sum = sigA.Get(tr) + sigB.Get(tr)
	})

	afterCount := 0
	var seenSums []int
	rxinternal.SetAfterFlush(rt, func() {
		afterCount++
		seenSums = append(seenSums, sum)
		// Verify rt.mu is NOT held during afterFlush by calling rt.Flush().
		rt.Flush()
	})

	// Single Set triggers one flush -> one afterFlush.
	sigA.Set(10)
	if afterCount != 1 || len(seenSums) != 1 || seenSums[0] != 12 {
		t.Fatalf("after single Set got count=%d sums=%v, want count=1 sums=[12]", afterCount, seenSums)
	}

	// Batch with multiple Sets triggers one flush -> one afterFlush.
	rx.Batch(ctx, func() {
		sigA.Set(20)
		sigB.Set(30)
		if afterCount != 1 {
			t.Fatalf("afterFlush must not fire inside Batch: got %d", afterCount)
		}
	})
	if afterCount != 2 || len(seenSums) != 2 || seenSums[1] != 50 {
		t.Fatalf("after Batch got count=%d sums=%v, want count=2 sums=[12 50]", afterCount, seenSums)
	}

	// No-op Batch does not flush -> does not fire afterFlush.
	rx.Batch(ctx, func() {
		sigA.Set(20) // equal
	})
	if afterCount != 2 {
		t.Fatalf("no-op Batch should not fire afterFlush: got %d, want 2", afterCount)
	}

	// EndMount with deferred Effect fires afterFlush once.
	rxinternal.BeginMount(rt)
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		_ = sigA.Get(tr)
	})
	if afterCount != 2 {
		t.Fatalf("afterFlush must not fire during BeginMount: got %d", afterCount)
	}
	rxinternal.EndMount(rt)
	if afterCount != 3 {
		t.Fatalf("EndMount with deferred effect should fire afterFlush: got %d, want 3", afterCount)
	}

	// Clearing callback stops notifications.
	rxinternal.SetAfterFlush(rt, nil)
	sigA.Set(25)
	if afterCount != 3 {
		t.Fatalf("cleared afterFlush should not fire: got %d, want 3", afterCount)
	}
}

func TestRXInternalBootDataAndUntracked(t *testing.T) {
	t.Parallel()

	_, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// Verify Untracked() returns a consistent non-nil sentinel and BootData round-trips via rxinternal.
	if rx.Untracked() == nil || rx.Untracked() != rx.Untracked() {
		t.Fatalf("Untracked() should return a consistent non-nil sentinel")
	}
	rxinternal.SetBootData(root.Runtime(), "k", []byte("val"))
	raw, ok := rxinternal.BootData(root.Runtime(), "k")
	if !ok || string(raw) != "val" {
		t.Fatalf("rxinternal.BootData got (%q, %v), want (\"val\", true)", string(raw), ok)
	}
	if _, ok := rxinternal.BootData(root.Runtime(), "k"); ok {
		t.Fatalf("rxinternal.BootData should consume payload on first read")
	}
}

func TestWatchSyncSelfDisposeFlushesSignalUpdate(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	target := rx.New(0)
	var observed []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, target.Get(tr))
	})
	if len(observed) != 1 || observed[0] != 0 {
		t.Fatalf("initial observed = %v, want [0]", observed)
	}

	child := rx.NewChildOwner(root)
	childCtx := rx.WithOwner(ctx, child)
	rx.WatchSync(childCtx, func(_ *rx.Track) {
		target.Set(42)
		child.Dispose()
	})

	// Even though the WatchSync disposed itself without panicking, finishWatch must flush
	// the queued/inbox update so downstream watchers observe target=42 immediately.
	if len(observed) != 2 || observed[1] != 42 {
		t.Fatalf("observed after self-disposing WatchSync = %v, want [0 42]", observed)
	}
}

func TestNewMemoEqualWithNilRuntimeOwner(t *testing.T) {
	t.Parallel()

	owner := &rx.Owner{} // zero-value owner with nil rt
	ctx := rx.WithOwner(context.Background(), owner)
	m := rx.NewMemoEqual(ctx, nil, func(_ *rx.Track) int { return 7 })
	if m == nil {
		t.Fatalf("NewMemoEqual returned nil")
	}
}

func TestMemoCycleDetection(t *testing.T) {
	t.Parallel()

	t.Run("DirectTrackedSelfCycle", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var m *rx.Memo[int]
		m = rx.NewMemo(ctx, func(tr *rx.Track) int {
			return m.Get(tr) + 1
		})
		assertErrCode(t, func() {
			_ = m.Peek()
		}, errcode.RXCycle)
	})

	t.Run("MutualTrackedCycle", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var m1, m2 *rx.Memo[int]
		m1 = rx.NewMemo(ctx, func(tr *rx.Track) int {
			return m2.Get(tr) + 1
		})
		m2 = rx.NewMemo(ctx, func(tr *rx.Track) int {
			return m1.Get(tr) + 1
		})
		assertErrCode(t, func() {
			_ = m1.Peek()
		}, errcode.RXCycle)
	})

	t.Run("DirectUntrackedSelfCycle", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var m *rx.Memo[int]
		m = rx.NewMemo(ctx, func(_ *rx.Track) int {
			return m.Peek() + 1
		})
		assertErrCode(t, func() {
			_ = m.Peek()
		}, errcode.RXCycle)
	})

	t.Run("CrossRuntimeMutualCycle", func(t *testing.T) {
		ctxA, rootA := rx.NewRootContext(context.Background())
		defer rootA.Dispose()
		ctxB, rootB := rx.NewRootContext(context.Background())
		defer rootB.Dispose()

		var mA, mB *rx.Memo[int]
		mA = rx.NewMemo(ctxA, func(tr *rx.Track) int {
			return mB.Get(tr) + 1
		})
		mB = rx.NewMemo(ctxB, func(tr *rx.Track) int {
			return mA.Get(tr) + 1
		})
		assertErrCode(t, func() {
			_ = mA.Peek()
		}, errcode.RXCycle)
	})
}

func BenchmarkMount1000RowOwnersAndWatches(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, root := rx.NewRootContext(context.Background())
		sig := rx.New(1)
		rows := rxinternal.NewChildOwners(root, 1000).([]rx.Owner)
		var sink int
		for i := range rows {
			rxinternal.WatchWithOwner(&rows[i], func(tr *rx.Track) {
				sink = sig.Get(tr)
			})
		}
		_ = sink
		root.Dispose()
	}
}
