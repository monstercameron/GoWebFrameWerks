// Package rx implements GoWebFrameWerks's fine-grained, glitch-free
// 2-phase push-pull reactivity engine, synchronous intrusive Owner tree,
// KeyedList, async Resource/Action primitives, and scoped context DI.
package rx

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

const (
	maxFlushIterations = 100
	compSlabSize       = 64
)

func init() {
	rxinternal.Register(rxinternal.Hooks{
		NewChildOwners: func(parent any, n int) any {
			o, _ := parent.(*Owner)
			return newChildOwners(o, n)
		},
		WatchWithOwner: func(owner any, fn any) {
			o, _ := owner.(*Owner)
			f, _ := fn.(func(*Track))
			watchWithOwner(o, f)
		},
		WatchRunnerWithOwner: func(owner any, r rxinternal.Runner) {
			o, _ := owner.(*Owner)
			watchRunnerWithOwner(o, r)
		},
		SetAfterFlush: func(rt any, fn func()) {
			r, _ := rt.(*Runtime)
			r.setAfterFlush(fn)
		},
		BeginMount: func(rt any) {
			r, _ := rt.(*Runtime)
			r.beginMount()
		},
		EndMount: func(rt any) {
			r, _ := rt.(*Runtime)
			r.endMount()
		},
		DeferEffects: func(rt any, deferMode bool) {
			r, _ := rt.(*Runtime)
			r.setDeferEffects(deferMode)
		},
		SetBootData: func(rt any, key string, raw []byte) {
			r, _ := rt.(*Runtime)
			r.setBootData(key, raw)
		},
		BootData: func(rt any, key string) ([]byte, bool) {
			r, _ := rt.(*Runtime)
			return r.takeBootData(key)
		},
	})
}

var closedChan = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

type ownerContextKey struct{}

// Getter is the canonical reactive prop type accepting Signal.Get, Memo.Get, or closures.
type Getter[T any] = func(t *Track) T

// Read is a read-only reactive value source.
type Read[T any] interface {
	Get(t *Track) T
	Peek() T
}

// Codec is the minimal zero-reflection serialization interface shared across rx, rpc, and parallel.
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, dst any) error
}

// TypedCodec is a type-safe generic codec interface.
type TypedCodec[T any] interface {
	Encode(v T) ([]byte, error)
	Decode(data []byte) (T, error)
}

type constRead[T any] struct {
	v T
}

func (c constRead[T]) Get(_ *Track) T { return c.v }
func (c constRead[T]) Peek() T        { return c.v }

// Const wraps a static value as a zero-allocation Read[T].
func Const[T any](v T) Read[T] {
	return constRead[T]{v: v}
}

var untrackedSentinel = Track{untracked: true}

// Untracked returns a zero-allocation sentinel *Track for untracked or SSR reads.
func Untracked() *Track {
	return &untrackedSentinel
}

// Track is a generation-stamped dependency tracking token passed into reactive closures.
type Track struct {
	node      *compNode
	gen       uint32
	untracked bool
	owner     *Owner
	rt        *Runtime
}

// OnCleanup registers fn to run before the next re-execution of this computation
// and when its owning scope is disposed.
func (t *Track) OnCleanup(fn func()) {
	if fn == nil || t == nil || t == &untrackedSentinel || t.untracked || t.node == nil {
		return
	}
	if !isProduction && t.node.gen != t.gen {
		panic(errcode.New(errcode.RXStaleTrack, "", nil))
	}
	t.node.cleanups = append(t.node.cleanups, fn)
}

// Owner returns the *Owner associated with this Track, if any.
func (t *Track) Owner() *Owner {
	if t == nil {
		return nil
	}
	return t.owner
}

// Runtime returns the *Runtime associated with this Track, if any.
func (t *Track) Runtime() *Runtime {
	if t == nil {
		return nil
	}
	return t.rt
}

// Runtime isolates all reactive queues, batching, and boot data per app mount or SSR request.
type Runtime struct {
	mu             mutex
	nextID         atomicUint64
	batchDepth     int
	flushing       bool
	evaluating     int
	flushGen       uint64
	mounting       int
	deferEffects   bool
	didFlush       bool
	afterFlush     func()
	deferred       []*compNode
	inbox          []*compNode
	pendingDispose []*Owner
	queue          compHeap
	foreignDirty   []*compNode
	bootData       map[string][]byte
	compSlab       []compNode
	compSlabIdx    int
}

