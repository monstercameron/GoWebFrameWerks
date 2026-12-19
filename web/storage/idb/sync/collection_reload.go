package idbsync

import (
	"cmp"
	"runtime"
	"slices"
	"strconv"
)

func (c *Collection[T]) reloadFromIDB() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if runtime.GOOS == "js" {
		if c.reloadPending {
			c.mu.Unlock()
			return
		}
		c.reloadPending = true
		c.mu.Unlock()
		go func() {
			_ = c.engine.Load(c.ctx)
			c.mu.Lock()
			c.reloadPending = false
			c.mu.Unlock()
		}()
		return
	}
	c.mu.Unlock()

	_ = c.engine.Load(c.ctx)
}

func (c *Collection[T]) recordMutToken(id string) string {
	c.mu.Lock()
	c.mutSeq++
	tok := c.peerID + "#" + strconv.FormatUint(c.mutSeq, 10)
	c.mutTokens[id] = tok
	c.mu.Unlock()
	return tok
}

func (c *Collection[T]) clearMatchingMutTokens(pairs []string) {
	c.mu.Lock()
	for i := 0; i+1 < len(pairs); i += 2 {
		id, tok := pairs[i], pairs[i+1]
		if c.mutTokens[id] == tok {
			delete(c.mutTokens, id)
		}
	}
	c.mu.Unlock()
}

func (c *Collection[T]) clearFollowerPushed(pairs []string) {
	pushed := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		pushed[pairs[i]] = pairs[i+1]
	}

	c.mu.Lock()
	c.engine.mu.Lock()
	kept := c.engine.outbox[:0]
	newIdx := make(map[string]int, len(c.engine.outbox))
	for _, entry := range c.engine.outbox {
		id := entry.mut.ID
		if tok, ok := pushed[id]; ok && c.mutTokens[id] == tok {
			delete(c.mutTokens, id)
			continue
		}
		newIdx[id] = len(kept)
		kept = append(kept, entry)
	}
	clear(c.engine.outbox[len(kept):])
	c.engine.outbox = kept
	c.engine.outboxIdx = newIdx
	remaining := len(c.engine.outbox)
	c.engine.mu.Unlock()
	c.mu.Unlock()

	c.engine.pendingSig.Set(remaining)
}

func (c *Collection[T]) advanceCursor(serverCursor int64) {
	c.engine.mu.Lock()
	if serverCursor > c.engine.cursor {
		c.engine.cursor = serverCursor
	}
	c.engine.mu.Unlock()
}

func (c *Collection[T]) sortedPeersLocked() []PeerState {
	if len(c.peers) == 0 {
		return nil
	}
	out := make([]PeerState, 0, len(c.peers))
	for _, ps := range c.peers {
		out = append(out, ps)
	}
	slices.SortFunc(out, func(a, b PeerState) int {
		return cmp.Compare(a.PeerID, b.PeerID)
	})
	return out
}

func (c *Collection[T]) postBus(data []byte) {
	c.mu.Lock()
	closed := c.closed
	bus := c.bus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(data)
}

func (c *Collection[T]) postLeader(data []byte) {
	c.mu.Lock()
	closed := c.closed
	bus := c.leaderBus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(data)
}
