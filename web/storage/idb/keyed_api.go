package idb

import (
	"context"
	"sort"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// List returns the live reactive KeyedList of items in the collection.
func (c *KeyedCollection[K, T]) List() *rx.KeyedList[K, T] {
	if c == nil {
		return nil
	}
	return c.list
}

// IsLoading reports whether the collection is loading and subscribes t.
func (c *KeyedCollection[K, T]) IsLoading(t *rx.Track) bool {
	if c == nil {
		return false
	}
	return c.core.loading.Get(t)
}

// Err returns the last error and subscribes t.
func (c *KeyedCollection[K, T]) Err(t *rx.Track) error {
	if c == nil {
		return nil
	}
	return c.core.errSig.Get(t)
}

// Load reads all items from the IndexedDB store, overlays any in-flight optimistic
// mutations (refreshing their rollback base from the freshly loaded snapshot),
// applies the configured Less sort order, and updates List().
func (c *KeyedCollection[K, T]) Load(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	if ctx == nil {
		ctx = c.core.ctx
	}
	if err := c.core.checkStore(); err != nil {
		c.core.errSig.Set(err)
		return err
	}

	c.core.loading.Set(true)
	defer c.core.loading.Set(false)

	c.core.mu.Lock()
	loadStartCommitSeq := c.core.commitSeq
	c.core.mu.Unlock()

	var items []T
	err := c.core.db.ReadTx(ctx, []string{c.core.store}, func(tx *Tx) error {
		f := All[T](tx, c.core.store, c.codecs...)
		Then(tx, f, func(all []T) error {
			items = all
			return nil
		})
		return nil
	})
	if err != nil {
		c.core.errSig.Set(err)
		return err
	}

	c.core.mu.Lock()
	var out []T
	if len(c.pending) == 0 {
		out = items
	} else {
		out = make([]T, 0, len(items)+len(c.pending))
		seenPending := make(map[K]struct{}, len(c.pending))
		for _, item := range items {
			k := c.keyFn(item)
			if op, ok := c.pending[k]; ok {
				if op.prevCommitSeq <= loadStartCommitSeq {
					op.prevItem = item
					op.hadPrev = true
					c.pending[k] = op
				}
				if _, emitted := seenPending[k]; !emitted {
					seenPending[k] = struct{}{}
					if !op.deleted {
						out = append(out, op.item)
					}
				}
				continue
			}
			out = append(out, item)
		}
		var extra []pendingOp[T]
		var zero T
		for k, op := range c.pending {
			if _, inDB := seenPending[k]; !inDB {
				if op.prevCommitSeq <= loadStartCommitSeq {
					op.prevItem = zero
					op.hadPrev = false
					c.pending[k] = op
				}
				if !op.deleted {
					extra = append(extra, op)
				}
			}
		}
		if len(extra) > 1 {
			sort.Sort(pendingSeqSorter[T](extra))
		}
		for _, op := range extra {
			out = append(out, op.item)
		}
	}
	c.sortItems(out)
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpReplaceAll, items: out})

	c.core.errSig.Set(nil)
	return nil
}

// Reload refreshes the collection from IndexedDB.
func (c *KeyedCollection[K, T]) Reload(ctx context.Context) error {
	return c.Load(ctx)
}

// Put optimistically upserts item into List() (maintaining Less sort order when
// configured), enqueues the IndexedDB write on the FIFO WriteQueue, notifies
// peer tabs via BroadcastChannel on success, and invokes any onDone callbacks.
func (c *KeyedCollection[K, T]) Put(item T, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}

	key := c.keyFn(item)
	storeKey := c.formatKey(key)

	c.core.mu.Lock()
	c.core.seq++
	opSeq := c.core.seq
	c.recordPendingLocked(key, item, opSeq, opSeq, false, true)
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: key, item: item})

	c.core.queue.EnqueueDone(func(qctx context.Context) error {
		if err := c.core.checkStore(); err != nil {
			return err
		}
		return Put[T](qctx, c.core.db, c.core.store, storeKey, item, c.codecs...)
	}, func(err error) {
		c.finishSingle(key, item, true, "put:"+storeKey, opSeq, err, onDone)
	})
}