func (rt *Runtime) allocCompLocked() *compNode {
	if rt.compSlabIdx >= len(rt.compSlab) {
		rt.compSlab = make([]compNode, compSlabSize)
		rt.compSlabIdx = 0
	}
	c := &rt.compSlab[rt.compSlabIdx]
	rt.compSlabIdx++
	return c
}

// NewRuntime creates a new isolated reactive Runtime.
func NewRuntime() *Runtime {
	return &Runtime{}
}

// setAfterFlush registers an optional callback invoked outside the Runtime lock
// right after a reactive flush finishes draining pending computations.
func (rt *Runtime) setAfterFlush(fn func()) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.afterFlush = fn
	rt.mu.Unlock()
}

// beginMount defers rx.Effect executions and asynchronous Owner disposals until endMount is called.
func (rt *Runtime) beginMount() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.mounting++
	rt.deferEffects = true
	rt.mu.Unlock()
}

// endMount enables immediate/batched rx.Effect execution, applies any deferred Owner
// disposals, and flushes any deferred effects.
func (rt *Runtime) endMount() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	if rt.mounting > 0 {
		rt.mounting--
	}
	if rt.mounting > 0 {
		rt.mu.Unlock()
		return
	}
	rt.deferEffects = false
	pending := rt.pendingDispose
	rt.pendingDispose = nil
	for _, po := range pending {
		po.pendingDispose = false
	}
	deferred := rt.deferred
	rt.deferred = nil
	if len(pending) > 0 {
		rt.mu.Unlock()
		for _, po := range pending {
			po.Dispose()
		}
		rt.mu.Lock()
		if rt.mounting > 0 {
			if len(deferred) > 0 {
				rt.deferred = append(rt.deferred, deferred...)
			}
			rt.mu.Unlock()
			return
		}
	}
	func() {
		defer rt.unlockAndNotify()
		for _, c := range deferred {
			if !c.disposed.Load() && c.state != stateDisposed && !c.inQueue {
				c.inQueue = true
				rt.queue.push(c)
			}
		}
		if rt.batchDepth == 0 && !rt.flushing && rt.evaluating == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
			rt.flushLocked()
		}
	}()
}

// setDeferEffects toggles post-mount effect deferral mode without blocking Owner.Dispose.
func (rt *Runtime) setDeferEffects(deferMode bool) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.deferEffects = deferMode
	if !deferMode {
		deferred := rt.deferred
		rt.deferred = nil
		for _, c := range deferred {
			if !c.disposed.Load() && c.state != stateDisposed && !c.inQueue {
				c.inQueue = true
				rt.queue.push(c)
			}
		}
		if rt.batchDepth == 0 && !rt.flushing && rt.evaluating == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
			rt.flushLocked()
		}
	}
	rt.unlockAndNotify()
}

// setBootData stores serialized hydration payload for a Resource SSR key.
func (rt *Runtime) setBootData(key string, raw []byte) {
	if rt == nil || key == "" {
		return
	}
	rt.mu.Lock()
	if rt.bootData == nil {
		rt.bootData = make(map[string][]byte)
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	rt.bootData[key] = cp
	rt.mu.Unlock()
}

// takeBootData retrieves and consumes serialized hydration payload for a Resource SSR key.
func (rt *Runtime) takeBootData(key string) ([]byte, bool) {
	if rt == nil || key == "" {
		return nil, false
	}
	rt.mu.Lock()
	raw, ok := rt.bootData[key]
	if ok {
		delete(rt.bootData, key)
	}
	rt.mu.Unlock()
	return raw, ok
}

// Flush synchronously drains all pending reactive computations in this Runtime.
func (rt *Runtime) Flush() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	defer rt.unlockAndNotify()
	if !rt.flushing && rt.evaluating == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
		rt.flushLocked()
	}
}

