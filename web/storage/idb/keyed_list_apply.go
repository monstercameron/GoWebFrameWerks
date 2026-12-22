package idb

import (
	"sort"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (c *KeyedCollection[K, T]) lookupStateLocked(key K) (T, bool) {
	if !c.core.publishing {
		return c.list.Peek(key)
	}
	for i := len(c.listOps) - 1; i >= 0; i-- {
		if item, present, decided := c.listOps[i].lookup(key, c.keyFn); decided {
			return item, present
		}
	}
	if c.hasCurrentOp {
		if item, present, decided := c.currentOp.lookup(key, c.keyFn); decided {
			return item, present
		}
	}
	return c.list.Peek(key)
}

// enqueueRollbackLocked must be called with c.core.mu held and always releases c.core.mu.
func (c *KeyedCollection[K, T]) enqueueRollbackLocked(restore []T, remove []K) {
	switch {
	case len(restore) == 0 && len(remove) == 0:
		c.core.mu.Unlock()
	case len(restore) == 1 && len(remove) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: c.keyFn(restore[0]), item: restore[0]})
	case len(restore) == 0 && len(remove) == 1:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: remove[0]})
	case len(restore) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpDeleteMany, keys: remove})
	case len(remove) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpPutMany, items: restore})
	default:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpRollbackBatch, items: restore, keys: remove})
	}
}

// enqueueListOpLocked must be called with c.core.mu held and always releases c.core.mu.
// If another goroutine or outer reactive frame holds the c.core.publishing lease, op
// is appended to c.listOps to be applied in strict FIFO order without deadlocking.
func (c *KeyedCollection[K, T]) enqueueListOpLocked(op listOp[K, T]) {
	if c.core.publishing {
		c.listOps = append(c.listOps, op)
		c.core.mu.Unlock()
		return
	}
	c.core.publishing = true
	c.currentOp = op
	c.hasCurrentOp = true
	c.core.mu.Unlock()
	c.drainListOps(op)
}

func (c *KeyedCollection[K, T]) drainListOps(op listOp[K, T]) {
	finished := false
	defer func() {
		if !finished {
			c.core.mu.Lock()
			c.currentOp = listOp[K, T]{}
			c.hasCurrentOp = false
			c.core.publishing = false
			c.core.mu.Unlock()
		}
	}()
	for {
		c.applyListOp(op)

		c.core.mu.Lock()
		c.currentOp = listOp[K, T]{}
		if len(c.listOps) == 0 {
			c.hasCurrentOp = false
			c.core.publishing = false
			finished = true
			c.core.mu.Unlock()
			return
		}
		op = c.listOps[0]
		c.listOps[0] = listOp[K, T]{}
		c.listOps = c.listOps[1:]
		if len(c.listOps) == 0 {
			c.listOps = c.listOps[:0]
		}
		c.currentOp = op
		c.core.mu.Unlock()
	}
}

func (c *KeyedCollection[K, T]) applyListOp(op listOp[K, T]) {
	c.core.rt.Batch(func() {
		switch op.kind {
		case listOpPut:
			c.applyPutToList(op.key, op.item)
		case listOpDelete:
			c.list.RemoveKey(op.key)
		case listOpPutMany:
			c.applyBatchToList(op.items, op.itemIdx, nil, nil)
		case listOpDeleteMany:
			c.applyBatchToList(nil, nil, op.keys, op.keySet)
		case listOpRollbackBatch:
			c.applyBatchToList(op.items, op.itemIdx, op.keys, op.keySet)
		case listOpReplaceAll:
			c.list.SetAll(op.items)
		}
	})
}

func (c *KeyedCollection[K, T]) sortItems(items []T) {
	if c.less == nil || len(items) <= 1 {
		return
	}
	sort.Stable(&lessSorter[T]{items: items, less: c.less})
}

