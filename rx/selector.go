package rx

import (
	"context"
)

const selectorKeySlabSize = 64

// Selector turns a single reactive key signal into O(1) per-key boolean
// subscriptions. When the source key changes from A to B, only subscribers
// watching key A and key B are notified — all other keys perform zero work.
type Selector[K comparable] struct {
	mu         rwMutex
	current    K
	hasVal     bool
	subs       map[K]*selectorKey[K]
	keySlab    []selectorKey[K]
	keySlabIdx int
}

type selectorKey[K comparable] struct {
	mu       rwMutex
	ver      atomicUint64
	pins     atomicInt32
	subsHead *depEdge
	subsTail *depEdge
	parent   *Selector[K]
	key      K
}

func (k *selectorKey[K]) sourceVersion() uint64 {
	return k.ver.Load()
}

func (k *selectorKey[K]) ensureFreshLocked(_ *Runtime, _ *compNode) uint64 {
	return k.ver.Load()
}

func (k *selectorKey[K]) addSub(e *depEdge) {
	k.mu.Lock()
	e.prevSub = k.subsTail
	e.nextSub = nil
	if k.subsTail != nil {
		k.subsTail.nextSub = e
	} else {
		k.subsHead = e
	}
	k.subsTail = e
	k.mu.Unlock()
}

func (k *selectorKey[K]) removeSub(e *depEdge) {
	k.mu.Lock()
	if e.prevSub != nil {
		e.prevSub.nextSub = e.nextSub
	} else if k.subsHead == e {
		k.subsHead = e.nextSub
	}
	if e.nextSub != nil {
		e.nextSub.prevSub = e.prevSub
	} else if k.subsTail == e {
		k.subsTail = e.prevSub
	}
	e.prevSub = nil
	e.nextSub = nil
	empty := k.subsHead == nil && k.pins.Load() == 0
	parent := k.parent
	k.mu.Unlock()
	if empty && parent != nil {
		parent.mu.Lock()
		k.mu.Lock()
		if k.parent == parent {
			if cur, ok := parent.subs[k.key]; ok && cur == k && k.subsHead == nil && k.pins.Load() == 0 {
				delete(parent.subs, k.key)
				var zero K
				k.key = zero
				k.parent = nil
			}
		}
		k.mu.Unlock()
		parent.mu.Unlock()
	}
}

func (k *selectorKey[K]) notify() {
	k.mu.Lock()
	k.ver.Add(1)
	var stackSubs [4]*compNode
	subs := stackSubs[:0]
	for e := k.subsHead; e != nil; e = e.nextSub {
		subs = append(subs, e.comp)
	}
	k.mu.Unlock()

	notifySubscribers(subs)
}

// NewSelector creates an O(1) keyed selection tracker bound to ctx's Owner.
func NewSelector[K comparable](ctx context.Context, source Getter[K]) *Selector[K] {
	s := &Selector[K]{
		subs: make(map[K]*selectorKey[K]),
	}
	WatchSync(ctx, func(t *Track) {
		next := source(t)
		s.mu.Lock()
		if s.hasVal && s.current == next {
			s.mu.Unlock()
			return
		}
		prev := s.current
		hadPrev := s.hasVal
		s.current = next
		s.hasVal = true
		var prevEntry, nextEntry *selectorKey[K]
		if hadPrev {
			prevEntry = s.subs[prev]
		}
		nextEntry = s.subs[next]
		s.mu.Unlock()

		if prevEntry != nil {
			prevEntry.notify()
		}
		if nextEntry != nil {
			nextEntry.notify()
		}
	})
	return s
}

// Is returns whether key equals the selector's current value and subscribes t
// ONLY to changes entering or leaving key (O(1) fanout).
func (s *Selector[K]) Is(t *Track, key K) bool {
	tracked := validateTrack(t)
	s.mu.Lock()
	match := s.hasVal && s.current == key
	var entry *selectorKey[K]
	var ver uint64
	if tracked {
		entry = s.subs[key]
		if entry == nil {
			if s.keySlabIdx >= len(s.keySlab) {
				s.keySlab = make([]selectorKey[K], selectorKeySlabSize)
				s.keySlabIdx = 0
			}
			entry = &s.keySlab[s.keySlabIdx]
			s.keySlabIdx++
			entry.parent = s
			entry.key = key
			s.subs[key] = entry
		}
		ver = entry.ver.Load()
		entry.pins.Add(1)
	}
	s.mu.Unlock()

	if tracked && entry != nil {
		t.node.trackSource(entry, ver)
		entry.pins.Add(-1)
	}
	return match
}

// Peek returns whether key equals the selector's current value without tracking.
func (s *Selector[K]) Peek(key K) bool {
	s.mu.RLock()
	match := s.hasVal && s.current == key
	s.mu.RUnlock()
	return match
}
