package rx

import (
	"context"
	"runtime"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// memoCore is the part of a Memo that does not depend on its value type. All of
// the evaluation protocol lives here, so a new Memo type adds only the code that
// touches a value.
type memoCore struct {
	mu       rwMutex
	ver      atomicUint64
	subsHead *depEdge
	subsTail *depEdge
	// comp is the Memo's computation; its runFn computes and stores the value.
	comp *compNode
	// evalFn replaces the evaluation of comp. Only the AsyncMemo proxy sets it.
	evalFn func(rt *Runtime, caller *compNode) uint64
}

func (m *memoCore) sourceVersion() uint64 {
	return m.ver.Load()
}

func (m *memoCore) ensureFreshLocked(rt *Runtime, caller *compNode) uint64 {
	if m.evalFn != nil {
		return m.evalFn(rt, caller)
	}
	return m.evalLocked(rt, caller)
}

func (m *memoCore) addSub(e *depEdge) {
	m.mu.Lock()
	e.prevSub = m.subsTail
	e.nextSub = nil
	if m.subsTail != nil {
		m.subsTail.nextSub = e
	} else {
		m.subsHead = e
	}
	m.subsTail = e
	m.mu.Unlock()
}

func (m *memoCore) removeSub(e *depEdge) {
	m.mu.Lock()
	if e.prevSub != nil {
		e.prevSub.nextSub = e.nextSub
	} else if m.subsHead == e {
		m.subsHead = e.nextSub
	}
	if e.nextSub != nil {
		e.nextSub.prevSub = e.prevSub
	} else if m.subsTail == e {
		m.subsTail = e.prevSub
	}
	e.prevSub = nil
	e.nextSub = nil
	m.mu.Unlock()
}

// Memo-write guard (compiled to zero-cost no-op under -tags production).
// enterMemo/exitMemo use only a single atomic counter (no runtime.Stack on
// normal memo reads). Only if Signal.Set is called while a memo is active
// anywhere in the process does checkMemoWrite inspect the current call stack
// for memoEvalFrame to distinguish an illegal write inside a memo from an
// unrelated concurrent goroutine.
var activeMemoCount atomicInt32

//go:noinline
func memoEvalFrame(fn func()) {
	fn()
}

func enterMemo() {
	if isProduction {
		return
	}
	activeMemoCount.Add(1)
}

func exitMemo() {
	if isProduction {
		return
	}
	activeMemoCount.Add(-1)
}

func checkMemoWrite() {
	if isProduction || activeMemoCount.Load() == 0 {
		return
	}
	var pcs [32]uintptr
	for skip := 2; ; skip += len(pcs) {
		n := runtime.Callers(skip, pcs[:])
		if n == 0 {
			return
		}
		frames := runtime.CallersFrames(pcs[:n])
		for {
			fr, more := frames.Next()
			if strings.HasSuffix(fr.Function, ".memoEvalFrame") {
				panic(errcode.New(errcode.RXMemoWrite, "", nil))
			}
			if !more {
				break
			}
		}
		if n < len(pcs) {
			return
		}
	}
}

// Memo is a lazy, cached, glitch-free derived reactive computation.
type Memo[T any] struct {
	core      *memoCore
	mu        rwMutex
	val       T
	eq        func(a, b T) bool
	builtinEq bool
	fn        func(t *Track) T
}

// NewMemo creates a new Memo for a comparable type using == equality.
func NewMemo[T comparable](ctx context.Context, fn func(t *Track) T) *Memo[T] {
	return newMemo(ctx, equalComparable[T], true, fn)
}

// NewMemoEqual creates a new Memo with a custom equality predicate.
func NewMemoEqual[T any](ctx context.Context, eq func(a, b T) bool, fn func(t *Track) T) *Memo[T] {
	return newMemo(ctx, eq, false, fn)
}

// newMemo builds a Memo. builtinEq marks the == comparator of NewMemo, which
// is cheap and cannot re-enter the Memo, so it keeps the single locked compare.
//
// It stays out of line: inlined, its closure is compiled again at every call site.
//
//go:noinline
func newMemo[T any](ctx context.Context, eq func(a, b T) bool, builtinEq bool, fn func(t *Track) T) *Memo[T] {
	o := mustOwner(ctx)
	m := &Memo[T]{
		core:      newMemoCore(o),
		eq:        eq,
		builtinEq: builtinEq,
		fn:        fn,
	}
	m.core.comp.runFn = func(t *Track) {
		var next T
		if isProduction {
			next = m.fn(t)
		} else {
			memoEvalFrame(func() {
				next = m.fn(t)
			})
		}
		m.store(next)
	}
	if devhook.Enabled {
		setMemoDevPeek(m.core, func() any { return m.Peek() })
	}
	o.addComp(m.core.comp)
	return m
}

// newMemoCore returns the core and the dirty computation of a new Memo. The caller sets
// the computation's runFn and then adds it to o.
func newMemoCore(o *Owner) *memoCore {
	rt := o.rt
	var c *compNode
	if rt != nil {
		rt.mu.Lock()
		c = rt.allocCompLocked()
		rt.mu.Unlock()
		c.creationID = rt.nextCreationID()
	} else {
		c = &compNode{}
	}
	core := &memoCore{comp: c}
	c.rt = rt
	c.owner = o
	c.ownerDepth = o.depth
	c.state = stateDirty
	c.isMemo = true
	c.memo = core
	return core
}

// evalLocked brings m up to date and returns its version. evalRT.mu is held on entry and
// on return, and released while user code runs.
func (m *memoCore) evalLocked(evalRT *Runtime, caller *compNode) uint64 {
	c := m.comp
	if c.disposed.Load() || c.rt == nil {
		return m.ver.Load()
	}
	if evalRT != c.rt {
		return m.evalForeignLocked(evalRT, caller)
	}
	return m.evalOwnLocked(caller)
}

// evalForeignLocked evaluates m, which lives in another runtime than the reader evalRT.
// The two runtime locks are never held together.
func (m *memoCore) evalForeignLocked(evalRT *Runtime, caller *compNode) uint64 {
	rt := m.comp.rt
	evalRT.mu.Unlock()
	var foreign []*compNode
	var afterFlush func()
	defer func() {
		if afterFlush != nil {
			afterFlush()
		}
		evalRT.mu.Lock()
		if len(foreign) > 0 {
			evalRT.foreignDirty = append(evalRT.foreignDirty, foreign...)
		}
	}()
	rt.mu.Lock()
	defer func() {
		foreign, afterFlush = rt.unlockForeignRead()
	}()
	if len(rt.inbox) > 0 {
		rt.drainInboxLocked()
	}
	return m.evalOwnLocked(caller)
}

// unlockForeignRead releases rt.mu after a reader of another runtime evaluated a Memo of
// rt. It returns the work the reader has to pass on once it holds no lock of rt: the
// computations to mark (one queued computation is enough to make rt flush) and the
// callback of a flush that ran meanwhile.
func (rt *Runtime) unlockForeignRead() (foreign []*compNode, afterFlush func()) {
	if len(rt.inbox) > 0 {
		rt.drainInboxLocked()
	}
	foreign = rt.takeForeignLocked()
	if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && rt.queue.len() > 0 {
		foreign = append(foreign, rt.queue.peek())
	}
	if rt.didFlush {
		rt.didFlush = false
		afterFlush = rt.afterFlush
	}
	rt.mu.Unlock()
	return foreign, afterFlush
}

// evalOwnLocked evaluates m under the lock of its own runtime until it is clean.
func (m *memoCore) evalOwnLocked(caller *compNode) uint64 {
	c := m.comp
	rt := c.rt
	for {
		if c.state == stateDisposed {
			return m.ver.Load()
		}
		if c.executing {
			var prevWait *compNode
			if caller != nil {
				prevWait = caller.waitingOn.Swap(c)
			}
			if isEvalCycle(caller, c) {
				if caller != nil {
					caller.waitingOn.Store(prevWait)
				}
				panic(errcode.New(errcode.RXCycle, "", nil))
			}
			done := c.evalDone
			if done == nil {
				done = make(chan struct{})
				c.evalDone = done
			}
			rt.mu.Unlock()
			<-done
			if caller != nil {
				caller.waitingOn.Store(prevWait)
			}
			rt.mu.Lock()
			if len(rt.inbox) > 0 {
				rt.drainInboxLocked()
			}
			continue
		}
		switch c.state {
		case stateClean:
			return m.ver.Load()
		case stateCheck:
			if !rt.checkMemoDepsLocked(c, caller) {
				continue // clean, or marked again meanwhile
			}
			if c.state == stateDisposed {
				return m.ver.Load()
			}
			c.state = stateDirty
		}
		rt.runMemoLocked(c, caller)
		return m.ver.Load()
	}
}

// checkMemoDepsLocked is checkDepsLocked while caller is recorded as waiting on c.
func (rt *Runtime) checkMemoDepsLocked(c, caller *compNode) bool {
	if caller != nil {
		prevWait := caller.waitingOn.Swap(c)
		defer caller.waitingOn.Store(prevWait)
	}
	return rt.checkDepsLocked(c)
}

// runMemoLocked evaluates the dirty Memo computation c with rt.mu released. A panic leaves
// c dirty and wakes every goroutine that waits for the result.
func (rt *Runtime) runMemoLocked(c, caller *compNode) {
	c.state = stateClean
	c.executing = true
	var prevWait *compNode
	if caller != nil {
		prevWait = caller.waitingOn.Swap(c)
	}
	rt.evaluating++
	rt.mu.Unlock()
	panicked := true
	defer func() {
		if caller != nil {
			caller.waitingOn.Store(prevWait)
		}
		rt.mu.Lock()
		rt.evaluating--
		if c.finishEvalLocked(panicked) {
			rt.mu.Unlock()
			func() {
				defer rt.mu.Lock()
				c.finishDispose()
			}()
		}
		if panicked && rt.evaluating == 0 && !rt.flushing && rt.batchDepth == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
			rt.flushLocked()
		}
	}()
	c.evaluateMemo()
	panicked = false
}