// PutMany optimistically upserts all items into List() in a single publish,
// deduplicating duplicate keys within items (last item wins while preserving
// earliest insertion order), enqueues a single WriteQueue job backed by a
// single IndexedDB WriteTx, notifies peer tabs once on success, and invokes
// any onDone callbacks.
func (c *KeyedCollection[K, T]) PutMany(items []T, onDone ...func(error)) {
	c.PutManyWithProgress(items, nil, onDone...)
}

// PutManyWithProgress behaves like PutMany and additionally invokes onProgress(done, total)
// periodically while encoding and queuing large batches in the IndexedDB transaction.
func (c *KeyedCollection[K, T]) PutManyWithProgress(items []T, onProgress func(done, total int), onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	if len(items) == 0 {
		if onProgress != nil {
			onProgress(0, 0)
		}
		callDone(onDone, nil)
		return
	}

	dedup, indexByKey := c.dedupeItems(items)

	c.core.mu.Lock()
	baseSeq := c.core.seq
	batchOpSeq := baseSeq + uint64(len(dedup))
	c.core.seq = batchOpSeq
	for i, item := range dedup {
		c.recordPendingLocked(c.keyFn(item), item, batchOpSeq, baseSeq+uint64(i)+1, false, true)
	}
	if !c.core.publishing && c.list.PeekLen() == 0 {
		// Fast path: empty list needs no merge or second copy — sort dedup in place
		// before enqueueing so it is immutable for both SetAll and the WriteQueue job.
		c.sortItems(dedup)
		var itemIdx map[K]int
		if c.less == nil {
			itemIdx = indexByKey
		}
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpReplaceAll, items: dedup, itemIdx: itemIdx})
	} else {
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpPutMany, items: dedup, itemIdx: indexByKey})
	}

	c.core.queue.EnqueueDone(func(qctx context.Context) error {
		return c.writeBatch(qctx, dedup, nil, onProgress)
	}, func(err error) {
		c.finishBatch(dedup, nil, batchOpSeq, "put-many", err, onDone)
	})
}

// Replace atomically replaces the entire collection with items in one reactive
// list update and one IndexedDB WriteTx (deleting removed keys and upserting
// all provided items), notifying peer tabs once on success.
func (c *KeyedCollection[K, T]) Replace(items []T, onDone ...func(error)) {
	c.ReplaceWithProgress(items, nil, onDone...)
}

// ReplaceWithProgress behaves like Replace and reports progress via onProgress(done, total).
func (c *KeyedCollection[K, T]) ReplaceWithProgress(items []T, onProgress func(done, total int), onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}

	dedup, nextKeys := c.dedupeItems(items)

	c.core.mu.Lock()
	// Collect keys currently in the live list (or pending) that are absent from items.
	// Using Keys(Untracked()) takes a single RLock and avoids copying T values.
	var removedKeys []K
	if c.list.PeekLen() > 0 {
		liveKeys := c.list.Keys(rx.Untracked())
		n := 0
		for _, k := range liveKeys {
			if _, keep := nextKeys[k]; !keep {
				liveKeys[n] = k
				n++
			}
		}
		clear(liveKeys[n:])
		removedKeys = liveKeys[:n]
	}
	if len(c.pending) > 0 {
		var removedSet map[K]struct{}
		for k, op := range c.pending {
			if op.deleted {
				continue
			}
			if _, keep := nextKeys[k]; keep {
				continue
			}
			if len(removedKeys) > 0 && removedSet == nil {
				removedSet = buildKeySet(removedKeys)
			}
			if removedSet != nil {
				if _, seen := removedSet[k]; seen {
					continue
				}
				removedSet[k] = struct{}{}
			}
			removedKeys = append(removedKeys, k)
		}
	}

	baseSeq := c.core.seq
	batchOpSeq := baseSeq + uint64(len(dedup)+len(removedKeys)+1)
	c.core.seq = batchOpSeq

	for i, item := range dedup {
		c.recordPendingLocked(c.keyFn(item), item, batchOpSeq, baseSeq+uint64(i)+1, false, false)
	}
	var zero T
	for _, rk := range removedKeys {
		c.recordPendingLocked(rk, zero, batchOpSeq, 0, true, false)
	}

	c.sortItems(dedup)
	var itemIdx map[K]int
	if c.less == nil {
		itemIdx = nextKeys
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpReplaceAll, items: dedup, itemIdx: itemIdx})

	c.core.queue.EnqueueDone(func(qctx context.Context) error {
		return c.writeBatch(qctx, dedup, removedKeys, onProgress)
	}, func(err error) {
		c.finishBatch(dedup, removedKeys, batchOpSeq, "replace", err, onDone)
	})
}

