package idb

import (
	"context"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

// KeyedCollectionOptions configures a reactive IndexedDB-backed KeyedCollection[K, T].
type KeyedCollectionOptions[K comparable, T any] struct {
	// Store is the IndexedDB object store name.
	Store string
	// Codec encodes and decodes items of type T. Optional for built-in types
	// ([]byte, string, int, int64, float64, bool).
	Codec Codec[T]
	// Key extracts the unique primary key of type K for an item.
	Key func(T) K
	// FormatKey converts a key of type K into the IndexedDB string store key
	// (for example, strconv.FormatInt for int64 keys). When nil, common built-in
	// string and integer key types are formatted automatically.
	FormatKey func(K) string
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
	// created *rx.KeyedList[K, T] so persistence and cross-tab sync operate in
	// place without allocating a second list.
	ExistingList *rx.KeyedList[K, T]
}

// collectionCore holds all non-generic state and lifecycle methods so they are
// compiled once per binary rather than duplicated per (K, T) instantiation.
type collectionCore struct {
	ctx      context.Context
	rt       *rx.Runtime
	db       *DB
	store    string
	loading  *rx.Signal[bool]
	errSig   *rx.Signal[error]
	queue    *WriteQueue
	ownQueue bool
	bus      *realtime.BroadcastBus
	ownBus   bool

	mu            sync.Mutex
	seq           uint64
	commitSeq     uint64
	publishing    bool
	reloadPending bool
	closed        bool
	stopAfter     func() bool
}

func nilErrEqual(a, b error) bool {
	return a == nil && b == nil
}

func (core *collectionCore) init(
	ctx context.Context,
	db *DB,
	store string,
	channel string,
	bus *realtime.BroadcastBus,
	queue *WriteQueue,
	reloadFn func(context.Context) error,
) {
	if ctx == nil {
		ctx = context.Background()
	}
	rt, _ := rx.RuntimeFromContext(ctx)

	ownQueue := false
	if queue == nil {
		queue = NewWriteQueue(ctx)
		ownQueue = true
	}

	core.ctx = ctx
	core.rt = rt
	core.db = db
	core.store = store
	core.loading = rx.New(false)
	core.errSig = rx.NewEqual[error](nil, nilErrEqual)
	core.queue = queue
	core.ownQueue = ownQueue

	owner, hasOwner := rx.OwnerFromContext(ctx)
	alreadyDone := ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed())

	if alreadyDone {
		core.closed = true
		return
	}

	if bus != nil {
		core.bus = bus
	} else if channel != "" {
		if opened, err := realtime.OpenChannel(ctx, channel); err == nil {
			core.bus = opened
			core.ownBus = true
		}
	}
	if core.bus != nil {
		core.bus.OnMessage(func(_ []byte) {
			core.scheduleRemoteReload(reloadFn)
		})
	}
	if hasOwner && owner != nil {
		owner.OnCleanup(core.close)
	}
	if ctx.Done() != nil {
		core.mu.Lock()
		if !core.closed {
			core.stopAfter = context.AfterFunc(ctx, core.close)
		}
		core.mu.Unlock()
	}
}

func (core *collectionCore) checkStore() error {
	if core.db == nil {
		return ErrClosed
	}
	if core.store == "" {
		return ErrInvalidName
	}
	return nil
}

func (core *collectionCore) flush(ctx context.Context) error {
	if core.queue == nil {
		return ErrClosed
	}
	return core.queue.Flush(ctx)
}

func (core *collectionCore) close() {
	core.mu.Lock()
	if core.closed {
		core.mu.Unlock()
		return
	}
	core.closed = true
	stopAfter := core.stopAfter
	core.stopAfter = nil
	ownBus := core.ownBus
	bus := core.bus
	ownQueue := core.ownQueue
	queue := core.queue
	core.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	if ownBus && bus != nil {
		_ = bus.Close()
	}
	if ownQueue && queue != nil {
		queue.Close()
	}
}

func (core *collectionCore) notifyPeers(msg string) {
	core.mu.Lock()
	closed := core.closed
	bus := core.bus
	core.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post([]byte(msg))
}

func (core *collectionCore) scheduleRemoteReload(reloadFn func(context.Context) error) {
	core.mu.Lock()
	if core.closed || core.reloadPending {
		core.mu.Unlock()
		return
	}
	core.reloadPending = true
	core.mu.Unlock()

	core.queue.Enqueue(func(qctx context.Context) error {
		core.mu.Lock()
		core.reloadPending = false
		closed := core.closed
		core.mu.Unlock()
		if closed {
			return nil
		}
		return reloadFn(qctx)
	})
}

func progressStep(total int) int {
	if step := total / 20; step > 1 {
		return step
	}
	return 1
}

func reportProgress(fn func(done, total int), done, total, step int) {
	if fn != nil && (done%step == 0 || done == total) {
		fn(done, total)
	}
}

func formatAnyKey(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uintptr:
		return strconv.FormatUint(uint64(x), 10)
	default:
		return ""
	}
}

func defaultFormatKey[K comparable](k K) string {
	return formatAnyKey(k)
}

// KeyedCollection binds an IndexedDB object store to a live sorted *rx.KeyedList[K, T],
// holding a single in-memory copy of live items in List(), serializing writes via a
// FIFO WriteQueue, and synchronizing across browser tabs via BroadcastChannel.
type KeyedCollection[K comparable, T any] struct {
	core      collectionCore
	codecs    []Codec[T]
	keyFn     func(T) K
	formatKey func(K) string
	less      func(a, b T) bool
	list      *rx.KeyedList[K, T]

	pending      map[K]pendingOp[T]
	hasCurrentOp bool
	currentOp    listOp[K, T]
	listOps      []listOp[K, T]
}

// NewKeyedCollection creates a live reactive KeyedCollection[K, T] backed by db
// and opts.Store. Owned resources (WriteQueue and BroadcastChannel) are
// automatically cleaned up when the ctx rx.Owner disposes or ctx is canceled.
func NewKeyedCollection[K comparable, T any](ctx context.Context, db *DB, opts KeyedCollectionOptions[K, T]) *KeyedCollection[K, T] {
	keyFn := opts.Key
	if keyFn == nil {
		var zero K
		keyFn = func(T) K { return zero }
	}

	formatKey := opts.FormatKey
	if formatKey == nil {
		formatKey = defaultFormatKey[K]
	}

	var codecs []Codec[T]
	if opts.Codec != nil {
		codecs = []Codec[T]{opts.Codec}
	}

	list := opts.ExistingList
	if list == nil {
		list = rx.NewKeyedListEqual[K, T](nil, keyFn, opts.Equal)
	}

	c := &KeyedCollection[K, T]{
		codecs:    codecs,
		keyFn:     keyFn,
		formatKey: formatKey,
		less:      opts.Less,
		list:      list,
		pending:   make(map[K]pendingOp[T]),
	}
	c.core.init(ctx, db, opts.Store, opts.Channel, opts.Bus, opts.Queue, c.Reload)
	return c
}
