//go:build !js || !wasm

package rx

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestCoverInternalAllocCompFreeListAndDeferEffects(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	defer root.Dispose()

	rt := root.Runtime()
	// Exercise nil receiver guards on Runtime helpers.
	var nilRT *Runtime
	nilRT.setAfterFlush(func() {})
	nilRT.beginMount()
	nilRT.endMount()
	nilRT.setDeferEffects(true)

	// Allocate and return a compNode via free list, verifying reset of all state fields.
	rt.mu.Lock()
	c := rt.allocCompLocked()
	c.creationID = 42
	c.lastFlushGen = 9
	c.flushRuns = 3
	c.ownerDepth = 2
	c.state = stateDirty
	c.isMemo = true
	c.inQueue = true
	c.executing = true
	c.watchDone = true
	c.inlineDepUsed = true
	c.disposed.Store(true)
	c.nextOwnerComp = rt.compFreeHead
	rt.compFreeHead = c
	rt.compFreeLen++
	reused := rt.allocCompLocked()
	rt.mu.Unlock()

	if reused != c {
		t.Fatalf("allocCompLocked did not reuse free-list node")
	}
	if reused.creationID != 0 || reused.state != stateClean || reused.isMemo || reused.inQueue || reused.executing || reused.watchDone || reused.disposed.Load() {
		t.Fatalf("reused compNode was not reset: %+v", reused)
	}

	// Verify setDeferEffects holds initial Effect runs until disabled, then flushes them.
	sig := New(0)
	runs := 0
	rt.setDeferEffects(true)
	Effect(ctx, func(_ context.Context, tr *Track) {
		_ = sig.Get(tr)
		runs++
	})
	if runs != 0 {
		t.Fatalf("Effect ran while deferEffects=true: runs = %d, want 0", runs)
	}
	rt.setDeferEffects(false)
	if runs != 1 {
		t.Fatalf("Effect did not flush when deferEffects=false: runs = %d, want 1", runs)
	}

	// Verify Signal.DevKey returns the receiver and updates propagate to subscribers.
	if got := sig.DevKey("cover-sig"); got != sig {
		t.Fatal("sig.DevKey did not return receiver")
	}
	observed := 0
	WatchSync(ctx, func(tr *Track) {
		observed = sig.Get(tr)
	})
	sig.Set(2)
	if observed != 2 {
		t.Fatalf("subscriber observed = %d after sig.Set(2), want 2", observed)
	}
	child := NewChildOwner(root)
	if child.Depth() != root.Depth()+1 || child.Runtime() != rt {
		t.Fatalf("child owner metadata = (depth=%d, rt=%p), want (%d, %p)", child.Depth(), child.Runtime(), root.Depth()+1, rt)
	}
	var nilOwner *Owner
	if nilOwner.Depth() != 0 || nilOwner.Runtime() != nil {
		t.Fatal("nil owner returned non-zero metadata")
	}

	// Verify finishCheckDeps handles a disposed node cleanly.
	rt.mu.Lock()
	dc := rt.allocCompLocked()
	dc.state = stateDisposed
	dc.executing = true
	doneCh := make(chan struct{})
	dc.evalDone = doneCh
	rt.finishCheckDeps(dc)
	rt.mu.Unlock()
	select {
	case <-doneCh:
	default:
		t.Fatal("finishCheckDeps did not close evalDone")
	}
	if dc.executing {
		t.Fatal("finishCheckDeps left executing=true")
	}
}

func TestCoverInternalHeapPeek(t *testing.T) {
	// Verify compHeap.peek returns minimum element without popping.
	var h compHeap
	n1 := &compNode{ownerDepth: 2, creationID: 1}
	n2 := &compNode{ownerDepth: 1, creationID: 2}
	h.push(n1)
	h.push(n2)
	if got := h.peek(); got != n2 {
		t.Fatalf("compHeap.peek() = %+v, want depth-1 node", got)
	}
}

