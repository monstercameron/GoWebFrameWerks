package rxmodel

// WatchSync creates and immediately executes a synchronous reactive Watch bound to owner o.
func (m *Model) WatchSync(o OwnerID, fn func(tr *TrackCtx)) (WatchID, error) {
	on := m.owners[o]
	if on.disposed || fn == nil {
		return InvalidWatchID, nil
	}
	m.nextCID++
	id := WatchID(len(m.watches))
	c := &compNode{
		isMemo:     false,
		memoID:     -1,
		watchID:    id,
		owner:      o,
		ownerDepth: on.depth,
		creationID: m.nextCID,
		state:      StateClean,
		watchFn:    fn,
	}
	m.watches = append(m.watches, c)
	// Prepend newest comp first (matches rx Owner.compsHead).
	on.comps = append([]*compNode{c}, on.comps...)

	c.executing = true
	m.evaluating++
	m.executeWatch(c, true, false, false)
	m.evaluating--
	c.executing = false

	if c.state == StateDisposed {
		m.finishDisposeComp(c)
		if !m.flushing && m.evaluating == 0 {
			return id, m.VerifyInvariants()
		}
		return id, nil
	}
	if c.state != StateClean && !c.inQueue {
		c.inQueue = true
		m.heapPush(c)
	}
	if m.evaluating == 0 && m.batchDepth == 0 && !m.flushing && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return id, err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		if err := m.VerifyInvariants(); err != nil {
			return id, err
		}
	}
	return id, nil
}

// SetSignal updates a Signal's value. Equal values are a no-op (equality cutoff).
func (m *Model) SetSignal(id SignalID, next int) error {
	if m.memoEval > 0 {
		return ErrMemoWrite
	}
	s := m.signals[id]
	if s.val == next {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}
	prev := s.val
	s.val = next
	s.ver++
	m.record(StepEvent{
		Kind:      EventSetSignal,
		Wave:      m.flushGen,
		Signal:    id,
		PrevValue: prev,
		Value:     next,
	})

	subs := make([]*compNode, len(s.subs))
	copy(subs, s.subs)
	if len(subs) == 0 {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}

	if m.flushing || m.evaluating > 0 {
		for _, c := range subs {
			if c.executing {
				c.selfInboxDirty = true
			}
			m.inbox = append(m.inbox, c)
		}
		return nil
	}

	for _, c := range subs {
		m.markDirty(c, StateDirty)
	}
	if m.batchDepth == 0 {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

// BeginBatch increments batchDepth, deferring reactive flushes until outermost EndBatch.
func (m *Model) BeginBatch() {
	m.batchDepth++
	m.record(StepEvent{
		Kind:  EventBeginBatch,
		Wave:  m.flushGen,
		Depth: m.batchDepth,
	})
}

// EndBatch decrements batchDepth and triggers a single coalesced flush when depth hits 0.
func (m *Model) EndBatch() error {
	if m.batchDepth == 0 {
		return nil
	}
	m.batchDepth--
	m.record(StepEvent{
		Kind:  EventEndBatch,
		Wave:  m.flushGen,
		Depth: m.batchDepth,
	})
	if m.batchDepth == 0 && !m.flushing && m.evaluating == 0 && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

// Batch runs fn inside a BeginBatch/EndBatch pair.
func (m *Model) Batch(fn func()) error {
	if fn == nil {
		return nil
	}
	m.BeginBatch()
	fn()
	return m.EndBatch()
}

// Flush synchronously drains all pending reactive computations.
func (m *Model) Flush() error {
	if !m.flushing && m.evaluating == 0 && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

type disposeItem struct {
	owner         OwnerID
	compsToFinish []*compNode
	cleanups      []cleanupHook
}
