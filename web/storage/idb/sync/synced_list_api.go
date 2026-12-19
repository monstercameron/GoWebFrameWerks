package idbsync

import (
	"context"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// List returns the live single-copy reactive KeyedList backing this SyncedList.
func (s *SyncedList[K, T]) List() *rx.KeyedList[K, T] {
	if s == nil {
		return nil
	}
	return s.list
}

// IsReady reports whether the initial IndexedDB load has completed and subscribes t.
func (s *SyncedList[K, T]) IsReady(t *rx.Track) bool {
	if s == nil {
		return false
	}
	return s.readySig.Get(t)
}

// Err returns the last persistence or sync error and subscribes t.
func (s *SyncedList[K, T]) Err(t *rx.Track) error {
	if s == nil {
		return nil
	}
	return s.errSig.Get(t)
}

// Put optimistically upserts item into List(), persists it to IndexedDB, and
// broadcasts the update to sibling tabs on success.
func (s *SyncedList[K, T]) Put(ctx context.Context, item T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	raw, err := encodeSyncedItem(item, s.codec)
	if err != nil {
		s.errSig.Set(err)
		return err
	}
	done := make(chan error, 1)
	s.col.Put(item, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalPut(s.keyFn(item))
	s.errSig.Set(nil)
	s.post(encodeFields("SL2:put", s.senderID, ts.String(), string(raw)))
	return nil
}

// PutMany optimistically upserts items in one reactive publish and one
// IndexedDB transaction, broadcasting the batch to sibling tabs on success.
func (s *SyncedList[K, T]) PutMany(ctx context.Context, items []T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = s.ctx
	}
	encoded := make([]string, 0, len(items))
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		encoded = append(encoded, string(raw))
	}
	done := make(chan error, 1)
	s.col.PutMany(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalPutMany(items)
	fields := make([]string, 3, 3+len(encoded))
	fields[0] = "SL2:putm"
	fields[1] = s.senderID
	fields[2] = ts.String()
	fields = append(fields, encoded...)
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Delete optimistically removes key from List(), deletes it from IndexedDB, and
// broadcasts the deletion to sibling tabs on success.
func (s *SyncedList[K, T]) Delete(ctx context.Context, key K) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	done := make(chan error, 1)
	s.col.Delete(key, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalDelete(key)
	s.errSig.Set(nil)
	s.post(encodeFields("SL2:del", s.senderID, ts.String(), s.encodeKey(key)))
	return nil
}

// DeleteMany optimistically removes keys from List(), deletes them in a single
// IndexedDB transaction, and broadcasts the batch deletion to sibling tabs on success.
func (s *SyncedList[K, T]) DeleteMany(ctx context.Context, keys []K) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = s.ctx
	}
	done := make(chan error, 1)
	s.col.DeleteMany(keys, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalDeleteMany(keys)
	fields := make([]string, 3, 3+len(keys))
	fields[0] = "SL2:delm"
	fields[1] = s.senderID
	fields[2] = ts.String()
	for _, k := range keys {
		fields = append(fields, s.encodeKey(k))
	}
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Replace atomically replaces the entire list in one reactive publish and one
// IndexedDB transaction, broadcasting the replacement to sibling tabs on success.
func (s *SyncedList[K, T]) Replace(ctx context.Context, items []T) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	if ctx == nil {
		ctx = s.ctx
	}
	encoded := make([]string, 0, len(items))
	for _, item := range items {
		raw, err := encodeSyncedItem(item, s.codec)
		if err != nil {
			s.errSig.Set(err)
			return err
		}
		encoded = append(encoded, string(raw))
	}
	prevItems := s.list.PeekAll()
	done := make(chan error, 1)
	s.col.Replace(items, func(err error) {
		done <- err
	})
	if err := waitOp(ctx, done); err != nil {
		s.errSig.Set(err)
		return err
	}
	ts := s.recordLocalReplace(prevItems, items)
	fields := make([]string, 3, 3+len(encoded))
	fields[0] = "SL2:repl"
	fields[1] = s.senderID
	fields[2] = ts.String()
	fields = append(fields, encoded...)
	s.errSig.Set(nil)
	s.post(encodeFields(fields...))
	return nil
}

// Close releases the BroadcastChannel, KeyedCollection, WriteQueue, and DB
// owned by this SyncedList. Close is idempotent.
func (s *SyncedList[K, T]) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closed = true
	stopAfter := s.stopAfter
	s.stopAfter = nil
	bus := s.bus
	s.bus = nil
	col := s.col
	queue := s.queue
	db := s.db
	clear(s.versions)
	clear(s.tombstones)
	s.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	var errs []error
	if bus != nil {
		if err := bus.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if col != nil {
		col.Close()
	}
	if queue != nil {
		queue.Close()
	}
	if db != nil {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	s.mu.Lock()
	s.closeErr = err
	s.mu.Unlock()
	return err
}

func (s *SyncedList[K, T]) checkOpen(ctx context.Context) error {
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (s *SyncedList[K, T]) post(payload []byte) {
	s.mu.Lock()
	closed := s.closed
	bus := s.bus
	s.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(payload)
}
