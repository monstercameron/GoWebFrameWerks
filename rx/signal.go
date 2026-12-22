package rx

import (
	"context"
	"runtime"
	"strings"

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

// Signal holds a fine-grained reactive value of type T.
type Signal[T any] struct {
	mu        rwMutex
	val       T
	eq        func(a, b T) bool
	builtinEq bool
	ver       atomicUint64
	subsHead  *depEdge
	subsTail  *depEdge
	devKey    string
}

// New creates a new Signal for a comparable type using == equality.
// Slices, maps, funcs and structs that contain them are not comparable; use
// NewEqual with an explicit equality predicate for those types.
func New[T comparable](initial T) *Signal[T] {
	s := &Signal[T]{
		val:       initial,
		eq:        func(a, b T) bool { return a == b },
		builtinEq: true,
	}
	if devhook.Enabled {
		s.registerAutoName(2)
	}
	return s
}

// NewEqual creates a new Signal with a custom equality predicate.
func NewEqual[T any](initial T, eq func(a, b T) bool) *Signal[T] {
	if eq == nil {
		eq = func(_, _ T) bool { return false }
	}
	s := &Signal[T]{
		val: initial,
		eq:  eq,
	}
	if devhook.Enabled {
		s.registerAutoName(2)
	}
	return s
}

// DevKey registers this Signal under key in internal/devhook when -tags fwdev is enabled.
func (s *Signal[T]) DevKey(key string) *Signal[T] {
	if devhook.Enabled && key != "" {
		// An explicit DevKey replaces the automatic source-location name.
		devhook.UnregisterAutoSignal(s.devKey)
		s.devKey = key
		devhook.RegisterSignal(
			key,
			func() any { return s.Peek() },
			func(v any) bool {
				tv, ok := v.(T)
				if !ok {
					return false
				}
				s.Set(tv)
				return true
			},
			"",
		)
	}
	return s
}

func (s *Signal[T]) sourceVersion() uint64 {
	return s.ver.Load()
}

func (s *Signal[T]) ensureFreshLocked(_ *Runtime, _ *compNode) uint64 {
	return s.ver.Load()
}

func (s *Signal[T]) addSubLocked(e *depEdge) {
	linkSub(&s.subsHead, &s.subsTail, e)
}

// linkSub appends e to the subscriber list delimited by head and tail. It is
// kept out of line and non-generic so every Signal value type shares one copy.
//
//go:noinline
func linkSub(head, tail **depEdge, e *depEdge) {
	e.prevSub = *tail
	e.nextSub = nil
	if *tail != nil {
		(*tail).nextSub = e
	} else {
		*head = e
	}
	*tail = e
}

// unlinkSub removes e from the subscriber list delimited by head and tail.
//
//go:noinline
func unlinkSub(head, tail **depEdge, e *depEdge) {
	if e.prevSub != nil {
		e.prevSub.nextSub = e.nextSub
	} else if *head == e {
		*head = e.nextSub
	}
	if e.nextSub != nil {
		e.nextSub.prevSub = e.prevSub
	} else if *tail == e {
		*tail = e.prevSub
	}
	e.prevSub = nil
	e.nextSub = nil
}

func (s *Signal[T]) addSub(e *depEdge) {
	s.mu.Lock()
	s.addSubLocked(e)
	s.mu.Unlock()
}

func (s *Signal[T]) removeSub(e *depEdge) {
	s.mu.Lock()
	unlinkSub(&s.subsHead, &s.subsTail, e)
	s.mu.Unlock()
}

// Get reads the Signal's current value and subscribes t's computation if t is tracked.
//
// Pass the *Track that a reactive closure received (a memo, effect, WatchSync
// or component render), and call Get only inside that closure. Event handlers
// such as h.Click, timers and goroutines are not reactive closures, so there
// use Peek(), or Get(rx.Untracked()) where the read should look like the tracked
// form. Get(nil) is a bug: development builds panic with FW-RX-STALE-TRACK, so a
// handler that calls it stops partway, after the writes before it have
// committed. Production builds treat nil as an untracked read.
func (s *Signal[T]) Get(t *Track) T {
	if t == &untrackedSentinel {
		// Untracked reads are the hottest path; keep them inline instead of
		// paying for the shared out-of-line lookup below.
		s.mu.RLock()
		val := s.val
		s.mu.RUnlock()
		return val
	}
	c, e := trackedDep(t, s)
	s.mu.RLock()
	val := s.val
	ver := s.ver.Load()
	s.mu.RUnlock()
	if c == nil {
		return val
	}
	if e != nil {
		// Already linked in s.subsHead before the read above: any concurrent
		// Set after RUnlock will observe e and notify c.
		e.used = true
		e.seenVersion = ver
		return val
	}
	return s.getFirstSub(c)
}

// trackedDep validates t and, when it tracks a live computation, returns that
// computation and its existing dependency edge on src (nil on first read). It
// returns a nil computation for untracked reads. It is out of line and
// non-generic so every Signal value type shares one copy of the lookup.
//
//go:noinline
func trackedDep(t *Track, src source) (*compNode, *depEdge) {
	if !validateTrack(t) {
		return nil, nil
	}
	c := t.node
	return c, c.findDep(src)
}

//go:noinline
func (s *Signal[T]) getFirstSub(c *compNode) T {
	// First-time subscription: link into s.subsHead and snapshot val/ver under
	// a single write lock so a concurrent Set cannot slip between read and
	// subscribe and miss notifying c.
	e := c.allocDep(s)
	s.mu.Lock()
	s.addSubLocked(e)
	val := s.val
	ver := s.ver.Load()
	e.seenVersion = ver
	s.mu.Unlock()
	return val
}

// Peek reads the Signal's current value without tracking dependencies.
func (s *Signal[T]) Peek() T {
	s.mu.RLock()
	val := s.val
	s.mu.RUnlock()
	return val
}

// Set updates the Signal's value and notifies subscribers if the value changed.
func (s *Signal[T]) Set(next T) {
	checkMemoWrite()
	if !s.builtinEq {
		// The custom comparator may read this Signal (Peek, Get), so it runs
		// without mu held. The result is only trusted if no write landed in
		// between; ver is monotonic, so an unchanged ver means cur is still
		// the stored value. Otherwise retry against the new value.
		for {
			s.mu.RLock()
			cur := s.val
			ver := s.ver.Load()
			s.mu.RUnlock()
			same := s.eq(cur, next)
			s.mu.Lock()
			if s.ver.Load() != ver {
				s.mu.Unlock()
				continue
			}
			if same {
				s.mu.Unlock()
				return
			}
			s.val = next
			s.ver.Add(1)
			notifyAfterSet(&s.mu, s.subsHead, s.devKey)
			return
		}
	}

	s.mu.Lock()
	unlocked := false
	if !noLock {
		defer func() {
			if !unlocked {
				s.mu.Unlock()
			}
		}()
	}
	if s.eq(s.val, next) {
		unlocked = true
		s.mu.Unlock()
		return
	}
	s.val = next
	s.ver.Add(1)
	unlocked = true
	notifyAfterSet(&s.mu, s.subsHead, s.devKey)
}

// setChecked updates the Signal's value assuming the caller already verified inequality.
func (s *Signal[T]) setChecked(next T) {
	checkMemoWrite()

	s.mu.Lock()
	s.val = next
	s.ver.Add(1)
	notifyAfterSet(&s.mu, s.subsHead, s.devKey)
}

// notifyAfterSet releases mu, which the caller holds with the new value
// already stored, and wakes the subscribers linked from head. It is not
// generic so that the notification path is compiled once rather than once per
// Signal value type, which saves about 700 bytes of client Wasm per type.
func notifyAfterSet(mu *rwMutex, head *depEdge, devKey string) {
	if head == nil {
		mu.Unlock()
		if devhook.Enabled && devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
		}
		return
	}
	if head.nextSub == nil {
		c := head.comp
		mu.Unlock()
		if devhook.Enabled && devKey != "" {
			devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
		}
		notifySingleSub(c)
		return
	}
	var stackSubs [8]*compNode
	subs := stackSubs[:0]
	for e := head; e != nil; e = e.nextSub {
		subs = append(subs, e.comp)
	}
	mu.Unlock()
	if devhook.Enabled && devKey != "" {
		devhook.RecordCausal(devhook.CausalEvent{Kind: "signal.set", Target: devKey})
	}
	notifySubscribers(subs)
}

