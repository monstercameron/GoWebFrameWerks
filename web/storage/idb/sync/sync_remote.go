package idbsync

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func (e *Engine[T]) applyRemoteDelta(ctx context.Context, remoteItems []T, deletedIDs []string) ([]T, error) {
	return e.applyRemoteDeltaWithCursor(ctx, remoteItems, deletedIDs, 0, 0, nil)
}

func (e *Engine[T]) applyRemoteDeltaProtected(
	ctx context.Context,
	remoteItems []T,
	deletedIDs []string,
	pushedDeletes map[string]struct{},
) ([]T, error) {
	return e.applyRemoteDeltaWithCursor(ctx, remoteItems, deletedIDs, 0, 0, pushedDeletes)
}

func (e *Engine[T]) applyRemoteDeltaWithCursor(
	ctx context.Context,
	remoteItems []T,
	deletedIDs []string,
	prevCursor int64,
	nextCursor int64,
	pushedDeletes map[string]struct{},
) ([]T, error) {
	var finalItems []T
	var reconciles []outboxReconcile[T]

	err := e.db.WriteTx(ctx, e.dataAndMetaStores(), func(tx *idb.Tx) error {
		f := idb.All[T](tx, e.store, e.codecs...)
		idb.Then(tx, f, func(localAll []T) error {
			localMap := make(map[string]T, len(localAll)+len(remoteItems))
			for _, item := range localAll {
				localMap[e.keyFn(item)] = item
			}

			// Snapshot any pending local mutations so a remote deletion cannot
			// wipe a local edit and a remote upsert cannot resurrect a pending local delete.
			dirtyPuts, dirtyDeletes := e.dirtyOutboxKeys()

			for _, remote := range remoteItems {
				id := e.keyFn(remote)
				if id == "" {
					continue
				}
				if _, isDirtyDel := dirtyDeletes[id]; isDirtyDel {
					continue
				}
				// Guard against stale read-replica pulls in the same SyncNow cycle
				// resurrecting a delete that was just pushed in Step 1 (unless a newer
				// local Put has already been queued for id).
				if _, wasPushedDel := pushedDeletes[id]; wasPushedDel {
					if _, hasNewerPut := dirtyPuts[id]; !hasNewerPut {
						continue
					}
				}
				resolved := remote
				if local, exists := localMap[id]; exists {
					if e.eq == nil || !e.eq(local, remote) {
						resolved = e.onConflict(local, remote)
					}
				}
				localMap[id] = resolved
				putFut := idb.TxPut[T](tx, e.store, id, resolved, e.codecs...)
				idb.Then(tx, putFut, func(_ struct{}) error { return nil })

				if dirtySeq, hasDirtyPut := dirtyPuts[id]; hasDirtyPut {
					if e.itemsEqual(resolved, remote) {
						reconciles = append(reconciles, outboxReconcile[T]{
							id:   id,
							seq:  dirtySeq,
							drop: true,
						})
					} else {
						reconciles = append(reconciles, outboxReconcile[T]{
							id:        id,
							seq:       dirtySeq,
							drop:      false,
							resolved:  resolved,
							updatedAt: e.updatedAt(resolved),
						})
					}
				}
			}

			for _, delID := range deletedIDs {
				if delID == "" {
					continue
				}
				if _, isDirtyPut := dirtyPuts[delID]; isDirtyPut {
					continue
				}
				if _, exists := localMap[delID]; exists {
					delete(localMap, delID)
					delFut := idb.TxDelete(tx, e.store, delID)
					idb.Then(tx, delFut, func(_ struct{}) error { return nil })
				}
			}

			if e.metaStore != "" {
				if len(reconciles) > 0 {
					byKey := make(map[string]outboxReconcile[T], len(reconciles))
					for _, rec := range reconciles {
						byKey[e.outboxKey(rec.id)] = rec
					}
					kf := idb.AllKeys(tx, e.metaStore)
					idb.Then(tx, kf, func(keys []string) error {
						for _, k := range keys {
							rec, ok := byKey[k]
							if !ok {
								continue
							}
							key := k
							action := rec
							gf := idb.TxGet[[]byte](tx, e.metaStore, key)
							idb.Then(tx, gf, func(raw []byte) error {
								storedSeq, valid := decodeOutboxSeq(raw)
								if !valid || storedSeq != action.seq {
									return nil
								}
								if action.drop {
									df := idb.TxDelete(tx, e.metaStore, key)
									idb.Then(tx, df, func(_ struct{}) error { return nil })
									return nil
								}
								updatedRaw, encErr := e.encodeOutboxEntry(outboxEntry[T]{
									seq: action.seq,
									mut: Mutation[T]{
										Kind:      OpPut,
										ID:        action.id,
										Value:     action.resolved,
										UpdatedAt: action.updatedAt,
									},
								})
								if encErr != nil {
									return encErr
								}
								pf := idb.TxPut[[]byte](tx, e.metaStore, key, updatedRaw)
								idb.Then(tx, pf, func(_ struct{}) error { return nil })
								return nil
							})
						}
						return nil
					})
				}
				if nextCursor > prevCursor {
					cf := idb.TxPut[[]byte](tx, e.metaStore, e.cursorKey(), strconv.AppendInt(nil, nextCursor, 10))
					idb.Then(tx, cf, func(_ struct{}) error { return nil })
				}
			}

			finalItems = make([]T, 0, len(localMap))
			for _, item := range localMap {
				finalItems = append(finalItems, item)
			}
			return nil
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(reconciles) > 0 {
		remaining := e.reconcileOutbox(reconciles)
		e.pendingSig.Set(remaining)
	}
	return finalItems, nil
}

func (e *Engine[T]) checkReady() error {
	if e == nil {
		return ErrClosed
	}
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if e.db == nil || e.store == "" {
		e.errSig.Set(ErrInvalidOptions)
		return ErrInvalidOptions
	}
	return nil
}