// finishEvalLocked ends an evaluation of c and wakes its waiters. It reports whether c was
// disposed meanwhile, in which case the caller runs c.finishDispose without the lock.
func (c *compNode) finishEvalLocked(panicked bool) (disposed bool) {
	disposed = c.state == stateDisposed
	if panicked && !disposed {
		c.state = stateDirty
	}
	c.executing = false
	if done := c.evalDone; done != nil {
		c.evalDone = nil
		close(done)
	}
	if disposed {
		c.gen++
	}
	return disposed
}

func isEvalReachable(from, target *compNode) bool {
	for cur, steps := from, 0; cur != nil && steps < 1024; steps++ {
		if cur == target {
			return true
		}
		cur = cur.waitingOn.Load()
	}
	return false
}

// inMemoEvalStack reports whether this goroutine is evaluating a Memo. It looks for the
// frame of compNode.evaluateMemo, so the two names must match.
func inMemoEvalStack() bool {
	var pcs [64]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "/rx.(*compNode).evaluateMemo") {
			return true
		}
		if !more {
			break
		}
	}
	return false
}

func isEvalCycle(caller, target *compNode) bool {
	if caller != nil {
		return isEvalReachable(target, caller)
	}
	return inMemoEvalStack()
}

// evaluateMemo runs the Memo computation c once. The caller has set c.executing, which
// keeps a concurrent disposal from releasing c.runFn.
//
//go:noinline
func (c *compNode) evaluateMemo() {
	if c.disposed.Load() {
		return
	}
	c.runCleanups()
	c.markDepsUnused()
	c.gen++
	var t *Track
	if isProduction {
		t = &c.inlineTrack
	} else {
		t = &Track{}
	}
	*t = Track{
		node:  c,
		gen:   c.gen,
		owner: c.owner,
		rt:    c.rt,
	}
	enterMemo()
	defer func() {
		exitMemo()
		c.gen++
		c.unlinkUnusedDeps()
	}()
	c.runFn(t)
}

