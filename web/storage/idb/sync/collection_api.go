package idbsync

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// List returns the live reactive sorted KeyedList of records.
func (c *Collection[T]) List() *rx.KeyedList[string, T] {
	if c == nil {
		return nil
	}
	return c.engine.List()
}

// Status returns the current SyncStatus and subscribes t.
func (c *Collection[T]) Status(t *rx.Track) SyncStatus {
	if c == nil {
		return StatusIdle
	}
	return c.engine.Status(t)
}

// PendingCount returns the number of pending outbox mutations and subscribes t.
func (c *Collection[T]) PendingCount(t *rx.Track) int {
	if c == nil {
		return 0
	}
	return c.engine.PendingCount(t)
}

// IsLeader reports whether this tab leads the shared connection and subscribes
// t. When ShareConnection is false it is always true until Close.
func (c *Collection[T]) IsLeader(t *rx.Track) bool {
	if c == nil {
		return false
	}
	return c.isLeaderSig.Get(t)
}

// Err returns the last error and subscribes t.
func (c *Collection[T]) Err(t *rx.Track) error {
	if c == nil {
		return nil
	}
	return c.engine.Err(t)
}

// Presence returns the deterministically sorted list of active peer presence
// states across connected tabs and subscribes t.
func (c *Collection[T]) Presence(t *rx.Track) []PeerState {
	if c == nil {
		return nil
	}
	return c.presenceSig.Get(t)
}

// Cursor returns the last server cursor persisted from a Pull or ApplyDelta.
func (c *Collection[T]) Cursor() int64 {
	if c == nil {
		return 0
	}
	return c.engine.Cursor()
}

// PeerID returns this collection instance's peer identifier.
func (c *Collection[T]) PeerID() string {
	if c == nil {
		return ""
	}
	return c.peerID
}

// SetPresence publishes or updates peer presence state locally and broadcasts
// it to all sibling tabs on the BroadcastChannel. When peerID is empty, this
// collection's PeerID is used.
func (c *Collection[T]) SetPresence(peerID, activeKey, status string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if peerID == "" {
		peerID = c.peerID
	}
	nowMs := time.Now().UnixMilli()
	if prev, ok := c.peers[peerID]; ok && nowMs < prev.UpdatedAt {
		nowMs = prev.UpdatedAt
	}
	ps := PeerState{
		PeerID:    peerID,
		ActiveKey: activeKey,
		Status:    status,
		UpdatedAt: nowMs,
	}
	c.peers[peerID] = ps
	c.ownedPeers[peerID] = struct{}{}
	snap := c.sortedPeersLocked()
	c.mu.Unlock()

	c.presenceSig.Set(snap)
	c.postBus(encodeFields("P:set", ps.PeerID, ps.ActiveKey, ps.Status, strconv.FormatInt(ps.UpdatedAt, 10)))
}

// ClearPresence removes peerID from presence tracking and notifies sibling tabs.
func (c *Collection[T]) ClearPresence(peerID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if peerID == "" {
		peerID = c.peerID
	}
	delete(c.peers, peerID)
	delete(c.ownedPeers, peerID)
	snap := c.sortedPeersLocked()
	c.mu.Unlock()

	c.presenceSig.Set(snap)
	c.postBus(encodeFields("P:leave", peerID))
}

// Load reads all records from the local IndexedDB store immediately and
// updates List().
func (c *Collection[T]) Load(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.engine.Load(ctx)
}

// Put writes item locally to IndexedDB immediately, updates List(), enqueues an
// OpPut mutation in the outbox, and broadcasts it to sibling tabs so the leader
// tab can push it to the remote server.
func (c *Collection[T]) Put(ctx context.Context, item T) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.Put(ctx, item); err != nil {
		return err
	}
	id := c.engine.keyFn(item)
	token := c.recordMutToken(id)
	c.postBus(encodeFields("M:put", id, token))
	return nil
}

// Delete removes id locally from IndexedDB immediately, removes it from List(),
// enqueues an OpDelete mutation in the outbox, and broadcasts it to sibling
// tabs so the leader tab can push it to the remote server.
func (c *Collection[T]) Delete(ctx context.Context, id string) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.Delete(ctx, id); err != nil {
		return err
	}
	token := c.recordMutToken(id)
	c.postBus(encodeFields("M:del", id, token))
	return nil
}

// SyncNow synchronizes local outbox mutations and pulls remote deltas.
// When ShareConnection is true and this tab is a follower, SyncNow forwards a
// sync request to the elected leader tab instead of calling Push or Pull
// directly, ensuring only one tab maintains server connections.
func (c *Collection[T]) SyncNow(ctx context.Context) error {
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
		c.engine.statusSig.Set(c.engine.statusForError(err))
		return err
	}

	if c.shareConnection && !c.isLeaderNow() {
		c.mu.Lock()
		c.lastSyncErr = nil
		c.mu.Unlock()
		c.postBus(encodeFields("S:req"))
		c.mu.Lock()
		err := c.lastSyncErr
		c.mu.Unlock()
		return err
	}

	return c.syncAsLeader(ctx)
}
