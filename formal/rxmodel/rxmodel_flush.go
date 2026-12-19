package rxmodel

func (m *Model) flush() error {
	if m.flushing {
		return nil
	}
	m.flushing = true
	defer func() {
		m.flushing = false
	}()

	m.flushGen++
	gen := m.flushGen
	m.waveSeg++
	m.record(StepEvent{
		Kind:        EventFlushStart,
		Wave:        gen,
		WaveSegment: m.waveSeg,
	})

	for len(m.queue) > 0 || len(m.inbox) > 0 {
		if len(m.inbox) > 0 {
			m.drainInbox()
			if len(m.queue) == 0 {
				continue
			}
		}
		c := m.heapPop()
		c.inQueue = false
		if c.state == StateDisposed || c.executing {
			continue
		}
		if c.lastFlushGen == gen {
			c.flushRuns++
			if c.flushRuns > MaxFlushIterations {
				for len(m.queue) > 0 {
					rem := m.heapPop()
					rem.inQueue = false
				}
				m.inbox = nil
				m.cycleDetected = true
				m.record(StepEvent{
					Kind:       EventCycle,
					Wave:       gen,
					Watch:      c.watchID,
					Owner:      c.owner,
					Depth:      c.ownerDepth,
					CreationID: c.creationID,
				})
				return ErrCycle
			}
		} else {
			c.lastFlushGen = gen
			c.flushRuns = 1
		}

		fromCheck := false
		anyDepChanged := false
		if c.state == StateCheck {
			fromCheck = true
			c.executing = true
			changed := m.depsChanged(c)
			c.executing = false
			if c.state == StateDisposed {
				m.finishDisposeComp(c)
				continue
			}
			if !changed {
				if c.state == StateCheck {
					c.state = StateClean
				}
				m.record(StepEvent{
					Kind:        EventWatchCutoff,
					Wave:        gen,
					WaveSegment: m.waveSeg,
					Watch:       c.watchID,
					Owner:       c.owner,
					Depth:       c.ownerDepth,
					CreationID:  c.creationID,
				})
				continue
			}
			anyDepChanged = true
			c.state = StateDirty
		} else if c.state == StateDirty {
			anyDepChanged = m.anyDepVerChangedNoPull(c) || c.selfInboxDirty
			c.selfInboxDirty = false
		}

		if c.state == StateDirty {
			c.state = StateClean
			c.executing = true
			m.executeWatch(c, false, fromCheck, anyDepChanged)
			c.executing = false
			if c.state == StateDisposed {
				m.finishDisposeComp(c)
			}
		}
	}

	m.record(StepEvent{
		Kind:        EventFlushEnd,
		Wave:        gen,
		WaveSegment: m.waveSeg,
	})
	return nil
}

// --- Dependency Edge Management (exact rx prepend-list semantics) ---

func (m *Model) markDepsUnused(c *compNode) {
	for i := range c.deps {
		c.deps[i].used = false
	}
}

func (m *Model) trackSource(c *compNode, src SourceRef, ver uint64) {
	for i := range c.deps {
		if c.deps[i].src == src {
			c.deps[i].used = true
			c.deps[i].seenVer = ver
			return
		}
	}
	// Prepend new dep edge to match rx compNode.depsHead prepend order.
	e := depEdge{src: src, seenVer: ver, used: true}
	c.deps = append([]depEdge{e}, c.deps...)
	m.addSub(src, c)
}

func (m *Model) unlinkUnusedDeps(c *compNode) {
	out := c.deps[:0]
	for _, e := range c.deps {
		if e.used {
			out = append(out, e)
		} else {
			m.removeSub(e.src, c)
		}
	}
	c.deps = out
}

func (m *Model) unlinkAllDeps(c *compNode) {
	for _, e := range c.deps {
		m.removeSub(e.src, c)
	}
	c.deps = nil
}

func (m *Model) addSub(src SourceRef, c *compNode) {
	if src.Kind == SourceSignal {
		s := m.signals[src.Signal]
		s.subs = append(s.subs, c)
		return
	}
	mc := m.memos[src.Memo]
	mc.subs = append(mc.subs, c)
}

func (m *Model) removeSub(src SourceRef, c *compNode) {
	if src.Kind == SourceSignal {
		s := m.signals[src.Signal]
		s.subs = removeComp(s.subs, c)
		return
	}
	mc := m.memos[src.Memo]
	mc.subs = removeComp(mc.subs, c)
}

func removeComp(slice []*compNode, target *compNode) []*compNode {
	for i, x := range slice {
		if x == target {
			return append(slice[:i], slice[i+1:]...)
		}
	}
	return slice
}