// Delete optimistically removes id from List(), enqueues the IndexedDB delete
// on the FIFO WriteQueue, notifies peer tabs via BroadcastChannel on success,
// and invokes any onDone callbacks.
func (c *KeyedCollection[K, T]) Delete(id K, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}

	storeKey := c.formatKey(id)

	c.core.mu.Lock()
	c.core.seq++
	opSeq := c.core.seq
	var zero T
	c.recordPendingLocked(id, zero, opSeq, 0, true, false)
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: id})

	c.core.queue.EnqueueDone(func(qctx context.Context) error {
		if err := c.core.checkStore(); err != nil {
			return err
		}
		return Delete(qctx, c.core.db, c.core.store, storeKey)
	}, func(err error) {
		c.finishSingle(id, zero, false, "del:"+storeKey, opSeq, err, onDone)
	})
}

// DeleteMany optimistically removes all ids from List() in a single publish,
// enqueues a single WriteQueue job backed by a single IndexedDB WriteTx,
// notifies peer tabs once on success, and invokes any onDone callbacks.
func (c *KeyedCollection[K, T]) DeleteMany(ids []K, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	if len(ids) == 0 {
		callDone(onDone, nil)
		return
	}

	uniqueIDs, seen := dedupeKeys(ids)

	c.core.mu.Lock()
	c.core.seq++
	batchOpSeq := c.core.seq
	var zero T
	for _, id := range uniqueIDs {
		c.recordPendingLocked(id, zero, batchOpSeq, 0, true, false)
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpDeleteMany, keys: uniqueIDs, keySet: seen})

	c.core.queue.EnqueueDone(func(qctx context.Context) error {
		return c.writeBatch(qctx, nil, uniqueIDs, nil)
	}, func(err error) {
		c.finishBatch(nil, uniqueIDs, batchOpSeq, "del-many", err, onDone)
	})
}

// Flush waits until all previously enqueued writes and remote reloads on this
// collection's WriteQueue have completed, or until ctx is canceled.
func (c *KeyedCollection[K, T]) Flush(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.core.flush(ctx)
}

// Close releases resources owned by this KeyedCollection (its BroadcastChannel
// and WriteQueue if created by NewKeyedCollection). Close is idempotent.
func (c *KeyedCollection[K, T]) Close() {
	if c == nil {
		return
	}
	c.core.close()
}

func (c *KeyedCollection[K, T]) dedupeItems(items []T) ([]T, map[K]int) {
	if len(items) == 0 {
		return nil, nil
	}
	dedup := make([]T, 0, len(items))
	indexByKey := make(map[K]int, len(items))
	for _, item := range items {
		key := c.keyFn(item)
		if idx, exists := indexByKey[key]; exists {
			dedup[idx] = item
			continue
		}
		indexByKey[key] = len(dedup)
		dedup = append(dedup, item)
	}
	return dedup, indexByKey
}