func notifySingleSub(c *compNode) {
	rt := c.rt
	if rt == nil {
		return
	}
	rt.mu.Lock()
	if rt.flushing || rt.evaluating > 0 {
		rt.postInboxLocked(c, stateDirty)
		rt.mu.Unlock()
		return
	}
	markDirtyLocked(rt, c, stateDirty)
	if rt.batchDepth > 0 {
		if len(rt.foreignDirty) == 0 {
			rt.mu.Unlock()
			return
		}
		rt.unlockAndNotify()
		return
	}
	defer rt.unlockAndNotify()
	rt.flushLocked()
}

func notifySubscribers(subs []*compNode) {
	if len(subs) == 0 {
		return
	}
	firstRT := subs[0].rt
	sameRT := firstRT != nil
	if sameRT {
		for i := 1; i < len(subs); i++ {
			if subs[i].rt != firstRT {
				sameRT = false
				break
			}
		}
	}
	if sameRT {
		firstRT.mu.Lock()
		if firstRT.flushing || firstRT.evaluating > 0 {
			for _, c := range subs {
				firstRT.postInboxLocked(c, stateDirty)
			}
			firstRT.mu.Unlock()
			return
		}
		for _, c := range subs {
			markDirtyLocked(firstRT, c, stateDirty)
		}
		if firstRT.batchDepth > 0 {
			if len(firstRT.foreignDirty) == 0 {
				firstRT.mu.Unlock()
				return
			}
			firstRT.unlockAndNotify()
			return
		}
		defer firstRT.unlockAndNotify()
		firstRT.flushLocked()
		return
	}
	notifySubscribersMultiRT(subs, stateDirty)
}

