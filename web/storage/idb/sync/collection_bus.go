package idbsync

import (
	"errors"
	"runtime"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func (c *Collection[T]) onBusMessage(data []byte) {
	if c.isClosed() {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) == 0 {
		return
	}

	switch fields[0] {
	case "L:hello", "L:leader", "L:resign":
		if c.shareConnection && c.extLeader == nil && c.leaderBus == c.bus {
			c.handleLeaderFields(fields)
		}
	case "M:put":
		if len(fields) >= 3 {
			c.handlePeerPut(fields[1], fields[2])
		}
	case "M:del":
		if len(fields) >= 3 {
			c.handlePeerDelete(fields[1], fields[2])
		}
	case "S:req":
		c.handleSyncRequest()
	case "S:done":
		if len(fields) >= 2 {
			c.handleSyncDone(fields[1], fields[2:])
		}
	case "S:err":
		if len(fields) >= 3 {
			c.handleSyncErr(fields[1], fields[2])
		}
	case "S:delta":
		if len(fields) >= 2 {
			c.handlePeerDelta(fields[1])
		}
	case "P:set":
		if len(fields) >= 5 {
			c.handlePresenceSet(fields[1], fields[2], fields[3], fields[4])
		}
	case "P:leave":
		if len(fields) >= 2 {
			c.handlePresenceLeave(fields[1])
		}
	case "P:req":
		c.handlePresenceReq()
	}
}

func (c *Collection[T]) onLeaderMessage(data []byte) {
	if c.isClosed() || !c.shareConnection || c.extLeader != nil {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) == 0 {
		return
	}
	c.handleLeaderFields(fields)
}

func (c *Collection[T]) handleLeaderFields(fields []string) {
	if len(fields) < 2 {
		return
	}
	otherID := fields[1]
	if otherID == "" || otherID == c.peerID {
		return
	}

	switch fields[0] {
	case "L:hello":
		if c.isLeaderNow() {
			c.postLeader(encodeFields("L:leader", c.peerID))
		}
	case "L:leader":
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		if c.isLeader {
			if otherID < c.peerID {
				// Tie-break: lower PeerID keeps leadership.
				c.isLeader = false
				c.knownLeader = otherID
				c.mu.Unlock()
				c.isLeaderSig.Set(false)
				c.stopDeltaStream()
				return
			}
			c.mu.Unlock()
			c.postLeader(encodeFields("L:leader", c.peerID))
			return
		}
		c.knownLeader = otherID
		c.mu.Unlock()
	case "L:resign":
		c.mu.Lock()
		if c.closed || c.isLeader {
			c.mu.Unlock()
			return
		}
		if c.knownLeader != "" && c.knownLeader != otherID {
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
}

func (c *Collection[T]) handlePeerPut(id, token string) {
	if id == "" || c.isClosed() {
		return
	}
	apply := func() {
		if c.isClosed() {
			return
		}
		if item, found, err := idb.Get[T](c.ctx, c.engine.db, c.engine.store, id, c.engine.codecs...); err == nil && found {
			pending := c.engine.recordMutation(Mutation[T]{
				Kind:      OpPut,
				ID:        id,
				Value:     item,
				UpdatedAt: c.engine.updatedAt(item),
			})
			c.mu.Lock()
			c.mutTokens[id] = token
			c.mu.Unlock()
			c.engine.pendingSig.Set(pending)
		}
		_ = c.engine.Load(c.ctx)
	}

	if runtime.GOOS == "js" {
		go apply()
		return
	}
	apply()
}

func (c *Collection[T]) handlePeerDelete(id, token string) {
	if id == "" || c.isClosed() {
		return
	}
	pending := c.engine.recordMutation(Mutation[T]{
		Kind: OpDelete,
		ID:   id,
	})
	c.mu.Lock()
	c.mutTokens[id] = token
	c.mu.Unlock()
	c.engine.pendingSig.Set(pending)
	c.engine.list.RemoveKey(id)
}

func (c *Collection[T]) handleSyncRequest() {
	if !c.isLeaderNow() || c.isClosed() {
		return
	}
	if runtime.GOOS == "js" {
		c.mu.Lock()
		if c.syncReqPending {
			c.mu.Unlock()
			return
		}
		c.syncReqPending = true
		c.mu.Unlock()
		go func() {
			_ = c.syncAsLeader(c.ctx)
			c.mu.Lock()
			c.syncReqPending = false
			c.mu.Unlock()
		}()
		return
	}
	_ = c.syncAsLeader(c.ctx)
}

func (c *Collection[T]) handleSyncDone(cursorStr string, pushedPairs []string) {
	if c.isClosed() {
		return
	}
	if cur, err := strconv.ParseInt(cursorStr, 10, 64); err == nil {
		c.advanceCursor(cur)
	}
	if len(pushedPairs) >= 2 {
		c.clearFollowerPushed(pushedPairs)
	}
	c.mu.Lock()
	c.lastSyncErr = nil
	c.mu.Unlock()
	c.engine.errSig.Set(nil)
	c.engine.statusSig.Set(StatusIdle)
	c.reloadFromIDB()
}

func (c *Collection[T]) handleSyncErr(statusStr, errMsg string) {
	if c.isClosed() {
		return
	}
	st := StatusError
	if n, err := strconv.Atoi(statusStr); err == nil {
		st = SyncStatus(n)
	}
	var syncErr error
	if st == StatusOffline && errMsg == ErrOffline.Error() {
		syncErr = ErrOffline
	} else if errMsg != "" {
		syncErr = errors.New(errMsg)
	}
	c.mu.Lock()
	c.lastSyncErr = syncErr
	c.mu.Unlock()
	c.engine.errSig.Set(syncErr)
	c.engine.statusSig.Set(st)
}

func (c *Collection[T]) handlePeerDelta(cursorStr string) {
	if c.isClosed() {
		return
	}
	if cur, err := strconv.ParseInt(cursorStr, 10, 64); err == nil {
		c.advanceCursor(cur)
	}
	c.reloadFromIDB()
}

func (c *Collection[T]) handlePresenceSet(peerID, activeKey, status, updatedAtStr string) {
	if peerID == "" || c.isClosed() {
		return
	}
	updatedAt, _ := strconv.ParseInt(updatedAtStr, 10, 64)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if prev, ok := c.peers[peerID]; ok && updatedAt < prev.UpdatedAt {
		c.mu.Unlock()
		return
	}
	c.peers[peerID] = PeerState{
		PeerID:    peerID,
		ActiveKey: activeKey,
		Status:    status,
		UpdatedAt: updatedAt,
	}
	snap := c.sortedPeersLocked()
	c.mu.Unlock()
	c.presenceSig.Set(snap)
}

func (c *Collection[T]) handlePresenceLeave(peerID string) {
	if peerID == "" || c.isClosed() {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if _, exists := c.peers[peerID]; !exists {
		c.mu.Unlock()
		return
	}
	delete(c.peers, peerID)
	snap := c.sortedPeersLocked()
	c.mu.Unlock()
	c.presenceSig.Set(snap)
}

func (c *Collection[T]) handlePresenceReq() {
	c.mu.Lock()
	if c.closed || len(c.ownedPeers) == 0 {
		c.mu.Unlock()
		return
	}
	owned := make([]PeerState, 0, len(c.ownedPeers))
	for id := range c.ownedPeers {
		if ps, ok := c.peers[id]; ok {
			owned = append(owned, ps)
		}
	}
	c.mu.Unlock()

	for _, ps := range owned {
		c.postBus(encodeFields("P:set", ps.PeerID, ps.ActiveKey, ps.Status, strconv.FormatInt(ps.UpdatedAt, 10)))
	}
}
