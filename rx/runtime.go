// Package rx implements GoWebFrameWerks's fine-grained, glitch-free
// 2-phase push-pull reactivity engine, synchronous intrusive Owner tree,
// KeyedList, async Resource/Action primitives, and scoped context DI.
package rx

import (
	"runtime"
	"strconv"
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
		SetFlushWatch: func(rt any, fn func(bool)) {
			r, _ := rt.(*Runtime)
			r.setFlushWatch(fn)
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
	flushWatch     func(active bool)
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

// setFlushWatch registers an optional callback told under the Runtime lock when a
// flush starts and ends.
func (rt *Runtime) setFlushWatch(fn func(active bool)) {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.flushWatch = fn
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

// checkDepsLocked reports whether a dependency of c, which is in stateCheck, really changed.
//
// c is clean during the check, as it is while it runs: evaluating a Memo releases rt.mu, and
// a write that arrives then has to mark and queue c again. In stateCheck it would be taken
// for one that c already knows about, and c would miss it for good. When the result is false,
// c.state therefore tells whether c is up to date. A panic leaves c in stateCheck.
func (rt *Runtime) checkDepsLocked(c *compNode) bool {
	c.executing = true
	c.state = stateClean
	checked := false
	defer func() {
		if !checked && c.state == stateClean {
			c.state = stateCheck
		}
		rt.finishCheckDeps(c)
	}()
	changed := c.depsChangedLocked(rt)
	checked = true
	return changed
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
	watch := rt.flushWatch
	if watch != nil {
		watch(true)
	}
	var startMs float64
	var flushed int
	if devhook.Enabled {
		startMs = devhook.NowMs()
	}
	defer func() {
		rt.flushing = false
		rt.diagActive = false
		if watch != nil {
			watch(false)
		}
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
				continue // clean, or marked and queued again meanwhile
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
