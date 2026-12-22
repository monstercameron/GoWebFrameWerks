package rx

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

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
