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
	// and optimistic Put/PutMany/Replace operations.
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
//
// Collection[T] is an alias for KeyedCollection[string, T], sharing a single
// compiled implementation with zero wrapper method overhead.
type Collection[T any] = KeyedCollection[string, T]

// NewCollection creates a live reactive Collection[T] backed by db and opts.Store.
// Owned resources (WriteQueue and BroadcastChannel) are automatically cleaned up
// when the ctx rx.Owner disposes or ctx is canceled.
func NewCollection[T any](ctx context.Context, db *DB, opts CollectionOptions[T]) *Collection[T] {
	return NewKeyedCollection[string, T](ctx, db, KeyedCollectionOptions[string, T]{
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
	})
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
