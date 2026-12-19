package idbsync

import (
	"context"
	"strconv"
)

func (c *Collection[T]) syncAsLeader(ctx context.Context) error {
	c.engine.syncMu.Lock()

	if err := c.engine.checkReady(); err != nil {
		c.engine.syncMu.Unlock()
		return err
	}

	c.engine.statusSig.Set(StatusSyncing)

	snapEntries := c.engine.snapshotOutbox()
	pushedPairs := make([]string, 0, len(snapEntries)*2)
	var pushedDeletes map[string]struct{}

	// Step 1: Push pending outbox mutations.
	if len(snapEntries) > 0 && c.engine.push != nil {
		muts := make([]Mutation[T], len(snapEntries))
		c.mu.Lock()
		for i, entry := range snapEntries {
			muts[i] = entry.mut
			pushedPairs = append(pushedPairs, entry.mut.ID, c.mutTokens[entry.mut.ID])
		}
		c.mu.Unlock()

		if err := c.engine.push(ctx, muts); err != nil {
			st := c.engine.statusForError(err)
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(st)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(st)), err.Error()))
			return err
		}

		pushedDeletes = pushedDeleteIDs(snapEntries)
		remaining := c.engine.clearPushed(snapEntries)
		c.clearMatchingMutTokens(pushedPairs)
		c.engine.pendingSig.Set(remaining)
	}

	// Step 2: Pull remote deltas and merge with local IndexedDB state.
	if c.engine.pull != nil {
		since := c.engine.Cursor()
		remoteItems, deletedIDs, serverCursor, err := c.engine.pull(ctx, since)
		if err != nil {
			st := c.engine.statusForError(err)
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(st)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(st)), err.Error()))
			return err
		}

		merged, err := c.engine.applyRemoteDeltaProtected(ctx, remoteItems, deletedIDs, pushedDeletes)
		if err != nil {
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(StatusError)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(StatusError)), err.Error()))
			return err
		}

		c.advanceCursor(serverCursor)
		c.engine.sortItems(merged)
		c.engine.list.SetAll(merged)
	}

	cursor := c.engine.Cursor()
	c.engine.errSig.Set(nil)
	c.engine.statusSig.Set(StatusIdle)
	c.engine.syncMu.Unlock()

	fields := make([]string, 0, 2+len(pushedPairs))
	fields = append(fields, "S:done", strconv.FormatInt(cursor, 10))
	fields = append(fields, pushedPairs...)
	c.postBus(encodeFields(fields...))
	return nil
}

// ApplyDelta merges a live remote Delta[T] atomically into IndexedDB using
// OnConflict, updates List() and the sync cursor, and broadcasts the update
// to all sibling tabs.
func (c *Collection[T]) ApplyDelta(ctx context.Context, delta Delta[T]) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = c.ctx
	}
	if err := ctx.Err(); err != nil {
		c.engine.errSig.Set(err)
		return err
	}

	c.engine.syncMu.Lock()
	if err := c.engine.checkReady(); err != nil {
		c.engine.syncMu.Unlock()
		return err
	}

	merged, err := c.engine.applyRemoteDelta(ctx, delta.Upserts, delta.Deletes)
	if err != nil {
		c.engine.errSig.Set(err)
		c.engine.syncMu.Unlock()
		return err
	}

	c.advanceCursor(delta.Cursor)
	cursor := c.engine.Cursor()
	c.engine.sortItems(merged)
	c.engine.list.SetAll(merged)
	c.engine.errSig.Set(nil)
	c.engine.syncMu.Unlock()

	c.postBus(encodeFields("S:delta", strconv.FormatInt(cursor, 10)))
	return nil
}

// Close releases resources owned by Collection, resigns leadership if active,
// removes any presence entries announced by this tab, stops DeltaStream
// consumption, and closes the underlying Engine. Close is idempotent.
func (c *Collection[T]) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	wasLeader := c.isLeader
	c.isLeader = false
	stopAfter := c.stopAfter
	c.stopAfter = nil
	stopStream := c.stopStream
	c.stopStream = nil
	bus := c.bus
	ownBus := c.ownBus
	leaderBus := c.leaderBus
	ownLeaderBus := c.ownLeaderBus
	leavePeers := make([]string, 0, len(c.ownedPeers))
	for id := range c.ownedPeers {
		leavePeers = append(leavePeers, id)
	}
	c.ownedPeers = nil
	c.mu.Unlock()

	c.isLeaderSig.Set(false)

	if stopStream != nil {
		stopStream()
		c.streamWG.Wait()
	}
	if stopAfter != nil {
		stopAfter()
	}

	if bus != nil {
		for _, id := range leavePeers {
			_ = bus.Post(encodeFields("P:leave", id))
		}
	}
	if wasLeader && c.shareConnection && c.extLeader == nil && leaderBus != nil {
		_ = leaderBus.Post(encodeFields("L:resign", c.peerID))
	}

	c.engine.Close()

	if ownLeaderBus && leaderBus != nil && leaderBus != bus {
		_ = leaderBus.Close()
	}
	if ownBus && bus != nil {
		_ = bus.Close()
	}
}

func (c *Collection[T]) isLeaderNow() bool {
	c.mu.Lock()
	v := c.isLeader
	c.mu.Unlock()
	return v
}

func (c *Collection[T]) isClosed() bool {
	c.mu.Lock()
	v := c.closed
	c.mu.Unlock()
	return v
}

func (c *Collection[T]) setLeadership(leader bool, knownLeader string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	changed := c.isLeader != leader
	c.isLeader = leader
	if knownLeader != "" {
		c.knownLeader = knownLeader
	} else if leader {
		c.knownLeader = c.peerID
	}
	c.mu.Unlock()

	if changed {
		c.isLeaderSig.Set(leader)
	}
	if leader {
		c.ensureDeltaStream()
	} else {
		c.stopDeltaStream()
	}
}

func (c *Collection[T]) startLeaderElection() {
	c.postLeader(encodeFields("L:hello", c.peerID))

	c.mu.Lock()
	if c.closed || c.knownLeader != "" {
		c.mu.Unlock()
		return
	}
	c.isLeader = true
	c.knownLeader = c.peerID
	c.mu.Unlock()

	c.isLeaderSig.Set(true)
	c.ensureDeltaStream()
	c.postLeader(encodeFields("L:leader", c.peerID))
}

func (c *Collection[T]) ensureDeltaStream() {
	if c.deltaStream == nil {
		return
	}
	c.mu.Lock()
	if c.closed || !c.isLeader || c.stopStream != nil {
		c.mu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(c.ctx)
	c.stopStream = cancel
	ch := c.deltaStream
	c.streamWG.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.streamWG.Done()
		for {
			select {
			case <-streamCtx.Done():
				return
			case delta, ok := <-ch:
				if !ok {
					return
				}
				if streamCtx.Err() != nil {
					return
				}
				_ = c.ApplyDelta(streamCtx, delta)
			}
		}
	}()
}

func (c *Collection[T]) stopDeltaStream() {
	c.mu.Lock()
	stop := c.stopStream
	c.stopStream = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
		c.streamWG.Wait()
	}
}
