package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type compState uint8

const (
	stateClean compState = iota
	stateCheck
	stateDirty
	stateDisposed
)

type source interface {
	sourceVersion() uint64
	ensureFreshLocked(rt *Runtime, caller *compNode) uint64
	addSub(e *depEdge)
	removeSub(e *depEdge)
}

type depEdge struct {
	comp        *compNode
	src         source
	nextDep     *depEdge
	prevDep     *depEdge
	nextSub     *depEdge
	prevSub     *depEdge
	seenVersion uint64
	used        bool
}

type compNode struct {
	devMeta       compDevMeta
	rt            *Runtime
	owner         *Owner
	depsHead      *depEdge
	nextOwnerComp *compNode
	cleanups      []func()
	runFn         func(t *Track)
	memo          *memoCore
	evalDone      chan struct{}
	waitingOn     atomicPointer[compNode]
	inlineTrack   Track
	inlineDep     depEdge

	creationID    uint64
	lastFlushGen  uint64
	flushRuns     int
	gen           uint32
	ownerDepth    uint16
	state         compState
	isMemo        bool
	inQueue       bool
	executing     bool
	watchDone     bool
	inlineDepUsed bool
	disposed      atomicBool
}

// runCleanups runs c's registered cleanups in LIFO order. If one panics, the rest still run
// while the panic unwinds (see drain).
func (c *compNode) runCleanups() {
	if len(c.cleanups) == 0 {
		return
	}
	var one [1]disposeItem
	one[0].cleanups = c.cleanups
	c.cleanups = nil
	td := teardown{items: one[:]}
	td.run()
}

// finishDispose runs the cleanups of the disposed computation c and then releases it, even
// when a cleanup panics. Only c itself is finished, wherever it is linked.
//
// It stays out of line: inlined, the one-item setup is repeated at every call site.
//
//go:noinline
func (c *compNode) finishDispose() {
	var one [1]disposeItem
	one[0].compsToFinish = c
	td := teardown{items: one[:]}
	td.run()
}

func (c *compNode) unlinkAllDeps() {
	if d := c.depsHead; d != nil && d.nextDep == nil {
		c.depsHead = nil
		d.prevDep = nil
		if d.src != nil {
			d.src.removeSub(d)
			d.src = nil
		}
		if d == &c.inlineDep {
			d.comp = nil
			d.seenVersion = 0
			d.used = false
			c.inlineDepUsed = false
		}
		return
	}
	for e := c.depsHead; e != nil; {
		next := e.nextDep
		e.nextDep = nil
		e.prevDep = nil
		if e.src != nil {
			e.src.removeSub(e)
			e.src = nil
		}
		if e == &c.inlineDep {
			e.comp = nil
			e.seenVersion = 0
			e.used = false
			c.inlineDepUsed = false
		}
		e = next
	}
	c.depsHead = nil
}

func (c *compNode) unlinkUnusedDeps() {
	for e := c.depsHead; e != nil; {
		next := e.nextDep
		if !e.used {
			if e.prevDep != nil {
				e.prevDep.nextDep = e.nextDep
			} else {
				c.depsHead = e.nextDep
			}
			if e.nextDep != nil {
				e.nextDep.prevDep = e.prevDep
			}
			e.nextDep = nil
			e.prevDep = nil
			if e.src != nil {
				e.src.removeSub(e)
				e.src = nil
			}
			if e == &c.inlineDep {
				e.comp = nil
				e.seenVersion = 0
				e.used = false
				c.inlineDepUsed = false
			}
		}
		e = next
	}
}

func (c *compNode) markDepsUnused() {
	for e := c.depsHead; e != nil; e = e.nextDep {
		e.used = false
	}
}

func (c *compNode) findDep(src source) *depEdge {
	if d := c.depsHead; d != nil {
		if d.src == src {
			return d
		}
		for e := d.nextDep; e != nil; e = e.nextDep {
			if e.src == src {
				return e
			}
		}
	}
	return nil
}

// allocDep stays out of line so each generic Signal shape does not inline a
// private copy of the edge allocator into its getFirstSub.
//
//go:noinline
func (c *compNode) allocDep(src source) *depEdge {
	if c.depsHead == nil && !c.inlineDepUsed {
		c.inlineDepUsed = true
		c.inlineDep = depEdge{
			comp: c,
			src:  src,
			used: true,
		}
		c.depsHead = &c.inlineDep
		return &c.inlineDep
	}
	e := &depEdge{
		comp:    c,
		src:     src,
		used:    true,
		nextDep: c.depsHead,
	}
	if c.depsHead != nil {
		c.depsHead.prevDep = e
	}
	c.depsHead = e
	return e
}

func (c *compNode) trackSource(src source, ver uint64) {
	if e := c.findDep(src); e != nil {
		e.used = true
		e.seenVersion = ver
		return
	}
	e := c.allocDep(src)
	e.seenVersion = ver
	src.addSub(e)
}

func (c *compNode) depsChangedLocked(rt *Runtime) bool {
	for e := c.depsHead; e != nil; e = e.nextDep {
		v := e.src.ensureFreshLocked(rt, c)
		if v != e.seenVersion {
			return true
		}
	}
	return false
}

func (c *compNode) disposeLocked() bool {
	if c.state == stateDisposed {
		return false
	}
	c.state = stateDisposed
	c.disposed.Store(true)
	if c.executing {
		return false
	}
	c.gen++
	return true
}

// releaseDisposed drops c's dependency links and references.
func (c *compNode) releaseDisposed() {
	if c.depsHead != nil {
		c.unlinkAllDeps()
	}
	c.runFn = nil
	c.owner = nil
	if devhook.Enabled {
		forgetMemoDev(c.memo)
	}
	c.memo = nil
	c.inlineTrack = Track{}
	resetCompDev(c)
}

func markDirtyLocked(rt *Runtime, c *compNode, target compState) {
	if c.state == stateDisposed || c.state >= target {
		return
	}
	c.state = target
	if c.isMemo && c.memo != nil {
		c.memo.mu.RLock()
		for e := c.memo.subsHead; e != nil; e = e.nextSub {
			if e.comp.rt != rt {
				rt.foreignDirty = append(rt.foreignDirty, e.comp)
				continue
			}
			markDirtyLocked(rt, e.comp, stateCheck)
		}
		c.memo.mu.RUnlock()
		return
	}
	if !c.inQueue {
		c.inQueue = true
		rt.queue.push(c)
	}
}

func validateTrack(t *Track) bool {
	if t == nil {
		if !isProduction {
			panic(errcode.New(errcode.RXStaleTrack, "", nil))
		}
		return false
	}
	if t == &untrackedSentinel || t.untracked {
		return false
	}
	if t.node == nil || t.node.gen != t.gen {
		if !isProduction {
			panic(errcode.New(errcode.RXStaleTrack, "", nil))
		}
		return false
	}
	if t.node.disposed.Load() {
		return false
	}
	return true
}