// Batch defers reactive flushing until the outermost Batch returns.
func (rt *Runtime) Batch(fn func()) {
	if fn == nil {
		return
	}
	if rt == nil {
		fn()
		return
	}
	rt.mu.Lock()
	rt.batchDepth++
	rt.mu.Unlock()

	defer rt.endBatch()
	fn()
}

func (rt *Runtime) endBatch() {
	rt.mu.Lock()
	defer rt.unlockAndNotify()
	rt.batchDepth--
	if rt.batchDepth == 0 && !rt.flushing && rt.evaluating == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
		rt.flushLocked()
	}
}

func (rt *Runtime) nextCreationID() uint64 {
	return rt.nextID.Add(1)
}

func (rt *Runtime) takeForeignLocked() []*compNode {
	if len(rt.foreignDirty) == 0 {
		return nil
	}
	f := rt.foreignDirty
	rt.foreignDirty = nil
	return f
}

func (rt *Runtime) unlockAndNotify() {
	foreign := rt.takeForeignLocked()
	var afterFlush func()
	if rt.didFlush {
		rt.didFlush = false
		afterFlush = rt.afterFlush
	}
	rt.mu.Unlock()
	if len(foreign) > 0 {
		notifySubscribersMultiRT(foreign)
	}
	if afterFlush != nil {
		afterFlush()
	}
}

func (rt *Runtime) drainInboxLocked() {
	for len(rt.inbox) > 0 {
		n := len(rt.inbox)
		for i := 0; i < n; i++ {
			c := rt.inbox[i]
			rt.inbox[i] = nil
			markDirtyLocked(rt, c, stateDirty)
		}
		if len(rt.inbox) == n {
			rt.inbox = rt.inbox[:0]
			break
		}
		copy(rt.inbox, rt.inbox[n:])
		rt.inbox = rt.inbox[:len(rt.inbox)-n]
	}
}

func (rt *Runtime) finishCheckDeps(c *compNode) {
	c.executing = false
	if c.state == stateDisposed {
		c.gen++
		rt.mu.Unlock()
		defer rt.mu.Lock()
		c.finishDispose()
	}
}

func (rt *Runtime) checkDepsLocked(c *compNode) bool {
	c.executing = true
	defer rt.finishCheckDeps(c)
	return c.depsChangedLocked(rt)
}

func (rt *Runtime) finishRunComp(c *compNode) {
	rt.mu.Lock()
	c.executing = false
	if c.state == stateDisposed {
		c.gen++
		rt.mu.Unlock()
		defer rt.mu.Lock()
		c.finishDispose()
	}
}

func (rt *Runtime) runCompLocked(c *compNode) {
	c.executing = true
	rt.mu.Unlock()
	defer rt.finishRunComp(c)
	c.execute()
}

func (rt *Runtime) flushLocked() {
	if rt.flushing {
		return
	}
	rt.flushing = true
	var startMs float64
	var flushed int
	if devhook.Enabled {
		startMs = devhook.NowMs()
	}
	defer func() {
		rt.flushing = false
		if devhook.Enabled && flushed > 0 {
			rt.mu.Unlock()
			defer rt.mu.Lock()
			devhook.TraceSpan("Reactivity", "rx.Flush", "primary", startMs, strconv.Itoa(flushed)+" computations")
		}
	}()

	rt.flushGen++
	gen := rt.flushGen
	ran := false
	for rt.queue.len() > 0 || len(rt.inbox) > 0 {
		ran = true
		if len(rt.inbox) > 0 {
			rt.drainInboxLocked()
			if rt.queue.len() == 0 {
				continue
			}
		}
		c := rt.queue.pop()
		c.inQueue = false
		if c.state == stateDisposed || c.executing {
			continue
		}
		if c.lastFlushGen == gen {
			c.flushRuns++
			if c.flushRuns > maxFlushIterations {
				// Clear remaining queue so subsequent panics/recoveries start clean.
				for rt.queue.len() > 0 {
					rem := rt.queue.pop()
					rem.inQueue = false
				}
				rt.inbox = rt.inbox[:0]
				panic(errcode.New(errcode.RXCycle, "", nil))
			}
		} else {
			c.lastFlushGen = gen
			c.flushRuns = 1
		}
		if c.state == stateCheck {
			if !rt.checkDepsLocked(c) {
				if c.state == stateCheck {
					c.state = stateClean
				}
				continue
			}
			if c.state == stateDisposed {
				continue
			}
			c.state = stateDirty
		}
		if c.state == stateDirty {
			c.state = stateClean
			if devhook.Enabled {
				flushed++
			}
			rt.runCompLocked(c)
		}
	}
	if ran {
		rt.didFlush = true
	}
}

