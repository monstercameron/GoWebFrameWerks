package idb

import (
	"context"
	"sort"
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

type pendingOp[T any] struct {
	seq           uint64
	insertSeq     uint64
	deleted       bool
	item          T
	prevItem      T
	hadPrev       bool
	prevCommitSeq uint64
}

type lessSorter[T any] struct {
	items []T
	less  func(a, b T) bool
}

func (s *lessSorter[T]) Len() int           { return len(s.items) }
func (s *lessSorter[T]) Less(i, j int) bool { return s.less(s.items[i], s.items[j]) }
func (s *lessSorter[T]) Swap(i, j int)      { s.items[i], s.items[j] = s.items[j], s.items[i] }

type pendingSeqSorter[T any] []pendingOp[T]

func (s pendingSeqSorter[T]) Len() int           { return len(s) }
func (s pendingSeqSorter[T]) Less(i, j int) bool { return s[i].insertSeq < s[j].insertSeq }
func (s pendingSeqSorter[T]) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

type listOpKind uint8

const (
	listOpPut listOpKind = iota
	listOpDelete
	listOpPutMany
	listOpDeleteMany
	listOpRollbackBatch
	listOpReplaceAll
)

type listOp[K comparable, T any] struct {
	kind  listOpKind
	key   K
	item  T
	keys  []K
	items []T

	// Pre-populated when already built during batch deduplication, or lazily
	// populated under core.mu when a concurrent/re-entrant mutation inspects
	// in-flight listOps while core.publishing is true.
	keySet  map[K]struct{}
	itemIdx map[K]int
}

func (op *listOp[K, T]) hasKey(key K) bool {
	if len(op.keys) == 0 {
		return false
	}
	if len(op.keys) == 1 {
		return op.keys[0] == key
	}
	if op.keySet == nil {
		op.keySet = buildKeySet(op.keys)
	}
	_, ok := op.keySet[key]
	return ok
}

func (op *listOp[K, T]) findItem(key K, keyFn func(T) K) (T, bool) {
	var zero T
	if len(op.items) == 0 {
		return zero, false
	}
	if op.itemIdx == nil {
		op.itemIdx = buildItemIndex(op.items, keyFn)
	}
	if idx, ok := op.itemIdx[key]; ok {
		return op.items[idx], true
	}
	return zero, false
}

func (op *listOp[K, T]) lookup(key K, keyFn func(T) K) (T, bool, bool) {
	var zero T
	switch op.kind {
	case listOpPut:
		if op.key == key {
			return op.item, true, true
		}
	case listOpDelete:
		if op.key == key {
			return zero, false, true
		}
	case listOpPutMany:
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
	case listOpDeleteMany:
		if op.hasKey(key) {
			return zero, false, true
		}
	case listOpRollbackBatch:
		if op.hasKey(key) {
			return zero, false, true
		}
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
	case listOpReplaceAll:
		if item, ok := op.findItem(key, keyFn); ok {
			return item, true, true
		}
		return zero, false, true
	}
	return zero, false, false
}

func buildKeySet[K comparable](keys []K) map[K]struct{} {
	set := make(map[K]struct{}, len(keys))
	for _, k := range keys {
		set[k] = struct{}{}
	}
	return set
}

func buildItemIndex[K comparable, T any](items []T, keyFn func(T) K) map[K]int {
	idx := make(map[K]int, len(items))
	for i, item := range items {
		idx[keyFn(item)] = i
	}
	return idx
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