func (c *KeyedCollection[K, T]) findSortedIdx(untracked *rx.Track, lo, hi int, item T, strict bool) int {
	for lo < hi {
		mid := lo + (hi-lo)/2
		midItem, _ := c.list.At(untracked, mid)
		var goRight bool
		if strict {
			goRight = c.less(midItem, item)
		} else {
			goRight = !c.less(item, midItem)
		}
		if goRight {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (c *KeyedCollection[K, T]) applyPutToList(key K, item T) {
	untracked := rx.Untracked()
	if c.less == nil {
		if idx := c.list.IndexOf(untracked, key); idx >= 0 {
			c.list.SetAt(idx, item)
		} else {
			c.list.Append(item)
		}
		return
	}

	n := c.list.PeekLen()
	if oldIdx := c.list.IndexOf(untracked, key); oldIdx >= 0 {
		leftOK := true
		if oldIdx > 0 {
			prev, _ := c.list.At(untracked, oldIdx-1)
			leftOK = !c.less(item, prev)
		}
		rightOK := true
		if oldIdx+1 < n {
			next, _ := c.list.At(untracked, oldIdx+1)
			rightOK = !c.less(next, item)
		}
		if leftOK && rightOK {
			c.list.SetAt(oldIdx, item)
			return
		}

		var toIdx int
		if !leftOK {
			toIdx = c.findSortedIdx(untracked, 0, oldIdx, item, false)
		} else {
			toIdx = c.findSortedIdx(untracked, oldIdx+1, n, item, true) - 1
		}
		c.list.SetAt(oldIdx, item)
		c.list.MoveKey(key, toIdx)
		return
	}

	if n == 0 {
		c.list.Append(item)
		return
	}
	if last, ok := c.list.At(untracked, n-1); ok && !c.less(item, last) {
		c.list.Append(item)
		return
	}
	if first, ok := c.list.At(untracked, 0); ok && c.less(item, first) {
		c.list.InsertAt(0, item)
		return
	}
	if lo := c.findSortedIdx(untracked, 1, n, item, false); lo == n {
		c.list.Append(item)
	} else {
		c.list.InsertAt(lo, item)
	}
}

func (c *KeyedCollection[K, T]) applyBatchToList(puts []T, putIdx map[K]int, removes []K, delSet map[K]struct{}) {
	if len(puts) == 0 && len(removes) == 0 {
		return
	}
	if len(puts) == 0 && len(removes) == 1 {
		c.list.RemoveKey(removes[0])
		return
	}
	if len(removes) == 0 && c.list.PeekLen() == 0 {
		if c.less == nil {
			c.list.SetAll(puts)
			return
		}
		out := make([]T, len(puts))
		copy(out, puts)
		c.sortItems(out)
		c.list.SetAll(out)
		return
	}

	if len(removes) > 0 && delSet == nil {
		delSet = buildKeySet(removes)
	}
	if len(puts) > 0 && putIdx == nil {
		putIdx = buildItemIndex(puts, c.keyFn)
	}

	cur := c.list.PeekAll()
	var replaced []bool
	newCount := len(puts)
	if newCount > 0 {
		replaced = make([]bool, newCount)
	}
	n := 0
	for _, item := range cur {
		k := c.keyFn(item)
		if delSet != nil {
			if _, drop := delSet[k]; drop {
				continue
			}
		}
		if putIdx != nil {
			if idx, ok := putIdx[k]; ok {
				cur[n] = puts[idx]
				if !replaced[idx] {
					replaced[idx] = true
					newCount--
				}
				n++
				continue
			}
		}
		cur[n] = item
		n++
	}
	if len(puts) == 0 {
		if n == len(cur) {
			return
		}
		clear(cur[n:])
		c.list.SetAll(cur[:n])
		return
	}
	if newCount > 0 {
		if n+newCount <= cap(cur) {
			clear(cur[n:])
			cur = cur[:n]
		} else {
			out := make([]T, n, n+newCount)
			copy(out, cur[:n])
			cur = out
		}
		for i, item := range puts {
			if !replaced[i] {
				cur = append(cur, item)
			}
		}
	} else {
		clear(cur[n:])
		cur = cur[:n]
	}
	c.sortItems(cur)
	c.list.SetAll(cur)
}