// Owner manages the synchronous lifetime, cleanups, and error boundary escalation of a reactive scope.
type Owner struct {
	rt             *Runtime
	parent         *Owner
	firstChild     *Owner
	nextSibling    *Owner
	prevSibling    *Owner
	depth          uint16
	mu             mutex
	cleanups       []func()
	compsHead      *compNode
	onError        func(error) bool
	stopAfterFunc  func() bool
	pendingDispose bool
	disposed       atomicBool
	teardownDone   atomicBool
	done           chan struct{}
	err            error
	inlineCtx      ownerContext
	inlineCtxUsed  atomicBool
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
	return WithOwner(parent, o), o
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
}

// SetErrorHandler attaches an error boundary handler to this Owner.
// Returning true indicates the error was handled and stops upward escalation.
func (o *Owner) SetErrorHandler(fn func(error) bool) {
	if o == nil {
		return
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

func finishDisposeComps(head *compNode) {
	for c := head; c != nil; {
		next := c.nextOwnerComp
		c.nextOwnerComp = nil
		c.finishDispose()
		c = next
	}
}

func collectDisposeLocked(cur *Owner, rt *Runtime, items *[]disposeItem) {
	if cur == nil || cur.disposed.Load() {
		return
	}
	if cur.err == nil {
		cur.err = context.Canceled
	}
	cur.disposed.Store(true)

	firstChild := cur.firstChild
	cur.firstChild = nil
	for child := firstChild; child != nil; {
		next := child.nextSibling
		child.prevSibling = nil
		child.nextSibling = nil
		if rt == nil {
			child.mu.Lock()
			collectDisposeLocked(child, nil, items)
			child.mu.Unlock()
		} else {
			collectDisposeLocked(child, rt, items)
		}
		child = next
	}

	stop := cur.stopAfterFunc
	cur.stopAfterFunc = nil
	compsHead := cur.compsHead
	cur.compsHead = nil
	cleanups := cur.cleanups
	cur.cleanups = nil

	*items = append(*items, disposeItem{
		owner:         cur,
		stopAfterFunc: stop,
		compsToFinish: disposeCompsLocked(compsHead),
		cleanups:      cleanups,
	})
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
		if o.err == nil {
			o.err = context.Canceled
		}
		o.disposed.Store(true)
		stop := o.stopAfterFunc
		o.stopAfterFunc = nil
		compsHead := o.compsHead
		o.compsHead = nil
		cleanups := o.cleanups
		o.cleanups = nil
		compsToFinish := disposeCompsLocked(compsHead)
		o.unlock()

		if stop != nil {
			stop()
		}
		finishDisposeComps(compsToFinish)
		for j := len(cleanups) - 1; j >= 0; j-- {
			cleanups[j]()
		}
		o.lock()
		o.teardownDone.Store(true)
		done := o.done
		o.unlock()
		if done != nil {
			close(done)
		}
		return
	}

	var items []disposeItem
	collectDisposeLocked(o, rt, &items)
	o.unlock()

	for i := range items {
		it := &items[i]
		if it.stopAfterFunc != nil {
			it.stopAfterFunc()
		}
		finishDisposeComps(it.compsToFinish)
		for j := len(it.cleanups) - 1; j >= 0; j-- {
			it.cleanups[j]()
		}
		it.owner.lock()
		it.owner.teardownDone.Store(true)
		done := it.owner.done
		it.owner.unlock()
		if done != nil {
			close(done)
		}
	}
}

type ownerContext struct {
	owner  *Owner
	parent context.Context
}

func (c *ownerContext) Deadline() (time.Time, bool) {
	if c.parent != nil {
		return c.parent.Deadline()
	}
	return time.Time{}, false
}

func (c *ownerContext) Done() <-chan struct{} {
	return c.owner.doneChan()
}

func (c *ownerContext) Err() error {
	if c.owner.disposed.Load() {
		if c.owner.err != nil {
			return c.owner.err
		}
		return context.Canceled
	}
	if c.parent != nil {
		return c.parent.Err()
	}
	return nil
}

func (c *ownerContext) Value(key any) any {
	if key == (ownerContextKey{}) {
		return c.owner
	}
	if c.parent != nil {
		return c.parent.Value(key)
	}
	return nil
}

// WithOwner returns a context.Context backed by o while preserving parent deadlines and values.
func WithOwner(ctx context.Context, o *Owner) context.Context {
	if o == nil {
		return ctx
	}
	if o.inlineCtxUsed.CompareAndSwap(false, true) {
		o.inlineCtx.owner = o
		o.inlineCtx.parent = ctx
		return &o.inlineCtx
	}
	return &ownerContext{
		owner:  o,
		parent: ctx,
	}
}

// OwnerFromContext extracts the active *Owner from ctx, if any.
func OwnerFromContext(ctx context.Context) (*Owner, bool) {
	if ctx == nil {
		return nil, false
	}
	o, ok := ctx.Value(ownerContextKey{}).(*Owner)
	return o, ok && o != nil
}

// RuntimeFromContext extracts the active *Runtime from ctx, if any.
func RuntimeFromContext(ctx context.Context) (*Runtime, bool) {
	o, ok := OwnerFromContext(ctx)
	if !ok || o.rt == nil {
		return nil, false
	}
	return o.rt, true
}

func mustOwner(ctx context.Context) *Owner {
	o, ok := OwnerFromContext(ctx)
	if !ok {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	return o
}

// OnCleanup registers fn to run when the Owner in ctx is disposed.
func OnCleanup(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	o, ok := OwnerFromContext(ctx)
	if !ok {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	o.OnCleanup(fn)
}

// Batch defers reactive flushes on ctx's *Runtime until the outermost Batch exits.
func Batch(ctx context.Context, fn func()) {
	rt, _ := RuntimeFromContext(ctx)
	rt.Batch(fn)
}

// Flush synchronously drains all pending reactive updates on ctx's *Runtime.
func Flush(ctx context.Context) {
	rt, _ := RuntimeFromContext(ctx)
	rt.Flush()
}

// WatchSync creates an immediate, synchronous reactive computation bound to ctx's Owner.
// Unlike Effect (which runs post-mount with a fresh child effCtx and is skipped during SSR),
// WatchSync executes immediately during render/mount and re-runs synchronously in
// deterministic (ownerDepth, creationID) order whenever its tracked dependencies change.
func WatchSync(ctx context.Context, fn func(t *Track)) {
	if fn == nil {
		return
	}
	watchWithOwner(mustOwner(ctx), fn)
}

func (rt *Runtime) finishWatch(c *compNode) {
	panicked := !c.watchDone
	rt.mu.Lock()
	defer rt.unlockAndNotify()
	rt.evaluating--
	c.executing = false
	if c.state == stateDisposed {
		c.gen++
		rt.mu.Unlock()
		func() {
			defer rt.mu.Lock()
			c.finishDispose()
		}()
		if panicked && rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
			rt.flushLocked()
		}
		return
	}
	if !panicked && c.state != stateClean && !c.inQueue {
		c.inQueue = true
		rt.queue.push(c)
	}
	if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
		rt.flushLocked()
	}
}

// watchWithOwner creates a synchronous reactive computation bound directly to owner,
// skipping context-chain lookup when the caller already holds *Owner.
func watchWithOwner(owner *Owner, fn func(t *Track)) {
	if fn == nil {
		return
	}
	if owner == nil {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	if owner.Disposed() {
		return
	}
	rt := owner.rt
	rt.mu.Lock()
	if owner.disposed.Load() {
		rt.mu.Unlock()
		return
	}
	c := rt.allocCompLocked()
	c.rt = rt
	c.owner = owner
	c.ownerDepth = owner.depth
	c.creationID = rt.nextCreationID()
	c.state = stateClean
	c.runFn = fn
	c.nextOwnerComp = owner.compsHead
	owner.compsHead = c
	c.executing = true
	rt.evaluating++
	rt.mu.Unlock()

	c.watchDone = false
	defer rt.finishWatch(c)
	c.execute()
	c.watchDone = true
}

// watchRunnerWithOwner creates a zero-closure synchronous reactive computation bound directly to owner.
func watchRunnerWithOwner(owner *Owner, r rxinternal.Runner) {
	if r == nil {
		return
	}
	if owner == nil {
		panic(errcode.New(errcode.RXNoOwner, "", nil))
	}
	if owner.Disposed() {
		return
	}
	rt := owner.rt
	rt.mu.Lock()
	if owner.disposed.Load() {
		rt.mu.Unlock()
		return
	}
	c := rt.allocCompLocked()
	c.rt = rt
	c.owner = owner
	c.ownerDepth = owner.depth
	c.creationID = rt.nextCreationID()
	c.state = stateClean
	c.runner = r
	c.nextOwnerComp = owner.compsHead
	owner.compsHead = c
	c.executing = true
	rt.evaluating++
	rt.mu.Unlock()

	c.watchDone = false
	defer rt.finishWatch(c)
	c.execute()
	c.watchDone = true
}

// Effect schedules a post-mount reactive side effect bound to ctx's Owner.
// Unlike WatchSync (which runs immediately and synchronously), Effect is deferred
// until mount completes, skipped during SSR, and receives a fresh child Owner context
// (effCtx) whose previous run is disposed before the next run and upon parent disposal.
func Effect(ctx context.Context, fn func(effCtx context.Context, t *Track)) {
	if fn == nil {
		return
	}
	o := mustOwner(ctx)
	if o.Disposed() {
		return
	}
	rt := o.rt
	var effOwner *Owner

	rt.mu.Lock()
	defer rt.unlockAndNotify()
	if o.disposed.Load() {
		return
	}
	c := rt.allocCompLocked()
	c.rt = rt
	c.owner = o
	c.ownerDepth = o.depth
	c.creationID = rt.nextCreationID()
	c.state = stateDirty
	c.runFn = func(t *Track) {
		if effOwner != nil {
			effOwner.Dispose()
			effOwner = nil
		}
		effOwner = NewChildOwner(o)
		effCtx := WithOwner(ctx, effOwner)
		fn(effCtx, t)
	}
	o.cleanups = append(o.cleanups, func() {
		if effOwner != nil {
			effOwner.Dispose()
			effOwner = nil
		}
	})
	c.nextOwnerComp = o.compsHead
	o.compsHead = c
	if rt.deferEffects {
		rt.deferred = append(rt.deferred, c)
		return
	}
	if rt.batchDepth > 0 || rt.flushing || rt.evaluating > 0 {
		if !c.inQueue {
			c.inQueue = true
			rt.queue.push(c)
		}
		return
	}
	if !c.inQueue {
		c.inQueue = true
		rt.queue.push(c)
	}
	rt.flushLocked()
}

// compHeap is a min-heap of *compNode ordered by (ownerDepth ASC, creationID ASC).
type compHeap []*compNode

func (h compHeap) len() int { return len(h) }

func (h compHeap) less(i, j int) bool {
	if h[i].ownerDepth != h[j].ownerDepth {
		return h[i].ownerDepth < h[j].ownerDepth
	}
	return h[i].creationID < h[j].creationID
}

func (h *compHeap) push(c *compNode) {
	*h = append(*h, c)
	h.up(len(*h) - 1)
}

func (h *compHeap) pop() *compNode {
	s := *h
	n := len(s) - 1
	top := s[0]
	s[0] = s[n]
	s[n] = nil
	*h = s[:n]
	if n > 0 {
		h.down(0, n)
	}
	return top
}

func (h compHeap) up(j int) {
	for {
		i := (j - 1) / 2
		if i == j || !h.less(j, i) {
			break
		}
		h[i], h[j] = h[j], h[i]
		j = i
	}
}

func (h compHeap) down(i0, n int) {
	i := i0
	for {
		j1 := 2*i + 1
		if j1 >= n || j1 < 0 {
			break
		}
		j := j1
		if j2 := j1 + 1; j2 < n && h.less(j2, j1) {
			j = j2
		}
		if !h.less(j, i) {
			break
		}
		h[i], h[j] = h[j], h[i]
		i = j
	}
}
