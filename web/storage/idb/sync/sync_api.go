package idbsync

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// List returns the live reactive sorted KeyedList of records.
func (e *Engine[T]) List() *rx.KeyedList[string, T] {
	if e == nil {
		return nil
	}
	return e.list
}

// Status returns the current SyncStatus and subscribes t.
func (e *Engine[T]) Status(t *rx.Track) SyncStatus {
	if e == nil {
		return StatusIdle
	}
	return e.statusSig.Get(t)
}

// PendingCount returns the number of pending outbox mutations and subscribes t.
func (e *Engine[T]) PendingCount(t *rx.Track) int {
	if e == nil {
		return 0
	}
	return e.pendingSig.Get(t)
}

// Err returns the last error and subscribes t.
func (e *Engine[T]) Err(t *rx.Track) error {
	if e == nil {
		return nil
	}
	return e.errSig.Get(t)
}

// Cursor returns the last server cursor persisted from a successful Pull.
func (e *Engine[T]) Cursor() int64 {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	c := e.cursor
	e.mu.Unlock()
	return c
}

// Close releases resources owned by Engine (its BroadcastChannel if created from
// Options.Channel and context cancellation hooks). Close is idempotent.
func (e *Engine[T]) Close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	stopAfter := e.stopAfter
	e.stopAfter = nil
	ownBus := e.ownBus
	bus := e.bus
	e.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	if ownBus && bus != nil {
		_ = bus.Close()
	}
}

