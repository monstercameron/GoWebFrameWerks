package rxmodel

import (
	"fmt"
)

// DisposeOwner synchronously tears down owner o, all descendant owners,
// owned computations, and registered cleanups in exact post-order LIFO order.
func (m *Model) DisposeOwner(o OwnerID) error {
	on := m.owners[o]
	if on.disposed {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}

	// Unlink o from parent's children slice.
	if on.parent >= 0 {
		p := m.owners[on.parent]
		for i, cid := range p.children {
			if cid == o {
				p.children = append(p.children[:i], p.children[i+1:]...)
				break
			}
		}
	}

	// Phase 1: Collect subtree in post-order (children newest-first before parent),
	// marking every owner and computation disposed BEFORE running any cleanup.
	var items []disposeItem
	m.collectDispose(o, &items)

	// Phase 2: Run computation cleanups + unlink deps, then owner cleanups in LIFO order.
	for _, it := range items {
		m.record(StepEvent{
			Kind:  EventOwnerDispose,
			Wave:  m.flushGen,
			Owner: it.owner,
		})
		for _, c := range it.compsToFinish {
			m.finishDisposeComp(c)
		}
		m.runOwnerCleanups(it.owner, it.cleanups)
	}

	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

func (m *Model) collectDispose(o OwnerID, items *[]disposeItem) {
	on := m.owners[o]
	if on.disposed {
		return
	}
	on.disposed = true

	children := on.children
	on.children = nil
	for _, ch := range children {
		m.collectDispose(ch, items)
	}

	comps := on.comps
	on.comps = nil
	cleanups := on.cleanups
	on.cleanups = nil

	var toFinish []*compNode
	for _, c := range comps {
		if c.state == StateDisposed {
			continue
		}
		c.state = StateDisposed
		c.disposed = true
		if !c.executing {
			toFinish = append(toFinish, c)
		}
	}

	*items = append(*items, disposeItem{
		owner:         o,
		compsToFinish: toFinish,
		cleanups:      cleanups,
	})
}

func (m *Model) finishDisposeComp(c *compNode) {
	m.runCompCleanups(c)
	m.unlinkAllDeps(c)
	c.watchFn = nil
	c.memoFn = nil
}

func (m *Model) runCompCleanups(c *compNode) {
	if len(c.cleanups) == 0 {
		return
	}
	hooks := c.cleanups
	c.cleanups = nil
	var prevSeq uint64
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if prevSeq != 0 && h.seq >= prevSeq {
			m.setInvariantErr(fmt.Errorf("%w: Track.OnCleanup out of LIFO order (seq %d after %d)", ErrInvariant, h.seq, prevSeq))
		}
		prevSeq = h.seq
		m.record(StepEvent{
			Kind:  EventCompCleanup,
			Wave:  m.flushGen,
			Memo:  c.memoID,
			Watch: c.watchID,
			Owner: c.owner,
			Label: h.label,
			Depth: c.ownerDepth,
		})
		if h.fn != nil {
			h.fn()
		}
	}
}

func (m *Model) runOwnerCleanups(o OwnerID, hooks []cleanupHook) {
	var prevSeq uint64
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if prevSeq != 0 && h.seq >= prevSeq {
			m.setInvariantErr(fmt.Errorf("%w: Owner.OnCleanup out of LIFO order on owner %d (seq %d after %d)", ErrInvariant, o, h.seq, prevSeq))
		}
		prevSeq = h.seq
		m.record(StepEvent{
			Kind:  EventOwnerCleanup,
			Wave:  m.flushGen,
			Owner: o,
			Label: h.label,
		})
		if h.fn != nil {
			h.fn()
		}
	}
}

// --- Push / Pull Scheduler Internals ---

func (m *Model) markDirty(c *compNode, target CompState) {
	if c.state == StateDisposed || c.state >= target {
		return
	}
	c.state = target
	if c.isMemo {
		for _, sub := range c.subs {
			m.markDirty(sub, StateCheck)
		}
		return
	}
	if !c.inQueue {
		c.inQueue = true
		m.heapPush(c)
	}
}

func (m *Model) drainInbox() {
	if len(m.inbox) > 0 {
		m.waveSeg++
		m.record(StepEvent{
			Kind:        EventInboxDrain,
			Wave:        m.flushGen,
			WaveSegment: m.waveSeg,
		})
	}
	for len(m.inbox) > 0 {
		batch := m.inbox
		m.inbox = nil
		for _, c := range batch {
			m.markDirty(c, StateDirty)
		}
	}
}
