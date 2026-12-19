package rxmodel

import (
	"fmt"
)

func (m *Model) readMemo(id MemoID, tr *TrackCtx) (int, error) {
	c := m.memos[id]
	if len(m.inbox) > 0 {
		m.drainInbox()
	}
	if c.state != StateClean && c.state != StateDisposed && !c.executing {
		m.ensureMemoFresh(c)
	}
	if m.evaluating == 0 && m.batchDepth == 0 && !m.flushing && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return c.val, err
		}
	}
	val := c.val
	ver := c.ver
	if tr != nil && tr.comp != nil && !tr.comp.disposed {
		// Glitch-freedom check: a live, non-reentrant memo read must be Clean!
		if !c.disposed && !c.executing && c.state != StateClean {
			m.setInvariantErr(fmt.Errorf("%w: glitch detected: memo %d read in state %s", ErrInvariant, id, c.state))
		}
		m.trackSource(tr.comp, memoRef(id), ver)
	}
	return val, nil
}

func (m *Model) ensureSourceFresh(src SourceRef) uint64 {
	if src.Kind == SourceSignal {
		return m.signals[src.Signal].ver
	}
	return m.ensureMemoFresh(m.memos[src.Memo])
}

func (m *Model) sourceVersion(src SourceRef) uint64 {
	if src.Kind == SourceSignal {
		return m.signals[src.Signal].ver
	}
	return m.memos[src.Memo].ver
}

func (m *Model) ensureMemoFresh(c *compNode) uint64 {
	if c.state == StateClean || c.state == StateDisposed || c.executing {
		return c.ver
	}
	if c.state == StateCheck {
		c.executing = true
		changed := m.depsChanged(c)
		c.executing = false
		if c.state == StateDisposed {
			m.finishDisposeComp(c)
			return c.ver
		}
		if !changed {
			if c.state == StateCheck {
				c.state = StateClean
			}
			m.record(StepEvent{
				Kind:        EventMemoCutoff,
				Wave:        m.flushGen,
				WaveSegment: m.waveSeg,
				Memo:        c.memoID,
				Owner:       c.owner,
				Value:       c.val,
			})
			return c.ver
		}
		c.state = StateDirty
	}
	if c.state == StateDirty {
		c.state = StateClean
		c.executing = true
		m.evaluating++
		m.evaluateMemo(c)
		m.evaluating--
		c.executing = false
		if c.state == StateDisposed {
			m.finishDisposeComp(c)
		}
	}
	return c.ver
}

func (m *Model) evaluateMemo(c *compNode) {
	if c.disposed {
		return
	}
	alive := !m.owners[c.owner].disposed && !c.disposed
	m.runCompCleanups(c)
	m.markDepsUnused(c)
	m.memoEval++
	next := c.memoFn(&TrackCtx{m: m, comp: c})
	m.memoEval--
	m.unlinkUnusedDeps(c)

	prevVal := c.val
	changed := c.ver == 0 || c.val != next
	if changed {
		c.val = next
		c.ver++
	}
	m.record(StepEvent{
		Kind:        EventMemoEval,
		Wave:        m.flushGen,
		WaveSegment: m.waveSeg,
		Memo:        c.memoID,
		Owner:       c.owner,
		Depth:       c.ownerDepth,
		CreationID:  c.creationID,
		PrevValue:   prevVal,
		Value:       c.val,
		AliveAtExec: alive,
		MemoChanged: changed,
	})
}

func (m *Model) depsChanged(c *compNode) bool {
	for i := 0; i < len(c.deps); i++ {
		e := c.deps[i]
		v := m.ensureSourceFresh(e.src)
		if v != e.seenVer {
			return true
		}
	}
	return false
}

func (m *Model) anyDepVerChangedNoPull(c *compNode) bool {
	for i := 0; i < len(c.deps); i++ {
		e := c.deps[i]
		if m.sourceVersion(e.src) != e.seenVer {
			return true
		}
	}
	return false
}

func (m *Model) executeWatch(c *compNode, initial, fromCheck, anyDepChanged bool) {
	if c.disposed {
		return
	}
	alive := !m.owners[c.owner].disposed && !c.disposed
	m.runCompCleanups(c)
	m.markDepsUnused(c)
	m.record(StepEvent{
		Kind:          EventWatchExec,
		Wave:          m.flushGen,
		WaveSegment:   m.waveSeg,
		Watch:         c.watchID,
		Owner:         c.owner,
		Depth:         c.ownerDepth,
		CreationID:    c.creationID,
		Initial:       initial,
		AliveAtExec:   alive,
		FromCheck:     fromCheck,
		AnyDepChanged: anyDepChanged,
	})
	c.watchFn(&TrackCtx{m: m, comp: c})
	m.unlinkUnusedDeps(c)
}