// Load reads all records from the local IndexedDB store immediately and updates
// List(), enabling instant offline-first UI rendering without touching the network.
// When Options.MetaStore is configured, Load also restores the persisted pull
// cursor and pending outbox mutations from MetaStore.
func (e *Engine[T]) Load(ctx context.Context) error {
	if err := e.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = e.ctx
	}
	if err := ctx.Err(); err != nil {
		e.errSig.Set(err)
		return err
	}

	var items []T
	var hasCursor bool
	var loadedCursor int64
	var loadedOutbox []outboxEntry[T]

	err := e.db.ReadTx(ctx, e.dataAndMetaStores(), func(tx *idb.Tx) error {
		f := idb.All[T](tx, e.store, e.codecs...)
		idb.Then(tx, f, func(all []T) error {
			items = all
			return nil
		})
		if e.metaStore != "" {
			cursorK := e.cursorKey()
			outboxPfx := e.outboxPrefix()
			kf := idb.AllKeys(tx, e.metaStore)
			idb.Then(tx, kf, func(keys []string) error {
				for _, k := range keys {
					if k == cursorK {
						cf := idb.TxGet[[]byte](tx, e.metaStore, k)
						idb.Then(tx, cf, func(raw []byte) error {
							c, parseErr := strconv.ParseInt(string(raw), 10, 64)
							if parseErr != nil {
								return parseErr
							}
							loadedCursor = c
							hasCursor = true
							return nil
						})
					} else if strings.HasPrefix(k, outboxPfx) {
						of := idb.TxGet[[]byte](tx, e.metaStore, k)
						idb.Then(tx, of, func(raw []byte) error {
							entry, decErr := e.decodeOutboxEntry(raw)
							if decErr != nil {
								return decErr
							}
							loadedOutbox = append(loadedOutbox, entry)
							return nil
						})
					}
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		e.errSig.Set(err)
		return err
	}

	if e.metaStore != "" {
		slices.SortStableFunc(loadedOutbox, func(a, b outboxEntry[T]) int {
			return cmp.Compare(a.seq, b.seq)
		})
		var maxSeq uint64
		newIdx := make(map[string]int, len(loadedOutbox))
		for i, entry := range loadedOutbox {
			newIdx[entry.mut.ID] = i
			if entry.seq > maxSeq {
				maxSeq = entry.seq
			}
		}
		e.mu.Lock()
		if hasCursor {
			e.cursor = loadedCursor
		}
		e.outbox = loadedOutbox
		e.outboxIdx = newIdx
		if maxSeq > e.seq {
			e.seq = maxSeq
		}
		pending := len(e.outbox)
		e.mu.Unlock()
		e.pendingSig.Set(pending)
	}

	e.sortItems(items)
	e.list.SetAll(items)
	e.errSig.Set(nil)
	return nil
}

// Put writes item locally to IndexedDB immediately, updates List(), enqueues an
// OpPut mutation in the outbox, and notifies sibling tabs via BroadcastChannel.
func (e *Engine[T]) Put(ctx context.Context, item T) error {
	if err := e.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = e.ctx
	}
	if err := ctx.Err(); err != nil {
		e.errSig.Set(err)
		return err
	}

	id := e.keyFn(item)
	if id == "" {
		e.errSig.Set(ErrInvalidOptions)
		return ErrInvalidOptions
	}

	mut := Mutation[T]{
		Kind:      OpPut,
		ID:        id,
		Value:     item,
		UpdatedAt: e.updatedAt(item),
	}
	seq := e.nextSeq()
	if e.metaStore != "" {
		rawEntry, err := e.encodeOutboxEntry(outboxEntry[T]{seq: seq, mut: mut})
		if err != nil {
			e.errSig.Set(err)
			return err
		}
		err = e.db.WriteTx(ctx, e.dataAndMetaStores(), func(tx *idb.Tx) error {
			pf := idb.TxPut[T](tx, e.store, id, item, e.codecs...)
			idb.Then(tx, pf, func(_ struct{}) error { return nil })
			mf := idb.TxPut[[]byte](tx, e.metaStore, e.outboxKey(id), rawEntry)
			idb.Then(tx, mf, func(_ struct{}) error { return nil })
			return nil
		})
		if err != nil {
			e.errSig.Set(err)
			return err
		}
	} else {
		if err := idb.Put[T](ctx, e.db, e.store, id, item, e.codecs...); err != nil {
			e.errSig.Set(err)
			return err
		}
	}

	pending := e.recordMutationSeq(seq, mut)

	e.upsertListItem(id, item)
	e.pendingSig.Set(pending)
	e.errSig.Set(nil)
	e.notifyPeers("put:" + id)
	return nil
}

// Delete removes id from local IndexedDB immediately, removes it from List(),
// enqueues an OpDelete mutation in the outbox, and notifies sibling tabs via
// BroadcastChannel.
func (e *Engine[T]) Delete(ctx context.Context, id string) error {
	if err := e.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = e.ctx
	}
	if err := ctx.Err(); err != nil {
		e.errSig.Set(err)
		return err
	}
	if id == "" {
		e.errSig.Set(ErrInvalidOptions)
		return ErrInvalidOptions
	}

	mut := Mutation[T]{
		Kind: OpDelete,
		ID:   id,
	}
	seq := e.nextSeq()
	if e.metaStore != "" {
		rawEntry, err := e.encodeOutboxEntry(outboxEntry[T]{seq: seq, mut: mut})
		if err != nil {
			e.errSig.Set(err)
			return err
		}
		err = e.db.WriteTx(ctx, e.dataAndMetaStores(), func(tx *idb.Tx) error {
			df := idb.TxDelete(tx, e.store, id)
			idb.Then(tx, df, func(_ struct{}) error { return nil })
			mf := idb.TxPut[[]byte](tx, e.metaStore, e.outboxKey(id), rawEntry)
			idb.Then(tx, mf, func(_ struct{}) error { return nil })
			return nil
		})
		if err != nil {
			e.errSig.Set(err)
			return err
		}
	} else {
		if err := idb.Delete(ctx, e.db, e.store, id); err != nil {
			e.errSig.Set(err)
			return err
		}
	}

	pending := e.recordMutationSeq(seq, mut)

	e.list.RemoveKey(id)
	e.pendingSig.Set(pending)
	e.errSig.Set(nil)
	e.notifyPeers("del:" + id)
	return nil
}
