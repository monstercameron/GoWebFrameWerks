package rxmodel

import (
	"fmt"
)

// Trace returns a copy of all recorded StepEvents.
func (m *Model) Trace() Trace {
	cp := make(Trace, len(m.trace))
	copy(cp, m.trace)
	return cp
}

// ResetTrace clears the recorded trace (without altering scheduler state).
func (m *Model) ResetTrace() {
	m.trace = nil
}

// CycleDetected reports whether the cycle guard has fired.
func (m *Model) CycleDetected() bool {
	return m.cycleDetected
}

// MemoState returns the current CompState of memo id.
func (m *Model) MemoState(id MemoID) CompState {
	return m.memos[id].state
}

// WatchState returns the current CompState of watch id.
func (m *Model) WatchState(id WatchID) CompState {
	return m.watches[id].state
}

// MemoDeps returns a snapshot of the active dependency sources of memo id.
func (m *Model) MemoDeps(id MemoID) []SourceRef {
	deps := m.memos[id].deps
	out := make([]SourceRef, len(deps))
	for i, d := range deps {
		out[i] = d.src
	}
	return out
}

// WatchDeps returns a snapshot of the active dependency sources of watch id.
func (m *Model) WatchDeps(id WatchID) []SourceRef {
	deps := m.watches[id].deps
	out := make([]SourceRef, len(deps))
	for i, d := range deps {
		out[i] = d.src
	}
	return out
}

