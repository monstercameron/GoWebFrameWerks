package rxmodel

// NewChildOwner creates a synchronous child Owner under parent.
// If parent is already disposed, the new child is created already disposed.
func (m *Model) NewChildOwner(parent OwnerID) OwnerID {
	p := m.owners[parent]
	id := OwnerID(len(m.owners))
	child := &ownerNode{
		id:       id,
		parent:   parent,
		depth:    p.depth + 1,
		disposed: p.disposed,
	}
	m.owners = append(m.owners, child)
	if !p.disposed {
		// Prepend newest child first (matches rx.NewChildOwner firstChild list).
		p.children = append([]OwnerID{id}, p.children...)
	}
	return id
}

// OwnerDisposed reports whether owner o has been disposed.
func (m *Model) OwnerDisposed(o OwnerID) bool {
	return m.owners[o].disposed
}

// OwnerDepth returns the tree depth of owner o (0 for root).
func (m *Model) OwnerDepth(o OwnerID) int {
	return m.owners[o].depth
}

// OnOwnerCleanup registers a LIFO cleanup hook on owner o.
// If o is already disposed, the cleanup runs immediately (matching rx.Owner.OnCleanup).
func (m *Model) OnOwnerCleanup(o OwnerID, label string, fn func()) {
	on := m.owners[o]
	if on.disposed {
		m.record(StepEvent{
			Kind:  EventOwnerCleanup,
			Owner: o,
			Label: label,
		})
		if fn != nil {
			fn()
		}
		return
	}
	m.cleanupSeq++
	on.cleanups = append(on.cleanups, cleanupHook{
		seq:   m.cleanupSeq,
		label: label,
		fn:    fn,
	})
}

// NewSignal creates a new integer Signal with the given initial value.
func (m *Model) NewSignal(initial int) SignalID {
	id := SignalID(len(m.signals))
	m.signals = append(m.signals, &signalNode{
		id:  id,
		val: initial,
		ver: 0,
	})
	return id
}

// PeekSignal reads a Signal's value without dependency tracking.
func (m *Model) PeekSignal(id SignalID) int {
	return m.signals[id].val
}

// NewMemo creates a lazy derived Memo bound to owner o.
func (m *Model) NewMemo(o OwnerID, fn func(tr *TrackCtx) int) MemoID {
	on := m.owners[o]
	m.nextCID++
	id := MemoID(len(m.memos))
	c := &compNode{
		isMemo:     true,
		memoID:     id,
		watchID:    InvalidWatchID,
		owner:      o,
		ownerDepth: on.depth,
		creationID: m.nextCID,
		state:      StateDirty,
		memoFn:     fn,
	}
	m.memos = append(m.memos, c)
	if on.disposed {
		c.state = StateDisposed
		c.disposed = true
	} else {
		// Prepend newest comp first (matches rx Owner.compsHead).
		on.comps = append([]*compNode{c}, on.comps...)
	}
	return id
}

// PeekMemo returns the Memo's up-to-date value without tracking dependencies.
func (m *Model) PeekMemo(id MemoID) (int, error) {
	val, err := m.readMemo(id, nil)
	if err != nil {
		return val, err
	}
	if !m.flushing && m.evaluating == 0 {
		if invErr := m.VerifyInvariants(); invErr != nil {
			return val, invErr
		}
	}
	return val, nil
}
