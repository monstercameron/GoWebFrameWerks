package rx

import (
	"context"
	"slices"
	"testing"
)

func TestUnitCompHeapOrderAndTransitions(t *testing.T) {
	t.Parallel()

	var h compHeap
	if got := h.len(); got != 0 {
		t.Fatalf("got empty len=%v, want 0", got)
	}

	n := func(depth uint16, id uint64) *compNode {
		return &compNode{ownerDepth: depth, creationID: id}
	}

	// Ascending fast path (sorted=true).
	h.push(n(0, 1))
	h.push(n(0, 2))
	h.push(n(1, 1))
	if !h.sorted {
		t.Fatal("got sorted=false after ascending pushes, want true")
	}
	if got := h.peek().creationID; got != 1 {
		t.Fatalf("got peek creationID=%v, want 1", got)
	}

	// Pop one so head > 0, then push smaller element to trigger compaction + heap transition.
	first := h.pop()
	if first.ownerDepth != 0 || first.creationID != 1 {
		t.Fatalf("got first=(%d,%d), want (0,1)", first.ownerDepth, first.creationID)
	}
	h.push(n(0, 0))
	h.push(n(2, 5))
	h.push(n(1, 0))
	h.push(n(0, 3))
	if h.sorted {
		t.Fatal("got sorted=true after out-of-order push, want false")
	}

	var got [][2]uint64
	for h.len() > 0 {
		c := h.pop()
		got = append(got, [2]uint64{uint64(c.ownerDepth), c.creationID})
	}
	want := [][2]uint64{{0, 0}, {0, 2}, {0, 3}, {1, 0}, {1, 1}, {2, 5}}
	if !slices.Equal(got, want) {
		t.Fatalf("got heap pop order %v, want %v", got, want)
	}
	if !h.sorted {
		t.Fatal("got sorted=false after draining heap, want true")
	}
}

func TestUnitAtomicAndLockWrappers(t *testing.T) {
	t.Parallel()

	var u64 atomicUint64
	u64.Store(10)
	if got := u64.Add(5); got != 15 || u64.Load() != 15 {
		t.Fatalf("got atomicUint64=(%v,%v), want (15,15)", got, u64.Load())
	}

	var i64 atomicInt64
	i64.Store(-3)
	if got := i64.Add(10); got != 7 || i64.Load() != 7 {
		t.Fatalf("got atomicInt64=(%v,%v), want (7,7)", got, i64.Load())
	}

	var i32 atomicInt32
	i32.Store(2)
	if got := i32.Add(-5); got != -3 || i32.Load() != -3 {
		t.Fatalf("got atomicInt32=(%v,%v), want (-3,-3)", got, i32.Load())
	}

	var b atomicBool
	if !b.CompareAndSwap(false, true) || !b.Load() {
		t.Fatal("got CAS(false,true) failed, want true")
	}
	if b.CompareAndSwap(false, true) {
		t.Fatal("got duplicate CAS(false,true)=true, want false")
	}
	b.Store(false)
	if b.Load() {
		t.Fatal("got b.Load()=true after Store(false), want false")
	}

	var p atomicPointer[int]
	v1, v2 := 1, 2
	p.Store(&v1)
	if got := p.Load(); got != &v1 {
		t.Fatalf("got p.Load()=%p, want %p", got, &v1)
	}
	if prev := p.Swap(&v2); prev != &v1 || p.Load() != &v2 {
		t.Fatalf("got Swap=(%p,%p), want (%p,%p)", prev, p.Load(), &v1, &v2)
	}

	var mu mutex
	mu.Lock()
	mu.Unlock()

	var rw rwMutex
	rw.RLock()
	rw.RUnlock()
	rw.Lock()
	rw.Unlock()
}

func TestUnitMemoCoreRemoveSubEdges(t *testing.T) {
	t.Parallel()

	var core memoCore
	e1, e2, e3 := &depEdge{}, &depEdge{}, &depEdge{}
	core.addSub(e1)
	core.addSub(e2)
	core.addSub(e3)

	// Remove middle.
	core.removeSub(e2)
	if core.subsHead != e1 || core.subsTail != e3 || e1.nextSub != e3 || e3.prevSub != e1 {
		t.Fatalf("middle remove corrupted list: head=%p tail=%p", core.subsHead, core.subsTail)
	}
	// Removing already-removed edge is a safe no-op.
	core.removeSub(e2)
	// Remove head.
	core.removeSub(e1)
	if core.subsHead != e3 || core.subsTail != e3 {
		t.Fatalf("head remove corrupted list: head=%p tail=%p", core.subsHead, core.subsTail)
	}
	// Remove tail (single remaining).
	core.removeSub(e3)
	if core.subsHead != nil || core.subsTail != nil {
		t.Fatalf("last remove left non-nil pointers: head=%p tail=%p", core.subsHead, core.subsTail)
	}
}

func TestUnitMicrotaskQueueCleanupAndRemoval(t *testing.T) {
	t.Parallel()

	ctx, root := NewRootContext(context.Background())
	rt := root.Runtime()

	// Populate the queue directly without arming the wall-clock auto-drain timer
	// so this test is 100% deterministic under heavy CPU contention.
	q := getOrCreateMicrotaskQueue(rt)
	q.mu.Lock()
	q.items = append(q.items, &microtaskItem{ctx: ctx, owner: root, fn: func() {}})
	q.mu.Unlock()
	root.OnCleanup(func() {
		cancelMicrotasksForOwner(q, root)
	})

	if lookupMicrotaskQueue(rt) == nil {
		t.Fatal("got lookupMicrotaskQueue(rt)=nil while pending, want non-nil")
	}

	// removeMicrotaskQueueIfIdle must NOT remove a queue with pending items.
	removeMicrotaskQueueIfIdle(rt, q)
	if lookupMicrotaskQueue(rt) == nil {
		t.Fatal("got lookupMicrotaskQueue(rt)=nil while queue still has pending items, want non-nil")
	}

	root.Dispose()
	if lookupMicrotaskQueue(rt) != nil {
		t.Fatal("got lookupMicrotaskQueue(rt)!=nil after owner dispose cancelled only item, want nil")
	}
}