func dedupeKeys[K comparable](ids []K) ([]K, map[K]struct{}) {
	if len(ids) == 1 {
		return []K{ids[0]}, nil
	}
	unique := make([]K, 0, len(ids))
	seen := make(map[K]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	return unique, seen
}

func (c *KeyedCollection[K, T]) recordPendingLocked(key K, item T, opSeq, insertSeq uint64, deleted, preserveInsertSeq bool) {
	var prevItem T
	var hadPrev bool
	var prevCommitSeq uint64
	if prev, ok := c.pending[key]; ok {
		if preserveInsertSeq && !prev.deleted && prev.insertSeq > 0 {
			insertSeq = prev.insertSeq
		}
		prevItem = prev.prevItem
		hadPrev = prev.hadPrev
		prevCommitSeq = prev.prevCommitSeq
	} else {
		prevItem, hadPrev = c.lookupStateLocked(key)
	}
	c.pending[key] = pendingOp[T]{
		seq:           opSeq,
		insertSeq:     insertSeq,
		deleted:       deleted,
		item:          item,
		prevItem:      prevItem,
		hadPrev:       hadPrev,
		prevCommitSeq: prevCommitSeq,
	}
}

func (c *KeyedCollection[K, T]) commitPendingLocked(key K, item T, hasItem bool, opSeq, commitSeq uint64) {
	if p, ok := c.pending[key]; ok {
		if p.seq == opSeq {
			delete(c.pending, key)
		} else {
			p.prevItem = item
			p.hadPrev = hasItem
			p.prevCommitSeq = commitSeq
			c.pending[key] = p
		}
	}
}

func (c *KeyedCollection[K, T]) finishSingle(key K, item T, isPut bool, peerMsg string, opSeq uint64, err error, onDone []func(error)) {
	c.core.mu.Lock()
	if err == nil {
		c.core.commitSeq++
		c.commitPendingLocked(key, item, isPut, opSeq, c.core.commitSeq)
		c.core.mu.Unlock()
		c.core.errSig.Set(nil)
		c.core.notifyPeers(peerMsg)
	} else {
		if p, ok := c.pending[key]; ok && p.seq == opSeq {
			delete(c.pending, key)
			if p.hadPrev {
				c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: key, item: p.prevItem})
			} else if isPut {
				c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: key})
			} else {
				c.core.mu.Unlock()
			}
		} else {
			c.core.mu.Unlock()
		}
		c.core.errSig.Set(err)
	}
	callDone(onDone, err)
}

func (c *KeyedCollection[K, T]) writeBatch(qctx context.Context, puts []T, deletes []K, onProgress func(done, total int)) error {
	if err := c.core.checkStore(); err != nil {
		return err
	}
	total := len(deletes) + len(puts)
	if total == 0 {
		if onProgress != nil {
			onProgress(0, 0)
		}
		return nil
	}
	step := progressStep(total)
	return c.core.db.WriteTx(qctx, []string{c.core.store}, func(tx *Tx) error {
		done := 0
		for _, k := range deletes {
			if err := TxDelete(tx, c.core.store, c.formatKey(k)).immediateErr(); err != nil {
				return err
			}
			done++
			reportProgress(onProgress, done, total, step)
		}
		for _, item := range puts {
			if err := TxPut[T](tx, c.core.store, c.formatKey(c.keyFn(item)), item, c.codecs...).immediateErr(); err != nil {
				return err
			}
			done++
			reportProgress(onProgress, done, total, step)
		}
		return nil
	})
}

func (c *KeyedCollection[K, T]) finishBatch(puts []T, deletes []K, batchOpSeq uint64, peerMsg string, err error, onDone []func(error)) {
	c.core.mu.Lock()
	if err == nil {
		c.core.commitSeq++
		commitSeq := c.core.commitSeq
		var zero T
		for _, k := range deletes {
			c.commitPendingLocked(k, zero, false, batchOpSeq, commitSeq)
		}
		for _, item := range puts {
			c.commitPendingLocked(c.keyFn(item), item, true, batchOpSeq, commitSeq)
		}
		c.core.mu.Unlock()
		c.core.errSig.Set(nil)
		c.core.notifyPeers(peerMsg)
	} else {
		var restore []T
		var remove []K
		for _, k := range deletes {
			if p, ok := c.pending[k]; ok && p.seq == batchOpSeq {
				delete(c.pending, k)
				if p.hadPrev {
					restore = append(restore, p.prevItem)
				}
			}
		}
		for _, item := range puts {
			k := c.keyFn(item)
			if p, ok := c.pending[k]; ok && p.seq == batchOpSeq {
				delete(c.pending, k)
				if p.hadPrev {
					restore = append(restore, p.prevItem)
				} else {
					remove = append(remove, k)
				}
			}
		}
		c.enqueueRollbackLocked(restore, remove)
		c.core.errSig.Set(err)
	}
	callDone(onDone, err)
}
