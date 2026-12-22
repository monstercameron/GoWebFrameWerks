package rx

import (
	"context"
	"runtime"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type memoCore struct {
	mu       rwMutex
	ver      atomicUint64
	subsHead *depEdge
	subsTail *depEdge
	evalFn   func(rt *Runtime, caller *compNode) uint64
}

func (m *memoCore) sourceVersion() uint64 {
	return m.ver.Load()
}

func (m *memoCore) ensureFreshLocked(rt *Runtime, caller *compNode) uint64 {
	return m.evalFn(rt, caller)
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
	comp      *compNode
	core      *memoCore
	mu        rwMutex
	val       T
	eq        func(a, b T) bool
	builtinEq bool
	fn        func(t *Track) T
}

// NewMemo creates a new Memo for a comparable type using == equality.
func NewMemo[T comparable](ctx context.Context, fn func(t *Track) T) *Memo[T] {
	return newMemo(ctx, func(a, b T) bool { return a == b }, true, fn)
}

// NewMemoEqual creates a new Memo with a custom equality predicate.
func NewMemoEqual[T any](ctx context.Context, eq func(a, b T) bool, fn func(t *Track) T) *Memo[T] {
	return newMemo(ctx, eq, false, fn)
}

// newMemo builds a Memo. builtinEq marks the == comparator of NewMemo, which
// is cheap and cannot re-enter the Memo, so it keeps the single locked compare.
func newMemo[T any](ctx context.Context, eq func(a, b T) bool, builtinEq bool, fn func(t *Track) T) *Memo[T] {
	o := mustOwner(ctx)
	if eq == nil {
		eq = func(_, _ T) bool { return false }
	}
	rt := o.rt
	core := &memoCore{}
	m := &Memo[T]{
		core:      core,
		eq:        eq,
		builtinEq: builtinEq,
		fn:        fn,
	}
	if devhook.Enabled {
		setMemoDevPeek(core, func() any { return m.Peek() })
	}
	var c *compNode
	if rt != nil {
		rt.mu.Lock()
		c = rt.allocCompLocked()
		rt.mu.Unlock()
		c.creationID = rt.nextCreationID()
	} else {
		c = &compNode{}
	}
	c.rt = rt
	c.owner = o
	c.ownerDepth = o.depth
	c.state = stateDirty
	c.isMemo = true
	c.memo = core
	m.comp = c

	evalMemoLocked := func(rt *Runtime, caller *compNode) uint64 {
		for {
			if c.state == stateDisposed {
				return core.ver.Load()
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
			if c.state == stateClean {
				return core.ver.Load()
			}
			if c.state == stateCheck {
				var prevWait *compNode
				if caller != nil {
					prevWait = caller.waitingOn.Swap(c)
				}
				changed := func() bool {
					if caller != nil {
						defer caller.waitingOn.Store(prevWait)
					}
					return rt.checkDepsLocked(c)
				}()
				if !changed {
					if c.state == stateCheck {
						c.state = stateClean
					}
					return core.ver.Load()
				}
				if c.state == stateDisposed {
					return core.ver.Load()
				}
				c.state = stateDirty
			}
			if c.state == stateDirty {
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
					if panicked && c.state != stateDisposed {
						c.state = stateDirty
					}
					c.executing = false
					done := c.evalDone
					c.evalDone = nil
					if done != nil {
						close(done)
					}
					if c.state == stateDisposed {
						c.gen++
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
				m.evaluate()
				panicked = false
				return core.ver.Load()
			}
		}
	}

	core.evalFn = func(evalRT *Runtime, caller *compNode) uint64 {
		if c.disposed.Load() || c.rt == nil {
			return core.ver.Load()
		}
		if evalRT != c.rt {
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
			c.rt.mu.Lock()
			defer func() {
				if len(c.rt.inbox) > 0 {
					c.rt.drainInboxLocked()
				}
				foreign = c.rt.takeForeignLocked()
				if c.rt.evaluating == 0 && c.rt.batchDepth == 0 && !c.rt.flushing && c.rt.queue.len() > 0 {
					foreign = append(foreign, c.rt.queue.peek())
				}
				if c.rt.didFlush {
					c.rt.didFlush = false
					afterFlush = c.rt.afterFlush
				}
				c.rt.mu.Unlock()
			}()
			if len(c.rt.inbox) > 0 {
				c.rt.drainInboxLocked()
			}
			return evalMemoLocked(c.rt, caller)
		}
		return evalMemoLocked(evalRT, caller)
	}

	o.addComp(c)
	return m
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

func inMemoEvalStack() bool {
	var pcs [64]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		if strings.Contains(fr.Function, "(*Memo[") && strings.HasSuffix(fr.Function, ").evaluate") {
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

//go:noinline
func (m *Memo[T]) evaluate() {
	if m.comp.disposed.Load() {
		return
	}
	m.comp.runCleanups()
	m.comp.markDepsUnused()
	m.comp.gen++
	var t *Track
	if isProduction {
		m.comp.inlineTrack = Track{
			node:  m.comp,
			gen:   m.comp.gen,
			owner: m.comp.owner,
			rt:    m.comp.rt,
		}
		t = &m.comp.inlineTrack
	} else {
		t = &Track{
			node:  m.comp,
			gen:   m.comp.gen,
			owner: m.comp.owner,
			rt:    m.comp.rt,
		}
	}
	enterMemo()
	defer func() {
		exitMemo()
		m.comp.gen++
		m.comp.unlinkUnusedDeps()
	}()

	var next T
	if isProduction {
		next = m.fn(t)
	} else {
		memoEvalFrame(func() {
			next = m.fn(t)
		})
	}

	if m.builtinEq {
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
		changed := ver == 0 || !m.eq(old, next)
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

// Get returns the Memo's up-to-date value, recomputing lazily if dirty, and tracks t.
//
// After the Memo's owner disposes, Get returns the last value cached before
// disposal: it does not recompute and does not track t. A source change that was
// never read before disposal is not applied.
func (m *Memo[T]) Get(t *Track) T {
	tracked := validateTrack(t)

	if m.comp == nil || m.comp.disposed.Load() {
		m.mu.RLock()
		val := m.val
		m.mu.RUnlock()
		return val
	}

	var caller *compNode
	if tracked {
		caller = t.node
	}

	var val T
	var ver uint64
	rt := m.comp.rt
	if rt != nil {
		crossRTCaller := caller != nil && caller.rt != nil && caller.rt != rt
		var deferredForeign []*compNode
		var afterFlush func()
		rt.mu.Lock()
		func() {
			defer func() {
				if crossRTCaller {
					if len(rt.inbox) > 0 {
						rt.drainInboxLocked()
					}
					deferredForeign = rt.takeForeignLocked()
					if rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && rt.queue.len() > 0 {
						deferredForeign = append(deferredForeign, rt.queue.peek())
					}
					if rt.didFlush {
						rt.didFlush = false
						afterFlush = rt.afterFlush
					}
					rt.mu.Unlock()
					return
				}
				rt.unlockAndNotify()
			}()
			if len(rt.inbox) > 0 {
				rt.drainInboxLocked()
			}
			for m.comp.state != stateDisposed && (m.comp.state != stateClean || m.comp.executing) {
				m.core.ensureFreshLocked(rt, caller)
			}
			// Snapshot value/version and subscribe while holding rt.mu (obeying
			// rt.mu -> m.mu and rt.mu -> m.core.mu) so concurrent dirtying cannot
			// scan m.core.subsHead before caller is subscribed.
			m.mu.RLock()
			val = m.val
			ver = m.core.ver.Load()
			m.mu.RUnlock()
			if tracked && m.comp.state != stateDisposed {
				caller.trackSource(m.core, ver)
			}
			if !crossRTCaller && rt.evaluating == 0 && rt.batchDepth == 0 && !rt.flushing && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
				rt.flushLocked()
			}
		}()
		if len(deferredForeign) > 0 {
			caller.rt.mu.Lock()
			caller.rt.foreignDirty = append(caller.rt.foreignDirty, deferredForeign...)
			caller.rt.mu.Unlock()
		}
		if afterFlush != nil {
			afterFlush()
		}
		return val
	}

	if owner := m.comp.owner; owner != nil {
		for {
			owner.mu.Lock()
			if m.comp.state == stateDisposed {
				owner.mu.Unlock()
				break
			}
			if m.comp.executing {
				if isEvalCycle(caller, m.comp) {
					owner.mu.Unlock()
					panic(errcode.New(errcode.RXCycle, "", nil))
				}
				done := m.comp.evalDone
				if done == nil {
					done = make(chan struct{})
					m.comp.evalDone = done
				}
				owner.mu.Unlock()
				<-done
				continue
			}
			needEval := m.comp.state != stateClean
			if !needEval {
				for e := m.comp.depsHead; e != nil; e = e.nextDep {
					if e.src.sourceVersion() != e.seenVersion {
						needEval = true
						break
					}
				}
			}
			if !needEval {
				m.mu.RLock()
				val = m.val
				ver = m.core.ver.Load()
				m.mu.RUnlock()
				if tracked {
					caller.trackSource(m.core, ver)
				}
				owner.mu.Unlock()
				return val
			}
			m.comp.state = stateClean
			m.comp.executing = true
			owner.mu.Unlock()

			panicked := true
			func() {
				defer func() {
					owner.mu.Lock()
					if panicked && m.comp.state != stateDisposed {
						m.comp.state = stateDirty
					}
					m.comp.executing = false
					done := m.comp.evalDone
					m.comp.evalDone = nil
					if done != nil {
						close(done)
					}
					disposed := m.comp.state == stateDisposed
					if disposed {
						m.comp.gen++
					}
					owner.mu.Unlock()
					if disposed {
						m.comp.finishDispose()
					}
				}()
				m.evaluate()
				panicked = false
			}()
		}
	}

	m.mu.RLock()
	val = m.val
	ver = m.core.ver.Load()
	m.mu.RUnlock()

	if tracked && !m.comp.disposed.Load() {
		caller.trackSource(m.core, ver)
	}
	return val
}

// Peek returns the Memo's up-to-date value without tracking dependencies.
// After disposal it returns the last cached value, as Get does.
func (m *Memo[T]) Peek() T {
	return m.Get(Untracked())
}
