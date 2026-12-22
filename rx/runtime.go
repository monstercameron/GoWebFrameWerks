// Package rx implements GoWebFrameWerks's fine-grained, glitch-free
// 2-phase push-pull reactivity engine, synchronous intrusive Owner tree,
// KeyedList, async Resource/Action primitives, and scoped context DI.
package rx

import (
	"context"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

func ownerDevID(o *Owner) uint64 {
	if o == nil {
		return 0
	}
	return uint64(uintptr(unsafe.Pointer(o)))
}

const (
	maxFlushIterations = 100
	compSlabSize       = 256
	maxCompFreeList    = 4096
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
		EnableBootRecording: func(rt any) {
			r, _ := rt.(*Runtime)
			r.enableBootRecording()
		},
		DrainBootRecords: func(rt any) map[string][]byte {
			r, _ := rt.(*Runtime)
			return r.drainBootRecords()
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

// Row is a concrete read-only wrapper around a reactive getter.
type Row[T any] struct {
	source Getter[T]
}

// RowOf returns a concrete row wrapper for src. Pass a read value's Get method
// to preserve tracking. A nil getter reads as the zero value.
func RowOf[T any](src Getter[T]) *Row[T] {
	return &Row[T]{source: src}
}

// Get reads r and subscribes t when the source is reactive.
func (r *Row[T]) Get(t *Track) T {
	if r == nil || r.source == nil {
		var zero T
		return zero
	}
	return r.source(t)
}

// Peek reads r without subscribing.
func (r *Row[T]) Peek() T {
	if r == nil || r.source == nil {
		var zero T
		return zero
	}
	return r.source(Untracked())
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

// Const returns a getter that always yields v and never subscribes.
func Const[T any](v T) Getter[T] {
	return func(*Track) T { return v }
}

var untrackedSentinel = Track{untracked: true}

// Untracked returns a zero-allocation sentinel *Track for untracked or SSR reads.
func Untracked() *Track {
	return &untrackedSentinel
}

// Peek reads g without subscribing the current computation, the Getter form of
// Signal.Peek. It is equivalent to g(Untracked()) and exists so callers do not
// spell out the sentinel track at every untracked read.
func Peek[T any](g Getter[T]) T {
	return g(Untracked())
}

// Track is a generation-stamped dependency tracking token passed into reactive closures.
type Track struct {
	node      *compNode
	owner     *Owner
	rt        *Runtime
	gen       uint32
	untracked bool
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

type inboxItem struct {
	comp   *compNode
	target compState
}

// Runtime isolates all reactive queues, batching, and boot data per app mount or SSR request.
type Runtime struct {
	mu     mutex
	nextID atomicUint64
	// errorHandlers is 1 once any owner in this runtime has an error handler. runCompLocked
	// defers its panic report only then, so runtimes without boundaries keep the fast path.
	errorHandlers  atomicUint64
	batchDepth     int
	flushing       bool
	evaluating     int
	flushGen       uint64
	diagGID        uint64
	diagSelf       int
	diagRuns       int
	diagActive     bool
	mounting       int
	deferEffects   bool
	didFlush       bool
	afterFlush     func()
	deferred       []*compNode
	inbox          []inboxItem
	pendingDispose []*Owner
	queue          compHeap
	foreignDirty   []*compNode
	bootData       map[string][]byte
	bootOut        map[string][]byte
	bootRecord     bool
	compSlab       []compNode
	compFreeHead   *compNode
	compSlabIdx    int
	compFreeLen    int
	// afterCommit is the pending AfterCommit queue for this Runtime. It is guarded by mu,
	// so the queue lives with the Runtime it belongs to and is released with it.
	afterCommit *afterCommitQueue
	// microtask is the pending microtask queue for this Runtime, guarded by microtaskMu.
	microtask   *microtaskQueue
	microtaskMu mutex
}

func (rt *Runtime) allocCompLocked() *compNode {
	if c := rt.compFreeHead; c != nil {
		rt.compFreeHead = c.nextOwnerComp
		c.nextOwnerComp = nil
		rt.compFreeLen--
		c.gen++
		c.creationID = 0
		c.lastFlushGen = 0
		c.flushRuns = 0
		c.ownerDepth = 0
		c.state = stateClean
		c.isMemo = false
		c.inQueue = false
		c.executing = false
		c.watchDone = false
		c.inlineDepUsed = false
		c.disposed.Store(false)
		resetCompDev(c)
		return c
	}
	if rt.compSlabIdx >= len(rt.compSlab) {
		rt.compSlab = make([]compNode, compSlabSize)
		rt.compSlabIdx = 0
	}
	c := &rt.compSlab[rt.compSlabIdx]
	rt.compSlabIdx++
	return c
}

// NewRuntime creates a new isolated reactive Runtime.
//
// Deprecated: Internal scheduler constructor. Use rx.NewRootContext for isolated reactive roots. Retained for v1.x compatibility; scheduled to become internal in v2.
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
//
// Deprecated: Internal scheduler flush hook. Use rx.Batch and rx.AfterCommit instead. Retained for v1.x compatibility; scheduled to become internal in v2.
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
		notifySubscribersMultiRT(foreign, stateCheck)
	}
	if afterFlush != nil {
		afterFlush()
	}
}

func (rt *Runtime) drainInboxLocked() {
	for len(rt.inbox) > 0 {
		n := len(rt.inbox)
		for i := 0; i < n; i++ {
			item := rt.inbox[i]
			rt.inbox[i] = inboxItem{}
			markDirtyLocked(rt, item.comp, item.target)
		}
		if len(rt.inbox) == n {
			rt.inbox = rt.inbox[:0]
			break
		}
		copy(rt.inbox, rt.inbox[n:])
		for i := len(rt.inbox) - n; i < len(rt.inbox); i++ {
			rt.inbox[i] = inboxItem{}
		}
		rt.inbox = rt.inbox[:len(rt.inbox)-n]
	}
}

func (rt *Runtime) finishCheckDeps(c *compNode) {
	c.executing = false
	if done := c.evalDone; done != nil {
		c.evalDone = nil
		close(done)
	}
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

func (rt *Runtime) finishRunComp(c *compNode, hadDeps bool) {
	c.gen++
	if hadDeps {
		if d := c.depsHead; d != nil {
			if d.nextDep != nil || !d.used {
				c.unlinkUnusedDeps()
			}
		}
	}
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
	if c.disposed.Load() {
		rt.mu.Lock()
		c.executing = false
		return
	}
	hadDeps := c.depsHead != nil
	// Registered before the cleanups run: if one of them panics, finishRunComp re-takes
	// rt.mu and clears c.executing as the panic unwinds, so the caller's unlock stays
	// balanced. The dependencies are not yet marked unused, so c keeps them and can run again.
	defer rt.finishRunComp(c, hadDeps)
	if rt.errorHandlers.Load() != 0 {
		// Runs before finishRunComp, while rt.mu is still unlocked: the body runs unlocked,
		// so the boundary's user code (fallback, signal writes) can take rt.mu without deadlock.
		defer c.reportPanic()
	}
	if len(c.cleanups) > 0 {
		c.runCleanups()
	}
	if hadDeps {
		if c.depsHead.nextDep == nil {
			c.depsHead.used = false
		} else {
			c.markDepsUnused()
		}
	}
	c.gen++
	var t *Track
	if isProduction {
		c.inlineTrack.gen = c.gen
		t = &c.inlineTrack
	} else {
		t = &Track{
			node:  c,
			owner: c.owner,
			rt:    c.rt,
			gen:   c.gen,
		}
	}
	if devhook.Enabled {
		startMs := devhook.NowMs()
		c.runFn(t)
		durMs := devhook.NowMs() - startMs
		if durMs < 0 {
			durMs = 0
		}
		recordCompRun(c, startMs, durMs)
		name := compDevKey(c)
		if name != "" || durMs >= 0.5 {
			if name == "" {
				name = "comp#" + strconv.FormatUint(c.creationID, 10)
			}
			devhook.RecordRecompute(name, durMs)
		}
		return
	}
	c.runFn(t)
}

// reportPanic is deferred by runCompLocked. It must call recover directly, so it is
// the deferred function itself. A panic that no boundary handles is re-raised.
func (c *compNode) reportPanic() {
	value := recover()
	if value == nil {
		return
	}
	if !c.owner.ReportError(panicError(value)) {
		panic(value)
	}
	if devhook.Enabled {
		devhook.TakeTaskPanicStack() // handled: a later panic must not report this stack
	}
}

// panicError builds the coded error reported for a recovered reactive panic. The
// message carries the panic text, so Error() shows it without unwrapping. An error
// value is kept as the cause. Any other type gets a fixed text, because naming it
// would need fmt or reflect, which the wasm core avoids. It mirrors
// h.delegatedPanicError, which h cannot share because h imports rx.
func panicError(value any) error {
	return errcode.FromPanic("reactive computation panicked", value)
}

// postInboxLocked queues a notification that arrived while a flush or evaluation is active.
// While a cycle diagnosis window is open it also attributes the write to the flushing
// goroutine or to a foreign one, so concurrent writers are not mistaken for a reactive cycle.
func (rt *Runtime) postInboxLocked(c *compNode, target compState) {
	rt.inbox = append(rt.inbox, inboxItem{comp: c, target: target})
	if rt.diagActive && currentGoroutineID() == rt.diagGID {
		rt.diagSelf++
	}
}

// currentGoroutineID returns the calling goroutine's ID. It is only used inside cycle
// diagnosis windows, never on steady-state paths.
func currentGoroutineID() uint64 {
	var buf [32]byte
	b := buf[:runtime.Stack(buf[:], false)]
	const prefix = "goroutine "
	if len(b) < len(prefix) {
		return 0
	}
	var id uint64
	for _, ch := range b[len(prefix):] {
		if ch < '0' || ch > '9' {
			break
		}
		id = id*10 + uint64(ch-'0')
	}
	return id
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
		rt.diagActive = false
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
		if rt.diagActive {
			rt.diagRuns++
		}
		if c.lastFlushGen == gen {
			c.flushRuns++
			if c.flushRuns > maxFlushIterations {
				if !rt.diagActive {
					// Reaching the budget is not proof of a cycle: other goroutines writing
					// concurrently keep re-queueing c through the inbox. Open a second window
					// in which only writes from this flushing goroutine count as self-triggered.
					rt.diagActive = true
					rt.diagGID = currentGoroutineID()
					rt.diagSelf = 0
					rt.diagRuns = 0
					c.flushRuns = 1
				} else if rt.diagRuns < maxFlushIterations {
					// Another computation crossed its budget inside a young window; keep observing.
					c.flushRuns = 1
				} else if rt.diagSelf >= maxFlushIterations/2 {
					// Queued and inboxed computations are unrelated to the overrun and stay
					// queued: they are still dirty and the next flush runs them. Only the
					// overrunning computation is reset, so a later write can queue it again.
					if c.state != stateDisposed {
						c.state = stateClean
					}
					rt.diagActive = false
					panic(errcode.New(errcode.RXCycle, "", nil))
				} else {
					rt.diagActive = false
					c.flushRuns = 1
				}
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

type ownerContext struct {
	owner  *Owner
	parent context.Context
}

type cancelOwnerContext struct {
	ownerContext
	mu     mutex
	done   chan struct{}
	closed bool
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

func (c *cancelOwnerContext) Done() <-chan struct{} {
	c.mu.Lock()
	if c.done != nil {
		ch := c.done
		c.mu.Unlock()
		return ch
	}
	if c.owner.teardownDone.Load() || c.parent.Err() != nil {
		c.done = closedChan
		c.closed = true
		c.mu.Unlock()
		return closedChan
	}
	ch := make(chan struct{})
	c.done = ch
	c.mu.Unlock()

	closeOnce := func() {
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			close(ch)
		}
		c.mu.Unlock()
	}

	cancelSrc := findUnwiredCancelParent(c.parent, c.owner)
	if cancelSrc == nil {
		cancelSrc = c.parent
	}
	stopParent := context.AfterFunc(cancelSrc, closeOnce)
	c.owner.onTeardown(func() {
		stopParent()
		closeOnce()
	})
	if c.owner.teardownDone.Load() || c.parent.Err() != nil {
		stopParent()
		closeOnce()
	}
	return ch
}

// findUnwiredCancelParent returns the nearest parent context whose cancellation
// is not already wired to dispose o (or an ancestor of o), or nil if no such
// cancellable parent exists.
func findUnwiredCancelParent(ctx context.Context, o *Owner) context.Context {
	for cur := ctx; cur != nil; {
		switch oc := cur.(type) {
		case *ownerContext:
			if oc.owner == o || isAncestorOwner(oc.owner, o) {
				// Root owners from NewRootContext already wire oc.parent.Done() -> oc.owner.Dispose(),
				// which cascades synchronously to o.Dispose().
				if oc.owner != nil && oc.owner.parent == nil {
					return nil
				}
				cur = oc.parent
				continue
			}
			return cur
		case *cancelOwnerContext:
			if oc.owner == o || isAncestorOwner(oc.owner, o) {
				return oc.parent
			}
			return cur
		default:
			if cur.Done() == nil {
				return nil
			}
			return cur
		}
	}
	return nil
}

// WithOwner returns a context.Context backed by o while preserving parent deadlines and values.
// If ctx carries an independent cancellable parent not already wired to o's root Owner,
// the returned context's Done channel closes when either that parent cancels or o disposes.
func WithOwner(ctx context.Context, o *Owner) context.Context {
	if o == nil {
		return ctx
	}
	if findUnwiredCancelParent(ctx, o) != nil {
		return &cancelOwnerContext{
			ownerContext: ownerContext{
				owner:  o,
				parent: ctx,
			},
		}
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
	if oc, ok := ctx.(*ownerContext); ok {
		return oc.owner, oc.owner != nil
	}
	if coc, ok := ctx.(*cancelOwnerContext); ok {
		return coc.owner, coc.owner != nil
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
	c.gen++
	panicked := !c.watchDone
	rt.mu.Lock()
	rt.evaluating--
	c.executing = false
	if !panicked && c.state == stateClean {
		if rt.evaluating > 0 || rt.batchDepth > 0 || rt.flushing ||
			(rt.queue.len() == 0 && len(rt.inbox) == 0 && len(rt.foreignDirty) == 0 && !rt.didFlush) {
			rt.mu.Unlock()
			return
		}
	}
	defer rt.unlockAndNotify()
	if c.state == stateDisposed {
		c.gen++
		rt.mu.Unlock()
		func() {
			defer rt.mu.Lock()
			c.finishDispose()
		}()
		if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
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

	c.gen++
	var t *Track
	if isProduction {
		c.inlineTrack = Track{
			node:  c,
			owner: owner,
			rt:    rt,
			gen:   c.gen,
		}
		t = &c.inlineTrack
	} else {
		t = &Track{
			node:  c,
			owner: owner,
			rt:    rt,
			gen:   c.gen,
		}
	}
	c.watchDone = false
	defer rt.finishWatch(c)
	if devhook.Enabled {
		// The first run does not pass through runCompLocked, so the component inspector counts it here.
		startMs := devhook.NowMs()
		fn(t)
		recordCompRun(c, startMs, max(devhook.NowMs()-startMs, 0))
	} else {
		fn(t)
	}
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
	var effOwner atomicPointer[Owner]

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
	if isProduction {
		c.inlineTrack = Track{
			node:  c,
			owner: o,
			rt:    rt,
		}
	}
	c.runFn = func(t *Track) {
		if prev := effOwner.Swap(nil); prev != nil {
			prev.Dispose()
		}
		next := NewChildOwner(o)
		effOwner.Store(next)
		if o.Disposed() {
			if cur := effOwner.Swap(nil); cur != nil {
				cur.Dispose()
			}
			return
		}
		effCtx := WithOwner(ctx, next)
		// The Enabled guard is a constant false without -tags fwdev, so the closure is dead
		// code and production builds keep their bytes; TasksEnabled skips it in fwdev builds
		// that install no runner (native tests).
		if devhook.Enabled && devhook.TasksEnabled() {
			devhook.RunTask("effect", "", func() { fn(effCtx, t) })
		} else {
			fn(effCtx, t)
		}
	}
	o.cleanups = append(o.cleanups, func() {
		if prev := effOwner.Swap(nil); prev != nil {
			prev.Dispose()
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

// compHeap is a min-heap of *compNode ordered by (ownerDepth ASC, creationID ASC)
// with an O(1) FIFO fast path when pushed in monotonic order.
type compHeap struct {
	items  []*compNode
	head   int
	sorted bool
}

func compLess(a, b *compNode) bool {
	if a.ownerDepth != b.ownerDepth {
		return a.ownerDepth < b.ownerDepth
	}
	return a.creationID < b.creationID
}

func (h *compHeap) len() int { return len(h.items) - h.head }

func (h *compHeap) peek() *compNode { return h.items[h.head] }

func (h *compHeap) push(c *compNode) {
	if h.head == len(h.items) {
		h.items = append(h.items[:0], c)
		h.head = 0
		h.sorted = true
		return
	}
	if h.sorted {
		if !compLess(c, h.items[len(h.items)-1]) {
			h.items = append(h.items, c)
			return
		}
		if h.head > 0 {
			n := copy(h.items, h.items[h.head:])
			for i := n; i < len(h.items); i++ {
				h.items[i] = nil
			}
			h.items = h.items[:n]
			h.head = 0
		}
		// Existing items are already sorted ascending, which is a valid min-heap.
		h.sorted = false
	}
	h.items = append(h.items, c)
	h.up(len(h.items) - 1)
}

func (h *compHeap) pop() *compNode {
	if h.sorted {
		top := h.items[h.head]
		h.items[h.head] = nil
		h.head++
		if h.head == len(h.items) {
			h.items = h.items[:0]
			h.head = 0
		}
		return top
	}
	s := h.items
	n := len(s) - 1
	top := s[0]
	s[0] = s[n]
	s[n] = nil
	h.items = s[:n]
	if n > 0 {
		h.down(0, n)
	} else {
		h.sorted = true
	}
	return top
}

func (h *compHeap) up(j int) {
	s := h.items
	for {
		i := (j - 1) / 2
		if i == j || !compLess(s[j], s[i]) {
			break
		}
		s[i], s[j] = s[j], s[i]
		j = i
	}
}

func (h *compHeap) down(i0, n int) {
	s := h.items
	i := i0
	for {
		j1 := 2*i + 1
		if j1 >= n || j1 < 0 {
			break
		}
		j := j1
		if j2 := j1 + 1; j2 < n && compLess(s[j2], s[j1]) {
			j = j2
		}
		if !compLess(s[j], s[i]) {
			break
		}
		s[i], s[j] = s[j], s[i]
		i = j
	}
}