// store keeps next as the Memo's value if it differs from the cached one.
func (m *Memo[T]) store(next T) {
	// Without locks the single locked compare saves nothing, so js/wasm compiles only
	// the general form below.
	if m.builtinEq && !noLock {
		m.mu.Lock()
		changed := m.core.ver.Load() == 0 || !m.eq(m.val, next)
		if changed {
			m.val = next
			m.core.ver.Add(1)
		}
		m.mu.Unlock()
		return
	}
	// A custom comparator runs without mu held so it may read other reactive
	// values. Same version check as Signal.Set: retry if a write landed.
	for {
		m.mu.RLock()
		old := m.val
		ver := m.core.ver.Load()
		m.mu.RUnlock()
		changed := ver == 0 || m.eq == nil || !m.eq(old, next)
		m.mu.Lock()
		if m.core.ver.Load() != ver {
			m.mu.Unlock()
			continue
		}
		if changed {
			m.val = next
			m.core.ver.Add(1)
		}
		m.mu.Unlock()
		return
	}
}

// beginRead brings m up to date for a read with t. It returns the computation that tracks
// the read, if any, and the lock it leaves held, so that the caller copies the value and
// endRead subscribes before a write can dirty m. The lock is nil once m is disposed.
//
//go:noinline
func (m *memoCore) beginRead(t *Track) (caller *compNode, held *mutex) {
	if validateTrack(t) {
		caller = t.node
	}
	if m == nil || m.comp == nil || m.comp.disposed.Load() {
		return nil, nil
	}
	c := m.comp
	rt := c.rt
	if rt == nil {
		return caller, m.freshenUnbound(caller)
	}
	rt.mu.Lock()
	if c.state != stateClean || c.executing || len(rt.inbox) > 0 {
		m.freshenLocked(caller)
	}
	return caller, &rt.mu
}

