package idb

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

// CollectionOptions configures a reactive IndexedDB-backed Collection[T].
type CollectionOptions[T any] struct {
	// Store is the IndexedDB object store name.
	Store string
	// Codec encodes and decodes items of type T. Optional for built-in types
	// ([]byte, string, int, int64, float64, bool).
	Codec Codec[T]
	// Key extracts the unique string primary key for an item.
	Key func(T) string
	// Equal optionally compares two items for value equality in KeyedList.
	// When nil, every update notifies row subscribers.
	Equal func(a, b T) bool
	// Less optionally defines the display sort order applied on Load, Reload,
	// and optimistic Put operations.
	Less func(a, b T) bool
	// Channel optionally names a BroadcastChannel opened via
	// realtime.OpenChannel for automatic cross-tab synchronization.
	Channel string
	// Bus optionally supplies an already-opened *realtime.BroadcastBus (for
	// example via realtime.OpenChannelWithHub in isolated native tests).
	// When non-nil, Bus is used instead of opening Channel.
	Bus *realtime.BroadcastBus
	// Queue optionally supplies a shared WriteQueue. When nil, an owner- and
	// context-scoped WriteQueue is created via NewWriteQueue(ctx).
	Queue *WriteQueue
	// ExistingList optionally attaches this collection directly to an already
	// created *rx.KeyedList[string, T] so persistence and cross-tab sync operate
	// in place with a single copy in memory.
	ExistingList *rx.KeyedList[string, T]
}

// Collection binds an IndexedDB object store to a live sorted *rx.KeyedList[string, T],
// serializing writes via a FIFO WriteQueue and synchronizing across browser tabs
// via BroadcastChannel.
type Collection[T any] struct {
	inner *KeyedCollection[string, T]
}

// NewCollection creates a live reactive Collection[T] backed by db and opts.Store.
// Owned resources (WriteQueue and BroadcastChannel) are automatically cleaned up
// when the ctx rx.Owner disposes or ctx is canceled.
func NewCollection[T any](ctx context.Context, db *DB, opts CollectionOptions[T]) *Collection[T] {
	return &Collection[T]{
		inner: NewKeyedCollection[string, T](ctx, db, KeyedCollectionOptions[string, T]{
			Store:        opts.Store,
			Codec:        opts.Codec,
			Key:          opts.Key,
			FormatKey:    identityString,
			Equal:        opts.Equal,
			Less:         opts.Less,
			Channel:      opts.Channel,
			Bus:          opts.Bus,
			Queue:        opts.Queue,
			ExistingList: opts.ExistingList,
		}),
	}
}

// List returns the live reactive KeyedList of items in the collection.
func (c *Collection[T]) List() *rx.KeyedList[string, T] {
	if c == nil {
		return nil
	}
	return c.inner.List()
}

// Loading returns the reactive loading status signal.
func (c *Collection[T]) Loading() *rx.Signal[bool] {
	if c == nil {
		return nil
	}
	return c.inner.Loading()
}

// Err returns the reactive last-error signal.
func (c *Collection[T]) Err() *rx.Signal[error] {
	if c == nil {
		return nil
	}
	return c.inner.Err()
}

// Load reads all items from the IndexedDB store, applies any in-flight optimistic
// mutations and configured Less sort order, and updates List().
func (c *Collection[T]) Load(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.inner.Load(ctx)
}

// Reload refreshes the collection from IndexedDB.
func (c *Collection[T]) Reload(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.inner.Reload(ctx)
}

// Put optimistically upserts item into List() (maintaining Less sort order when
// configured), enqueues the IndexedDB write on the FIFO WriteQueue, notifies
// peer tabs via BroadcastChannel on success, and invokes any onDone callbacks.
func (c *Collection[T]) Put(item T, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.Put(item, onDone...)
}

// PutMany optimistically upserts all items into List() in a single publish,
// deduplicating duplicate keys within items (last item wins while preserving
// earliest insertion order), enqueues a single WriteQueue job backed by a
// single IndexedDB WriteTx, notifies peer tabs once on success, and invokes
// any onDone callbacks.
func (c *Collection[T]) PutMany(items []T, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.PutMany(items, onDone...)
}

// PutManyWithProgress behaves like PutMany and invokes onProgress(done, total)
// periodically while persisting large batches.
func (c *Collection[T]) PutManyWithProgress(items []T, onProgress func(done, total int), onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.PutManyWithProgress(items, onProgress, onDone...)
}

// Replace atomically replaces all items in the collection in one reactive list
// update and one IndexedDB WriteTx.
func (c *Collection[T]) Replace(items []T, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.Replace(items, onDone...)
}

// ReplaceWithProgress behaves like Replace and reports progress via onProgress(done, total).
func (c *Collection[T]) ReplaceWithProgress(items []T, onProgress func(done, total int), onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.ReplaceWithProgress(items, onProgress, onDone...)
}

// Delete optimistically removes id from List(), enqueues the IndexedDB delete
// on the FIFO WriteQueue, notifies peer tabs via BroadcastChannel on success,
// and invokes any onDone callbacks.
func (c *Collection[T]) Delete(id string, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.Delete(id, onDone...)
}

// DeleteMany optimistically removes all ids from List() in a single publish,
// enqueues a single WriteQueue job backed by a single IndexedDB WriteTx,
// notifies peer tabs once on success, and invokes any onDone callbacks.
func (c *Collection[T]) DeleteMany(ids []string, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}
	c.inner.DeleteMany(ids, onDone...)
}

// Flush waits until all previously enqueued writes and remote reloads on this
// collection's WriteQueue have completed, or until ctx is canceled.
func (c *Collection[T]) Flush(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.inner.Flush(ctx)
}

// Close releases resources owned by this Collection (its BroadcastChannel and
// WriteQueue if created by NewCollection). Close is idempotent.
func (c *Collection[T]) Close() {
	if c == nil {
		return
	}
	c.inner.Close()
}

func identityString(s string) string {
	return s
}

func callDone(fns []func(error), err error) {
	for _, fn := range fns {
		if fn != nil {
			fn(err)
		}
	}
}