func TestCoverInternalTrackCleanupAndOwnerDisposeCleanup(t *testing.T) {
	ctx, root := NewRootContext(context.Background())
	// Track.OnCleanup ignores nil/untracked safely.
	Untracked().OnCleanup(func() { t.Fatal("untracked cleanup ran") })
	var nilTrack *Track
	nilTrack.OnCleanup(func() { t.Fatal("nil track cleanup ran") })

	// Owner.OnCleanup after dispose runs callback immediately.
	root.Dispose()
	ranAfterDispose := false
	root.OnCleanup(func() { ranAfterDispose = true })
	if !ranAfterDispose {
		t.Fatal("Owner.OnCleanup on disposed owner did not run immediately")
	}
	// WatchSync on disposed owner does not panic or invoke fn.
	WatchSync(ctx, func(*Track) { t.Fatal("WatchSync ran on disposed owner") })

	// Verify selectorKey internal depSource helpers report matching version.
	selCtx, selRoot := NewRootContext(context.Background())
	defer selRoot.Dispose()
	active := New(7)
	sel := NewSelector(selCtx, active.Get)
	var sk *selectorKey[int]
	WatchSync(selCtx, func(tr *Track) { _ = sel.IsSelected(tr, 7) })
	sel.mu.RLock()
	sk = sel.subs[7]
	sel.mu.RUnlock()
	if sk == nil {
		t.Fatal("expected selectorKey for 7")
	}
	v := sk.sourceVersion()
	if got := sk.ensureFreshLocked(nil, nil); got != v {
		t.Fatalf("ensureFreshLocked = %d, want %d", got, v)
	}
}

func TestCoverInternalMicrotaskDrainAndKeyedRowSubscribers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := NewRootContext(context.Background())
		defer root.Dispose()

		// Exercise microtaskQueue.drain concurrent waiter + idle queue reset.
		entered := make(chan struct{})
		release := make(chan struct{})
		ScheduleMicrotask(ctx, func() {
			close(entered)
			<-release
			// Reentrant flush inside drain must return immediately without deadlock.
			FlushMicrotasks(ctx)
		})
		flushDone := make(chan struct{})
		go func() {
			defer close(flushDone)
			FlushMicrotasks(ctx)
		}()
		<-entered

		waiterDone := make(chan struct{})
		go func() {
			defer close(waiterDone)
			FlushMicrotasks(ctx)
		}()
		synctest.Wait()
		close(release)
		<-flushDone
		<-waiterDone

		// Directly drain an empty queue to cover idle cleanup path.
		q := getOrCreateMicrotaskQueue(root.Runtime())
		q.mu.Lock()
		q.head = len(q.items)
		q.mu.Unlock()
		q.drain(true)
	})

	// Cover setRowVal with 0, 1, and multiple subscribers on KeyedList.UpdateKey.
	type item struct {
		id  int
		val string
	}
	ctx, root := NewRootContext(context.Background())
	defer root.Dispose()
	list := NewKeyedList([]item{{id: 1, val: "a"}, {id: 2, val: "b"}, {id: 3, val: "c"}}, func(x item) int { return x.id })
	v1, _, _ := list.RowRead(1)
	v2, _, _ := list.RowRead(2)
	s1a, s1b, s2 := 0, 0, 0
	WatchSync(ctx, func(tr *Track) { _ = v1.Get(tr); s1a++ })
	WatchSync(ctx, func(tr *Track) { _ = v1.Get(tr); s1b++ })
	WatchSync(ctx, func(tr *Track) { _ = v2.Get(tr); s2++ })

	// 0 subscribers, 1 subscriber, 2 subscribers.
	if !list.UpdateKey(3, func(x *item) { x.val = "c2" }) {
		t.Fatal("UpdateKey(3) returned false")
	}
	if !list.UpdateKey(2, func(x *item) { x.val = "b2" }) {
		t.Fatal("UpdateKey(2) returned false")
	}
	if !list.UpdateKey(1, func(x *item) { x.val = "a2" }) {
		t.Fatal("UpdateKey(1) returned false")
	}
	if s1a != 2 || s1b != 2 || s2 != 2 {
		t.Fatalf("subscriber runs = (%d, %d, %d), want (2, 2, 2)", s1a, s1b, s2)
	}
	// Missing key returns false.
	if list.UpdateKey(99, func(*item) {}) {
		t.Fatal("UpdateKey(99) returned true, want false")
	}
}