// endRead subscribes caller to m, flushes what the read left pending and releases the
// lock beginRead returned. No evaluation can start under that lock, so the version read
// here is the one of the value copied after beginRead.
//
//go:noinline
func (m *memoCore) endRead(caller *compNode, held *mutex) {
	if held == nil {
		return
	}
	c := m.comp
	if caller != nil && c.state != stateDisposed {
		caller.trackSource(m, m.ver.Load())
	}
	rt := c.rt
	switch {
	case rt == nil:
		held.Unlock()
	case caller.isForeignTo(rt):
		foreign, afterFlush := rt.unlockForeignRead()
		if len(foreign) > 0 {
			caller.rt.mu.Lock()
			caller.rt.foreignDirty = append(caller.rt.foreignDirty, foreign...)
			caller.rt.mu.Unlock()
		}
		if afterFlush != nil {
			afterFlush()
		}
	case rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0):
		rt.flushAndUnlock()
	default:
		rt.unlockAndNotify()
	}
}

// isForeignTo reports whether the reader c, which may be nil, runs in another runtime.
func (c *compNode) isForeignTo(rt *Runtime) bool {
	return c != nil && c.rt != nil && c.rt != rt
}

func (rt *Runtime) flushAndUnlock() {
	defer rt.unlockAndNotify()
	rt.flushLocked()
}

// freshenLocked drains the inbox and evaluates m until it is clean. rt.mu is held on entry
// and on return; a panic releases it.
func (m *memoCore) freshenLocked(caller *compNode) {
	c := m.comp
	rt := c.rt
	fresh := false
	defer func() {
		if fresh {
			return
		}
		if caller.isForeignTo(rt) {
			rt.unlockForeignRead()
			return
		}
		rt.unlockAndNotify()
	}()
	if len(rt.inbox) > 0 {
		rt.drainInboxLocked()
	}
	for c.state != stateDisposed && (c.state != stateClean || c.executing) {
		m.evalLocked(rt, caller)
	}
	fresh = true
}

// freshenUnbound is freshenLocked for a Memo whose Owner has no Runtime. Nothing marks such
// a Memo dirty, so it compares the versions of its dependencies on every read. It returns
// the owner lock it holds, or nil when the Memo is disposed.
func (m *memoCore) freshenUnbound(caller *compNode) *mutex {
	c := m.comp
	owner := c.owner
	if owner == nil {
		return nil
	}
	for {
		owner.mu.Lock()
		if c.state == stateDisposed {
			owner.mu.Unlock()
			return nil
		}
		if c.executing {
			if isEvalCycle(caller, c) {
				owner.mu.Unlock()
				panic(errcode.New(errcode.RXCycle, "", nil))
			}
			done := c.evalDone
			if done == nil {
				done = make(chan struct{})
				c.evalDone = done
			}
			owner.mu.Unlock()
			<-done
			continue
		}
		if c.state == stateClean && !c.depVersionsChanged() {
			return &owner.mu
		}
		c.state = stateClean
		c.executing = true
		owner.mu.Unlock()
		c.runUnboundMemo(owner)
	}
}

func (c *compNode) depVersionsChanged() bool {
	for e := c.depsHead; e != nil; e = e.nextDep {
		if e.src.sourceVersion() != e.seenVersion {
			return true
		}
	}
	return false
}

func (c *compNode) runUnboundMemo(owner *Owner) {
	panicked := true
	defer func() {
		owner.mu.Lock()
		disposed := c.finishEvalLocked(panicked)
		owner.mu.Unlock()
		if disposed {
			c.finishDispose()
		}
	}()
	c.evaluateMemo()
	panicked = false
}

// Get returns the Memo's up-to-date value, recomputing lazily if dirty, and tracks t.
//
// After the Memo's owner disposes, Get returns the last value cached before
// disposal: it does not recompute and does not track t. A source change that was
// never read before disposal is not applied.
func (m *Memo[T]) Get(t *Track) T {
	// Nothing between the two calls can panic, so the lock beginRead leaves held needs
	// no deferred release here.
	caller, held := m.core.beginRead(t)
	m.mu.RLock()
	val := m.val
	m.mu.RUnlock()
	m.core.endRead(caller, held)
	return val
}

// Peek returns the Memo's up-to-date value without tracking dependencies.
// After disposal it returns the last cached value, as Get does.
func (m *Memo[T]) Peek() T {
	return m.Get(Untracked())
}