func notifySubscribersMultiRT(subs []*compNode, target compState) {
	// Multi-runtime fallback: post to inbox when target runtime is active, else mark
	// dirty/check per runtime and flush each unique idle/unbatched runtime. Also loop
	// to dispatch any foreign-runtime subscribers discovered on Memo chains with
	// stateCheck so cross-runtime early cutoff is preserved.
	for len(subs) > 0 {
		var seenRTs [4]*Runtime
		rts := seenRTs[:0]
		var extra []*compNode
		for _, c := range subs {
			rt := c.rt
			if rt == nil {
				continue
			}
			rt.mu.Lock()
			if rt.flushing || rt.evaluating > 0 {
				rt.postInboxLocked(c, target)
				rt.mu.Unlock()
				continue
			}
			markDirtyLocked(rt, c, target)
			if len(rt.foreignDirty) > 0 {
				extra = append(extra, rt.foreignDirty...)
				rt.foreignDirty = nil
			}
			rt.mu.Unlock()
			found := false
			for _, existing := range rts {
				if existing == rt {
					found = true
					break
				}
			}
			if !found {
				rts = append(rts, rt)
			}
		}
		for _, rt := range rts {
			var afterFlush func()
			func() {
				rt.mu.Lock()
				defer func() {
					if len(rt.foreignDirty) > 0 {
						extra = append(extra, rt.foreignDirty...)
						rt.foreignDirty = nil
					}
					if rt.didFlush {
						rt.didFlush = false
						afterFlush = rt.afterFlush
					}
					rt.mu.Unlock()
				}()
				if rt.batchDepth == 0 && !rt.flushing && rt.evaluating == 0 {
					rt.flushLocked()
				}
			}()
			if afterFlush != nil {
				afterFlush()
			}
		}
		subs = extra
		target = stateCheck
	}
}

// Update computes the next value from the current value and calls Set.
func (s *Signal[T]) Update(fn func(cur T) T) {
	if fn == nil {
		return
	}
	s.Set(fn(s.Peek()))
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