// VerifyInvariants checks ALL formal safety invariants of the reactivity engine:
//  1. Runtime-detected LIFO cleanup or mid-execution glitch violations
//  2. InvCleanDisposal: cascading owner disposal, disposed comps retain 0 edges,
//     disposed comps never execute
//  3. Graph edge symmetry between comp.deps and source.subs
//  4. InvTopoOrder: strict (ownerDepth ASC, creationID ASC) order within every
//     uninterrupted flush wave segment
//  5. InvEarlyCutoff & InvGlitchFree: no flush watch execution without changed
//     dependencies; every clean computation's seenVer equals current source version
//  6. Quiescence consistency: outside batches/flushes (and absent cycle abort),
//     no live watch remains dirty/check or queued
func (m *Model) VerifyInvariants() error {
	if m.invariantErr != nil {
		return m.invariantErr
	}

	// 1. InvCleanDisposal: owner hierarchy cascading disposal
	for _, o := range m.owners {
		if o.parent >= 0 && m.owners[o.parent].disposed && !o.disposed {
			return fmt.Errorf("%w: InvCleanDisposal: child owner %d alive under disposed parent %d", ErrInvariant, o.id, o.parent)
		}
		if o.disposed && len(o.children) > 0 {
			return fmt.Errorf("%w: InvCleanDisposal: disposed owner %d still retains children %v", ErrInvariant, o.id, o.children)
		}
		if o.disposed && len(o.comps) > 0 {
			return fmt.Errorf("%w: InvCleanDisposal: disposed owner %d still retains %d comps", ErrInvariant, o.id, len(o.comps))
		}
	}

	allComps := make([]*compNode, 0, len(m.memos)+len(m.watches))
	allComps = append(allComps, m.memos...)
	allComps = append(allComps, m.watches...)

	// 2. InvCleanDisposal & InvEarlyCutoff/InvGlitchFree on all computations
	for _, c := range allComps {
		if m.owners[c.owner].disposed && c.state != StateDisposed {
			return fmt.Errorf("%w: InvCleanDisposal: comp cid=%d alive (state=%s) under disposed owner %d", ErrInvariant, c.creationID, c.state, c.owner)
		}
		if c.state == StateDisposed && !c.executing {
			if len(c.deps) != 0 {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d retains %d dep edges", ErrInvariant, c.creationID, len(c.deps))
			}
			if len(c.cleanups) != 0 {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d retains %d unrun cleanups", ErrInvariant, c.creationID, len(c.cleanups))
			}
		}
		// Edge symmetry: every dep in c.deps must appear in src.subs
		for _, d := range c.deps {
			if !m.hasSub(d.src, c) {
				return fmt.Errorf("%w: dep edge symmetry broken: comp cid=%d has dep %+v missing from subs", ErrInvariant, c.creationID, d.src)
			}
		}
		// Clean computation version consistency (when inbox is empty and not executing)
		if len(m.inbox) == 0 && !c.executing && c.state == StateClean && !m.cycleDetected {
			for _, d := range c.deps {
				curVer := m.sourceVersion(d.src)
				if d.seenVer != curVer {
					return fmt.Errorf("%w: InvGlitchFree/InvEarlyCutoff: clean comp cid=%d has stale seenVer=%d != curVer=%d for %+v",
						ErrInvariant, c.creationID, d.seenVer, curVer, d.src)
				}
			}
		}
	}

	// 3. Reverse edge symmetry: no subscriber list may contain a disposed non-executing comp or missing edge
	for _, s := range m.signals {
		for _, sub := range s.subs {
			if sub.state == StateDisposed && !sub.executing {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d still subscribed to signal %d", ErrInvariant, sub.creationID, s.id)
			}
			if !hasDep(sub, signalRef(s.id)) {
				return fmt.Errorf("%w: sub edge symmetry broken: signal %d lists comp cid=%d without matching dep", ErrInvariant, s.id, sub.creationID)
			}
		}
	}
	for _, mc := range m.memos {
		for _, sub := range mc.subs {
			if sub.state == StateDisposed && !sub.executing {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d still subscribed to memo %d", ErrInvariant, sub.creationID, mc.memoID)
			}
			if !hasDep(sub, memoRef(mc.memoID)) {
				return fmt.Errorf("%w: sub edge symmetry broken: memo %d lists comp cid=%d without matching dep", ErrInvariant, mc.memoID, sub.creationID)
			}
		}
	}

	// 4. Trace invariants: InvCleanDisposal, InvTopoOrder, InvEarlyCutoff
	var hasPrev bool
	var prevEv StepEvent
	for i, ev := range m.trace {
		switch ev.Kind {
		case EventFlushStart, EventInboxDrain, EventFlushEnd:
			hasPrev = false
		case EventMemoEval:
			if !ev.AliveAtExec {
				return fmt.Errorf("%w: InvCleanDisposal: disposed memo %d evaluated at trace[%d]", ErrInvariant, ev.Memo, i)
			}
		case EventWatchExec:
			if !ev.AliveAtExec {
				return fmt.Errorf("%w: InvCleanDisposal: disposed watch %d executed at trace[%d]", ErrInvariant, ev.Watch, i)
			}
			if !ev.Initial {
				if !ev.AnyDepChanged {
					return fmt.Errorf("%w: InvEarlyCutoff: watch %d executed at trace[%d] with no changed dependency (fromCheck=%v)",
						ErrInvariant, ev.Watch, i, ev.FromCheck)
				}
				if hasPrev && prevEv.Wave == ev.Wave && prevEv.WaveSegment == ev.WaveSegment {
					if !(prevEv.Depth < ev.Depth || (prevEv.Depth == ev.Depth && prevEv.CreationID < ev.CreationID)) {
						return fmt.Errorf("%w: InvTopoOrder: watch %d (depth=%d,cid=%d) ran after watch %d (depth=%d,cid=%d) in wave %d seg %d",
							ErrInvariant, ev.Watch, ev.Depth, ev.CreationID, prevEv.Watch, prevEv.Depth, prevEv.CreationID, ev.Wave, ev.WaveSegment)
					}
				}
				prevEv = ev
				hasPrev = true
			}
		}
	}

	// 5. Quiescence check: when idle, unbatched, and not cycle-aborted, no alive watch is pending
	if m.batchDepth == 0 && !m.flushing && m.evaluating == 0 && len(m.inbox) == 0 && !m.cycleDetected {
		if len(m.queue) != 0 {
			return fmt.Errorf("%w: quiescent model has %d queued watches", ErrInvariant, len(m.queue))
		}
		for _, w := range m.watches {
			if w.state == StateDirty || w.state == StateCheck {
				return fmt.Errorf("%w: quiescent model has live watch %d stuck in state %s", ErrInvariant, w.watchID, w.state)
			}
		}
	}

	return nil
}

func (m *Model) hasSub(src SourceRef, c *compNode) bool {
	var subs []*compNode
	if src.Kind == SourceSignal {
		subs = m.signals[src.Signal].subs
	} else {
		subs = m.memos[src.Memo].subs
	}
	for _, x := range subs {
		if x == c {
			return true
		}
	}
	return false
}

func hasDep(c *compNode, src SourceRef) bool {
	for _, d := range c.deps {
		if d.src == src {
			return true
		}
	}
	return false
}
