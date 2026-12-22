package rx

import (
	"context"
	"runtime"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// Owner manages the synchronous lifetime, cleanups, and error boundary escalation of a reactive scope.
type Owner struct {
	rt             *Runtime
	parent         *Owner
	firstChild     *Owner
	nextSibling    *Owner
	prevSibling    *Owner
	compsHead      *compNode
	cleanups       []func()
	onError        func(error) bool
	stopAfterFunc  func() bool
	done           chan struct{}
	err            error
	inlineCtx      ownerContext
	mu             mutex
	depth          uint16
	pendingDispose bool
	// hooks records which per-owner queue cleanups are registered (hook* bits), guarded by the
	// owner lock. It sits in the padding after pendingDispose, so it adds no bytes to Owner.
	hooks         uint8
	disposed      atomicBool
	teardownDone  atomicBool
	inlineCtxUsed atomicBool
}

// Bits of Owner.hooks: a queue registers its one cleanup on an Owner the first time the
// Owner queues work, and never again, so the cleanup list does not grow per queue cycle.
const (
	hookMicrotask uint8 = 1 << iota
	hookAfterCommit
)

// markHooked sets bit in o.hooks and reports whether it was clear.
func (o *Owner) markHooked(bit uint8) bool {
	o.lock()
	first := o.hooks&bit == 0
	o.hooks |= bit
	o.unlock()
	return first
}

func (o *Owner) lock() {
	if o.rt != nil {
		o.rt.mu.Lock()
		return
	}
	o.mu.Lock()
}

func (o *Owner) unlock() {
	if o.rt != nil {
		o.rt.mu.Unlock()
		return
	}
	o.mu.Unlock()
}

// NewRootContext creates a new root *Owner backed by an isolated *Runtime (or parent's Runtime if present)
// and returns the derived context and root Owner.
func NewRootContext(parent context.Context) (context.Context, *Owner) {
	if parent == nil {
		parent = context.Background()
	}
	rt, ok := RuntimeFromContext(parent)
	if !ok || rt == nil {
		rt = NewRuntime()
	}
	o := &Owner{
		rt: rt,
	}
	if parent.Done() != nil {
		stop := context.AfterFunc(parent, o.Dispose)
		rt.mu.Lock()
		if o.disposed.Load() || o.pendingDispose {
			rt.mu.Unlock()
			stop()
		} else {
			o.stopAfterFunc = stop
			rt.mu.Unlock()
		}
	}
	if devhook.Enabled {
		devhook.RecordOwnerCreate(ownerDevID(o), 0, "root")
	}
	// NewRootContext already wired parent.Done() -> o.Dispose(), so use inlineCtx
	// directly without wrapping in cancelOwnerContext; Done() waits for o.teardownDone.
	o.inlineCtxUsed.Store(true)
	o.inlineCtx.owner = o
	o.inlineCtx.parent = parent
	return &o.inlineCtx, o
}

// NewChildOwner creates a synchronous child Owner under parent without spawning any goroutines.
func NewChildOwner(parent *Owner) *Owner {
	if parent == nil {
		return &Owner{rt: NewRuntime()}
	}
	child := &Owner{
		rt:     parent.rt,
		parent: parent,
		depth:  parent.depth + 1,
	}
	parent.lock()
	if parent.disposed.Load() {
		parent.unlock()
		child.disposed.Store(true)
		return child
	}
	if parent.firstChild != nil {
		parent.firstChild.prevSibling = child
		child.nextSibling = parent.firstChild
	}
	parent.firstChild = child
	parent.unlock()
	if devhook.Enabled {
		devhook.RecordOwnerCreate(ownerDevID(child), ownerDevID(parent), "child")
	}
	return child
}

// NewChild creates a synchronous child Owner under o.
func (o *Owner) NewChild() *Owner {
	return NewChildOwner(o)
}

// newChildOwners allocates a contiguous slab of n synchronous child Owners under parent
// in a single heap allocation and a single parent lock acquisition.
func newChildOwners(parent *Owner, n int) []Owner {
	if n <= 0 {
		return nil
	}
	slab := make([]Owner, n)
	if parent == nil {
		for i := range slab {
			slab[i].rt = NewRuntime()
		}
		return slab
	}
	rt := parent.rt
	childDepth := parent.depth + 1
	parent.lock()
	if parent.disposed.Load() {
		parent.unlock()
		for i := range slab {
			slab[i].rt = rt
			slab[i].parent = parent
			slab[i].depth = childDepth
			slab[i].disposed.Store(true)
		}
		return slab
	}
	for i := 0; i < n; i++ {
		c := &slab[i]
		c.rt = rt
		c.parent = parent
		c.depth = childDepth
		if i > 0 {
			c.nextSibling = &slab[i-1]
		} else {
			c.nextSibling = parent.firstChild
		}
		if i+1 < n {
			c.prevSibling = &slab[i+1]
		}
	}
	if parent.firstChild != nil {
		parent.firstChild.prevSibling = &slab[0]
	}
	parent.firstChild = &slab[n-1]
	parent.unlock()
	return slab
}

// Depth returns the tree depth of this Owner (0 for root).
func (o *Owner) Depth() uint16 {
	if o == nil {
		return 0
	}
	return o.depth
}

// Runtime returns the *Runtime associated with this Owner.
func (o *Owner) Runtime() *Runtime {
	if o == nil {
		return nil
	}
	return o.rt
}

// Disposed reports whether this Owner has been disposed.
func (o *Owner) Disposed() bool {
	return o == nil || o.disposed.Load()
}

// LiveChildCount reports the number of currently attached child Owners.
// The count is taken under the Runtime lock so leak checks see a consistent tree.
func (o *Owner) LiveChildCount() int {
	if o == nil {
		return 0
	}
	o.lock()
	defer o.unlock()
	n := 0
	for child := o.firstChild; child != nil; child = child.nextSibling {
		n++
	}
	return n
}

// OnCleanup registers fn to run synchronously in LIFO order when o is disposed.
func (o *Owner) OnCleanup(fn func()) {
	if o == nil || fn == nil {
		return
	}
	o.lock()
	if o.disposed.Load() {
		o.unlock()
		fn()
		return
	}
	o.cleanups = append(o.cleanups, fn)
	o.unlock()
	if devhook.Enabled {
		devhook.RecordOwnerCleanup(ownerDevID(o), "")
	}
}

// onTeardown registers fn to run after all other cleanups on o (at index 0 of
// o.cleanups, since cleanups execute in LIFO order) or immediately if o is
// already disposed.
func (o *Owner) onTeardown(fn func()) {
	if o == nil || fn == nil {
		return
	}
	o.lock()
	if o.disposed.Load() {
		o.unlock()
		fn()
		return
	}
	o.cleanups = append(o.cleanups, nil)
	copy(o.cleanups[1:], o.cleanups)
	o.cleanups[0] = fn
	o.unlock()
}

// SetErrorHandler attaches an error boundary handler to this Owner.
// Returning true indicates the error was handled and stops upward escalation.
func (o *Owner) SetErrorHandler(fn func(error) bool) {
	if o == nil {
		return
	}
	if fn != nil && o.rt != nil {
		o.rt.errorHandlers.Store(1)
	}
	o.lock()
	o.onError = fn
	o.unlock()
}

// ReportError escalates err up the Owner tree until a handler returns true.
func (o *Owner) ReportError(err error) bool {
	if err == nil {
		return false
	}
	for cur := o; cur != nil; cur = cur.parent {
		cur.lock()
		h := cur.onError
		cur.unlock()
		if h != nil && h(err) {
			return true
		}
	}
	return false
}

func (o *Owner) addComp(c *compNode) bool {
	o.lock()
	if o.disposed.Load() {
		o.unlock()
		c.state = stateDisposed
		c.disposed.Store(true)
		return false
	}
	c.nextOwnerComp = o.compsHead
	o.compsHead = c
	o.unlock()
	return true
}

func (o *Owner) doneChan() <-chan struct{} {
	if o.teardownDone.Load() {
		return closedChan
	}
	o.lock()
	defer o.unlock()
	if o.teardownDone.Load() {
		return closedChan
	}
	if o.done == nil {
		o.done = make(chan struct{})
	}
	return o.done
}

type disposeItem struct {
	owner         *Owner
	stopAfterFunc func() bool
	compsToFinish *compNode
	cleanups      []func()
	// compPending is 1 + the number of cleanups of the computation being finished that
	// have not run yet; 0 means that computation has not been started.
	compPending int
}

func disposeCompsLocked(head *compNode) *compNode {
	var finishHead, finishTail *compNode
	for c := head; c != nil; {
		next := c.nextOwnerComp
		c.nextOwnerComp = nil
		if c.disposeLocked() {
			if finishTail != nil {
				finishTail.nextOwnerComp = c
			} else {
				finishHead = c
			}
			finishTail = c
		}
		c = next
	}
	return finishHead
}

// markDisposedLocked flags o as disposed; o.mu (or the runtime lock) must be held.
func (o *Owner) markDisposedLocked() {
	if o.err == nil {
		o.err = context.Canceled
	}
	o.disposed.Store(true)
	if devhook.Enabled {
		// Every owner of a disposed subtree leaves the dev registries, not only the root of the call.
		devhook.RecordOwnerDispose(ownerDevID(o))
	}
}

// takeDisposeItemLocked detaches everything o still has to tear down.
func (o *Owner) takeDisposeItemLocked() disposeItem {
	it := disposeItem{
		owner:         o,
		stopAfterFunc: o.stopAfterFunc,
		compsToFinish: disposeCompsLocked(o.compsHead),
		cleanups:      o.cleanups,
	}
	o.stopAfterFunc = nil
	o.compsHead = nil
	o.cleanups = nil
	return it
}

func collectDisposeLocked(cur *Owner, rt *Runtime, td *teardown) {
	if cur == nil || cur.disposed.Load() {
		return
	}
	cur.markDisposedLocked()

	firstChild := cur.firstChild
	cur.firstChild = nil
	for child := firstChild; child != nil; {
		next := child.nextSibling
		child.prevSibling = nil
		child.nextSibling = nil
		if rt == nil {
			child.mu.Lock()
			collectDisposeLocked(child, nil, td)
			child.mu.Unlock()
		} else {
			collectDisposeLocked(child, rt, td)
		}
		child = next
	}
	td.items = append(td.items, cur.takeDisposeItemLocked())
}

// Dispose synchronously tears down o, all descendant Owners, reactive computations,
// and registered cleanups in LIFO order. If called while its Runtime is inside
// BeginMount..EndMount, teardown is deferred until EndMount finishes.
func (o *Owner) Dispose() {
	if o == nil {
		return
	}
	rt := o.rt
	o.lock()
	if o.disposed.Load() {
		o.unlock()
		return
	}
	if rt != nil && rt.mounting > 0 {
		if !o.pendingDispose {
			o.pendingDispose = true
			rt.pendingDispose = append(rt.pendingDispose, o)
		}
		o.unlock()
		return
	}

	// Unlink from parent sibling list.
	if o.parent != nil {
		if rt == nil {
			o.mu.Unlock()
			o.parent.mu.Lock()
			if o.prevSibling != nil {
				o.prevSibling.nextSibling = o.nextSibling
			} else if o.parent.firstChild == o {
				o.parent.firstChild = o.nextSibling
			}
			if o.nextSibling != nil {
				o.nextSibling.prevSibling = o.prevSibling
			}
			o.prevSibling = nil
			o.nextSibling = nil
			o.parent.mu.Unlock()
			o.mu.Lock()
			if o.disposed.Load() {
				o.mu.Unlock()
				return
			}
		} else {
			if o.prevSibling != nil {
				o.prevSibling.nextSibling = o.nextSibling
			} else if o.parent.firstChild == o {
				o.parent.firstChild = o.nextSibling
			}
			if o.nextSibling != nil {
				o.nextSibling.prevSibling = o.prevSibling
			}
			o.prevSibling = nil
			o.nextSibling = nil
		}
	}

	if o.firstChild == nil {
		// A leaf owner is the common case: its single item lives on the stack, which an
		// append inside collectDisposeLocked would force onto the heap (td must not be
		// shared with that call either).
		var one [1]disposeItem
		var td teardown
		o.markDisposedLocked()
		if o.stopAfterFunc == nil && o.compsHead == nil && len(o.cleanups) == 0 {
			// Nothing can panic: skip the drain and its defer.
			o.unlock()
			o.markTornDown()
			return
		}
		one[0] = o.takeDisposeItemLocked()
		td.items = one[:]
		o.unlock()
		td.run()
		return
	}
	var td teardown
	collectDisposeLocked(o, rt, &td)
	o.unlock()
	td.run()
}

// teardown walks disposeItems: the owners collected by one Owner.Dispose call, or the single
// pseudo-item of compNode.runCleanups and compNode.finishDispose.
type teardown struct {
	items []disposeItem
}

// run executes the walk. It is the only panic boundary of Owner.Dispose, however many
// owners and cleanups the subtree holds: a panic in any callback resumes the walk after it
// while the panic unwinds, so every cleanup of every owner runs exactly once and every
// owner is still marked torn down.
//
// The walk's cursor is the data itself: a stop func is cleared, a cleanup is popped, a
// computation is unlinked once it is released and a finished item is dropped before the walk
// moves on, so a re-entered walk continues with the next unit of work.
//
//go:noinline
func (td *teardown) run() {
	drain(func() {
		for len(td.items) > 0 {
			it := &td.items[0]
			if stop := it.stopAfterFunc; stop != nil {
				it.stopAfterFunc = nil
				stop()
			}
			for c := it.compsToFinish; c != nil; c = it.compsToFinish {
				// c stays the list head until it is released. Only the cleanups it holds now
				// run: compPending counts them down, so one registered on c's Track while it
				// is torn down (the stale-Track guard is compiled out of production builds)
				// neither runs in this pass nor extends it. Dropping the list afterwards keeps
				// such a stale cleanup from surviving on a node that is pooled and reused.
				if it.compPending == 0 {
					it.compPending = len(c.cleanups) + 1
				}
				for it.compPending > 1 {
					it.compPending--
					c.cleanups[it.compPending-1]()
				}
				it.compPending = 0
				c.cleanups = c.cleanups[:0]
				c.releaseDisposed()
				if it.owner == nil {
					// finishDispose's single computation: it may still be on a list.
					it.compsToFinish = nil
					break
				}
				it.compsToFinish = c.nextOwnerComp
				c.nextOwnerComp = nil
				if runtime.GOOS == "js" && !c.isMemo && !c.inQueue {
					if rt := c.rt; rt != nil && rt.compFreeLen < maxCompFreeList &&
						len(rt.inbox) == 0 && len(rt.deferred) == 0 && len(rt.foreignDirty) == 0 {
						c.nextOwnerComp = rt.compFreeHead
						rt.compFreeHead = c
						rt.compFreeLen++
					}
				}
			}
			for f := popLIFO(&it.cleanups); f != nil; f = popLIFO(&it.cleanups) {
				f()
			}
			if it.owner != nil {
				it.owner.markTornDown()
			}
			td.items = td.items[1:]
		}
	})
}

// markTornDown sets teardownDone and closes the Done channel. It runs without o.mu held.
func (o *Owner) markTornDown() {
	o.lock()
	o.teardownDone.Store(true)
	done := o.done
	o.unlock()
	if done != nil {
		close(done)
	}
}
