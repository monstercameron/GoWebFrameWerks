package idb

import (
	"cmp"
	"context"
	"slices"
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
	// and optimistic Put/PutMany operations.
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

type pendingOp[T any] struct {
	seq           uint64
	insertSeq     uint64
	deleted       bool
	item          T
	prevItem      T
	hadPrev       bool
	prevCommitSeq uint64
}

type putBatchEntry[K comparable, T any] struct {
	key  K
	item T
}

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
	kind    listOpKind
	key     K
	item    T
	entries []putBatchEntry[K, T]
	keys    []K
	items   []T

	// Lazily populated lookup indexes used only under c.mu when a concurrent or
	// re-entrant mutation inspects in-flight listOps while c.publishing is true.
	entryIdx map[K]int
	keySet   map[K]struct{}
	itemIdx  map[K]int
}

func (op *listOp[K, T]) lookup(key K, keyFn func(T) K) (T, bool, bool) {
	var zero T
	switch op.kind {
	case listOpPut:
		if op.key == key {
			return op.item, true, true
		}
		return zero, false, false
	case listOpDelete:
		if op.key == key {
			return zero, false, true
		}
		return zero, false, false
	case listOpPutMany:
		if len(op.entries) == 0 {
			return zero, false, false
		}
		if op.entryIdx == nil {
			op.entryIdx = make(map[K]int, len(op.entries))
			for i, e := range op.entries {
				op.entryIdx[e.key] = i
			}
		}
		if idx, ok := op.entryIdx[key]; ok {
			return op.entries[idx].item, true, true
		}
		return zero, false, false
	case listOpDeleteMany:
		if len(op.keys) == 0 {
			return zero, false, false
		}
		if op.keySet == nil {
			op.keySet = make(map[K]struct{}, len(op.keys))
			for _, k := range op.keys {
				op.keySet[k] = struct{}{}
			}
		}
		if _, ok := op.keySet[key]; ok {
			return zero, false, true
		}
		return zero, false, false
	case listOpRollbackBatch:
		if len(op.keys) > 0 {
			if op.keySet == nil {
				op.keySet = make(map[K]struct{}, len(op.keys))
				for _, k := range op.keys {
					op.keySet[k] = struct{}{}
				}
			}
			if _, ok := op.keySet[key]; ok {
				return zero, false, true
			}
		}
		if len(op.entries) > 0 {
			if op.entryIdx == nil {
				op.entryIdx = make(map[K]int, len(op.entries))
				for i, e := range op.entries {
					op.entryIdx[e.key] = i
				}
			}
			if idx, ok := op.entryIdx[key]; ok {
				return op.entries[idx].item, true, true
			}
		}
		return zero, false, false
	case listOpReplaceAll:
		if len(op.items) == 0 {
			return zero, false, true
		}
		if op.itemIdx == nil {
			op.itemIdx = make(map[K]int, len(op.items))
			for i, item := range op.items {
				op.itemIdx[keyFn(item)] = i
			}
		}
		if idx, ok := op.itemIdx[key]; ok {
			return op.items[idx], true, true
		}
		return zero, false, true
	default:
		return zero, false, false
	}
}

// KeyedCollection binds an IndexedDB object store to a live sorted *rx.KeyedList[K, T],
// holding a single in-memory copy of live items in List(), serializing writes via a
// FIFO WriteQueue, and synchronizing across browser tabs via BroadcastChannel.
type KeyedCollection[K comparable, T any] struct {
	ctx       context.Context
	db        *DB
	store     string
	codecs    []Codec[T]
	keyFn     func(T) K
	formatKey func(K) string
	less      func(a, b T) bool
	list      *rx.KeyedList[K, T]
	loading   *rx.Signal[bool]
	errSig    *rx.Signal[error]
	queue     *WriteQueue
	ownQueue  bool
	bus       *realtime.BroadcastBus
	ownBus    bool

	mu            sync.Mutex
	seq           uint64
	commitSeq     uint64
	pending       map[K]pendingOp[T]
	publishing    bool
	hasCurrentOp  bool
	currentOp     listOp[K, T]
	listOps       []listOp[K, T]
	reloadPending bool
	closed        bool
	stopAfter     func() bool
}

// NewKeyedCollection creates a live reactive KeyedCollection[K, T] backed by db
// and opts.Store. Owned resources (WriteQueue and BroadcastChannel) are
// automatically cleaned up when the ctx rx.Owner disposes or ctx is canceled.
func NewKeyedCollection[K comparable, T any](ctx context.Context, db *DB, opts KeyedCollectionOptions[K, T]) *KeyedCollection[K, T] {
	if ctx == nil {
		ctx = context.Background()
	}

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

	queue := opts.Queue
	ownQueue := false
	if queue == nil {
		queue = NewWriteQueue(ctx)
		ownQueue = true
	}

	list := opts.ExistingList
	if list == nil {
		list = rx.NewKeyedListEqual[K, T](nil, keyFn, opts.Equal)
	}

	c := &KeyedCollection[K, T]{
		ctx:       ctx,
		db:        db,
		store:     opts.Store,
		codecs:    codecs,
		keyFn:     keyFn,
		formatKey: formatKey,
		less:      opts.Less,
		list:      list,
		loading:   rx.New(false),
		errSig:    rx.NewEqual[error](nil, func(a, b error) bool { return a == nil && b == nil }),
		queue:     queue,
		ownQueue:  ownQueue,
		pending:   make(map[K]pendingOp[T]),
	}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	alreadyDone := ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed())

	if !alreadyDone {
		if opts.Bus != nil {
			c.bus = opts.Bus
		} else if opts.Channel != "" {
			if bus, err := realtime.OpenChannel(ctx, opts.Channel); err == nil {
				c.bus = bus
				c.ownBus = true
			}
		}
		if c.bus != nil {
			c.bus.OnMessage(func(_ []byte) {
				c.scheduleRemoteReload()
			})
		}

		if hasOwner && owner != nil {
			owner.OnCleanup(c.Close)
		}
		if ctx.Done() != nil {
			c.mu.Lock()
			if !c.closed {
				c.stopAfter = context.AfterFunc(ctx, c.Close)
			}
			c.mu.Unlock()
		}
	} else {
		c.closed = true
	}

	return c
}

// List returns the live reactive KeyedList of items in the collection.
func (c *KeyedCollection[K, T]) List() *rx.KeyedList[K, T] {
	if c == nil {
		return nil
	}
	return c.list
}

// Loading returns the reactive loading status signal.
func (c *KeyedCollection[K, T]) Loading() *rx.Signal[bool] {
	if c == nil {
		return nil
	}
	return c.loading
}

// Err returns the reactive last-error signal.
func (c *KeyedCollection[K, T]) Err() *rx.Signal[error] {
	if c == nil {
		return nil
	}
	return c.errSig
}

// Load reads all items from the IndexedDB store, overlays any in-flight optimistic
// mutations (refreshing their rollback base from the freshly loaded snapshot),
// applies the configured Less sort order, and updates List().
func (c *KeyedCollection[K, T]) Load(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	if ctx == nil {
		ctx = c.ctx
	}
	if c.db == nil {
		c.errSig.Set(ErrClosed)
		return ErrClosed
	}
	if c.store == "" {
		c.errSig.Set(ErrInvalidName)
		return ErrInvalidName
	}

	c.loading.Set(true)
	defer c.loading.Set(false)

	c.mu.Lock()
	loadStartCommitSeq := c.commitSeq
	c.mu.Unlock()

	var items []T
	err := c.db.ReadTx(ctx, []string{c.store}, func(tx *Tx) error {
		f := GetAll[T](tx, c.store, c.codecs...)
		Then(tx, f, func(all []T) error {
			items = all
			return nil
		})
		return nil
	})
	if err != nil {
		c.errSig.Set(err)
		return err
	}

	c.mu.Lock()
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
			slices.SortFunc(extra, func(a, b pendingOp[T]) int {
				return cmp.Compare(a.insertSeq, b.insertSeq)
			})
		}
		for _, op := range extra {
			out = append(out, op.item)
		}
	}
	c.sortItems(out)
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpReplaceAll, items: out})

	c.errSig.Set(nil)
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

	c.mu.Lock()
	c.seq++
	opSeq := c.seq
	insertSeq := opSeq
	var prevItem T
	var hadPrev bool
	var prevCommitSeq uint64
	if prev, ok := c.pending[key]; ok {
		if !prev.deleted && prev.insertSeq > 0 {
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
		item:          item,
		prevItem:      prevItem,
		hadPrev:       hadPrev,
		prevCommitSeq: prevCommitSeq,
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: key, item: item})

	c.queue.EnqueueDone(func(qctx context.Context) error {
		if c.db == nil {
			return ErrClosed
		}
		if c.store == "" {
			return ErrInvalidName
		}
		return Put[T](qctx, c.db, c.store, storeKey, item, c.codecs...)
	}, func(err error) {
		c.mu.Lock()
		if err == nil {
			c.commitSeq++
			commitSeq := c.commitSeq
			if p, ok := c.pending[key]; ok {
				if p.seq == opSeq {
					delete(c.pending, key)
				} else {
					p.prevItem = item
					p.hadPrev = true
					p.prevCommitSeq = commitSeq
					c.pending[key] = p
				}
			}
			c.mu.Unlock()
			c.errSig.Set(nil)
			c.notifyPeers("put:" + storeKey)
		} else {
			if p, ok := c.pending[key]; ok && p.seq == opSeq {
				delete(c.pending, key)
				if p.hadPrev {
					c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: key, item: p.prevItem})
				} else {
					c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: key})
				}
			} else {
				c.mu.Unlock()
			}
			c.errSig.Set(err)
		}
		callDone(onDone, err)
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

	entries := make([]putBatchEntry[K, T], 0, len(items))
	indexByKey := make(map[K]int, len(items))
	for _, item := range items {
		key := c.keyFn(item)
		if idx, exists := indexByKey[key]; exists {
			entries[idx].item = item
			continue
		}
		indexByKey[key] = len(entries)
		entries = append(entries, putBatchEntry[K, T]{key: key, item: item})
	}

	c.mu.Lock()
	baseSeq := c.seq
	batchOpSeq := baseSeq + uint64(len(entries))
	c.seq = batchOpSeq
	for i, e := range entries {
		insertSeq := baseSeq + uint64(i) + 1
		var prevItem T
		var hadPrev bool
		var prevCommitSeq uint64
		if prev, ok := c.pending[e.key]; ok {
			if !prev.deleted && prev.insertSeq > 0 {
				insertSeq = prev.insertSeq
			}
			prevItem = prev.prevItem
			hadPrev = prev.hadPrev
			prevCommitSeq = prev.prevCommitSeq
		} else {
			prevItem, hadPrev = c.lookupStateLocked(e.key)
		}
		c.pending[e.key] = pendingOp[T]{
			seq:           batchOpSeq,
			insertSeq:     insertSeq,
			item:          e.item,
			prevItem:      prevItem,
			hadPrev:       hadPrev,
			prevCommitSeq: prevCommitSeq,
		}
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpPutMany, entries: entries})

	total := len(entries)
	step := total / 20
	if step < 1 {
		step = 1
	}

	c.queue.EnqueueDone(func(qctx context.Context) error {
		if c.db == nil {
			return ErrClosed
		}
		if c.store == "" {
			return ErrInvalidName
		}
		return c.db.WriteTx(qctx, []string{c.store}, func(tx *Tx) error {
			for i, e := range entries {
				f := TxPut[T](tx, c.store, c.formatKey(e.key), e.item, c.codecs...)
				if err := f.immediateErr(); err != nil {
					return err
				}
				if onProgress != nil && ((i+1)%step == 0 || i+1 == total) {
					onProgress(i+1, total)
				}
			}
			return nil
		})
	}, func(err error) {
		c.mu.Lock()
		if err == nil {
			c.commitSeq++
			commitSeq := c.commitSeq
			for _, e := range entries {
				if p, ok := c.pending[e.key]; ok {
					if p.seq == batchOpSeq {
						delete(c.pending, e.key)
					} else {
						p.prevItem = e.item
						p.hadPrev = true
						p.prevCommitSeq = commitSeq
						c.pending[e.key] = p
					}
				}
			}
			c.mu.Unlock()
			c.errSig.Set(nil)
			c.notifyPeers("put-many")
		} else {
			var restore []putBatchEntry[K, T]
			var remove []K
			for _, e := range entries {
				if p, ok := c.pending[e.key]; ok && p.seq == batchOpSeq {
					delete(c.pending, e.key)
					if p.hadPrev {
						restore = append(restore, putBatchEntry[K, T]{key: e.key, item: p.prevItem})
					} else {
						remove = append(remove, e.key)
					}
				}
			}
			c.enqueueRollbackLocked(restore, remove)
			c.errSig.Set(err)
		}
		callDone(onDone, err)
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
	entries := make([]putBatchEntry[K, T], 0, len(items))
	nextKeys := make(map[K]int, len(items))
	for _, item := range items {
		key := c.keyFn(item)
		if idx, exists := nextKeys[key]; exists {
			entries[idx].item = item
			continue
		}
		nextKeys[key] = len(entries)
		entries = append(entries, putBatchEntry[K, T]{key: key, item: item})
	}

	c.mu.Lock()
	// Collect keys currently in the live list (or pending) that are absent from items.
	removedSet := make(map[K]struct{})
	nLive := c.list.PeekLen()
	for i := 0; i < nLive; i++ {
		if existing, ok := c.list.At(rx.Untracked(), i); ok {
			k := c.keyFn(existing)
			if _, keep := nextKeys[k]; !keep {
				removedSet[k] = struct{}{}
			}
		}
	}
	for k, op := range c.pending {
		if !op.deleted {
			if _, keep := nextKeys[k]; !keep {
				removedSet[k] = struct{}{}
			}
		}
	}
	removedKeys := make([]K, 0, len(removedSet))
	for k := range removedSet {
		removedKeys = append(removedKeys, k)
	}

	baseSeq := c.seq
	batchOpSeq := baseSeq + uint64(len(entries)+len(removedKeys)+1)
	c.seq = batchOpSeq

	for i, e := range entries {
		insertSeq := baseSeq + uint64(i) + 1
		var prevItem T
		var hadPrev bool
		var prevCommitSeq uint64
		if prev, ok := c.pending[e.key]; ok {
			prevItem = prev.prevItem
			hadPrev = prev.hadPrev
			prevCommitSeq = prev.prevCommitSeq
		} else {
			prevItem, hadPrev = c.lookupStateLocked(e.key)
		}
		c.pending[e.key] = pendingOp[T]{
			seq:           batchOpSeq,
			insertSeq:     insertSeq,
			item:          e.item,
			prevItem:      prevItem,
			hadPrev:       hadPrev,
			prevCommitSeq: prevCommitSeq,
		}
	}
	for _, rk := range removedKeys {
		var prevItem T
		var hadPrev bool
		var prevCommitSeq uint64
		if prev, ok := c.pending[rk]; ok {
			prevItem = prev.prevItem
			hadPrev = prev.hadPrev
			prevCommitSeq = prev.prevCommitSeq
		} else {
			prevItem, hadPrev = c.lookupStateLocked(rk)
		}
		c.pending[rk] = pendingOp[T]{
			seq:           batchOpSeq,
			deleted:       true,
			prevItem:      prevItem,
			hadPrev:       hadPrev,
			prevCommitSeq: prevCommitSeq,
		}
	}

	out := make([]T, len(entries))
	for i, e := range entries {
		out[i] = e.item
	}
	if c.less != nil && len(out) > 1 {
		less := c.less
		slices.SortStableFunc(out, func(a, b T) int {
			if less(a, b) {
				return -1
			}
			if less(b, a) {
				return 1
			}
			return 0
		})
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpReplaceAll, items: out})

	total := len(removedKeys) + len(entries)
	step := total / 20
	if step < 1 {
		step = 1
	}

	c.queue.EnqueueDone(func(qctx context.Context) error {
		if c.db == nil {
			return ErrClosed
		}
		if c.store == "" {
			return ErrInvalidName
		}
		if total == 0 {
			if onProgress != nil {
				onProgress(0, 0)
			}
			return nil
		}
		return c.db.WriteTx(qctx, []string{c.store}, func(tx *Tx) error {
			done := 0
			for _, rk := range removedKeys {
				f := TxDelete(tx, c.store, c.formatKey(rk))
				if err := f.immediateErr(); err != nil {
					return err
				}
				done++
				if onProgress != nil && (done%step == 0 || done == total) {
					onProgress(done, total)
				}
			}
			for _, e := range entries {
				f := TxPut[T](tx, c.store, c.formatKey(e.key), e.item, c.codecs...)
				if err := f.immediateErr(); err != nil {
					return err
				}
				done++
				if onProgress != nil && (done%step == 0 || done == total) {
					onProgress(done, total)
				}
			}
			return nil
		})
	}, func(err error) {
		c.mu.Lock()
		if err == nil {
			c.commitSeq++
			commitSeq := c.commitSeq
			for _, rk := range removedKeys {
				if p, ok := c.pending[rk]; ok {
					if p.seq == batchOpSeq {
						delete(c.pending, rk)
					} else {
						var zero T
						p.prevItem = zero
						p.hadPrev = false
						p.prevCommitSeq = commitSeq
						c.pending[rk] = p
					}
				}
			}
			for _, e := range entries {
				if p, ok := c.pending[e.key]; ok {
					if p.seq == batchOpSeq {
						delete(c.pending, e.key)
					} else {
						p.prevItem = e.item
						p.hadPrev = true
						p.prevCommitSeq = commitSeq
						c.pending[e.key] = p
					}
				}
			}
			c.mu.Unlock()
			c.errSig.Set(nil)
			c.notifyPeers("replace")
		} else {
			var restore []putBatchEntry[K, T]
			var remove []K
			for _, rk := range removedKeys {
				if p, ok := c.pending[rk]; ok && p.seq == batchOpSeq {
					delete(c.pending, rk)
					if p.hadPrev {
						restore = append(restore, putBatchEntry[K, T]{key: rk, item: p.prevItem})
					}
				}
			}
			for _, e := range entries {
				if p, ok := c.pending[e.key]; ok && p.seq == batchOpSeq {
					delete(c.pending, e.key)
					if p.hadPrev {
						restore = append(restore, putBatchEntry[K, T]{key: e.key, item: p.prevItem})
					} else {
						remove = append(remove, e.key)
					}
				}
			}
			c.enqueueRollbackLocked(restore, remove)
			c.errSig.Set(err)
		}
		callDone(onDone, err)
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

	c.mu.Lock()
	c.seq++
	opSeq := c.seq
	var prevItem T
	var hadPrev bool
	var prevCommitSeq uint64
	if prev, ok := c.pending[id]; ok {
		prevItem = prev.prevItem
		hadPrev = prev.hadPrev
		prevCommitSeq = prev.prevCommitSeq
	} else {
		prevItem, hadPrev = c.lookupStateLocked(id)
	}
	c.pending[id] = pendingOp[T]{
		seq:           opSeq,
		deleted:       true,
		prevItem:      prevItem,
		hadPrev:       hadPrev,
		prevCommitSeq: prevCommitSeq,
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: id})

	c.queue.EnqueueDone(func(qctx context.Context) error {
		if c.db == nil {
			return ErrClosed
		}
		if c.store == "" {
			return ErrInvalidName
		}
		return Delete(qctx, c.db, c.store, storeKey)
	}, func(err error) {
		c.mu.Lock()
		if err == nil {
			c.commitSeq++
			commitSeq := c.commitSeq
			if p, ok := c.pending[id]; ok {
				if p.seq == opSeq {
					delete(c.pending, id)
				} else {
					var zero T
					p.prevItem = zero
					p.hadPrev = false
					p.prevCommitSeq = commitSeq
					c.pending[id] = p
				}
			}
			c.mu.Unlock()
			c.errSig.Set(nil)
			c.notifyPeers("del:" + storeKey)
		} else {
			if p, ok := c.pending[id]; ok && p.seq == opSeq {
				delete(c.pending, id)
				if p.hadPrev {
					c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: id, item: p.prevItem})
				} else {
					c.mu.Unlock()
				}
			} else {
				c.mu.Unlock()
			}
			c.errSig.Set(err)
		}
		callDone(onDone, err)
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

	uniqueIDs := make([]K, 0, len(ids))
	seen := make(map[K]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}

	c.mu.Lock()
	c.seq++
	batchOpSeq := c.seq
	for _, id := range uniqueIDs {
		var prevItem T
		var hadPrev bool
		var prevCommitSeq uint64
		if prev, ok := c.pending[id]; ok {
			prevItem = prev.prevItem
			hadPrev = prev.hadPrev
			prevCommitSeq = prev.prevCommitSeq
		} else {
			prevItem, hadPrev = c.lookupStateLocked(id)
		}
		c.pending[id] = pendingOp[T]{
			seq:           batchOpSeq,
			deleted:       true,
			prevItem:      prevItem,
			hadPrev:       hadPrev,
			prevCommitSeq: prevCommitSeq,
		}
	}
	c.enqueueListOpLocked(listOp[K, T]{kind: listOpDeleteMany, keys: uniqueIDs})

	c.queue.EnqueueDone(func(qctx context.Context) error {
		if c.db == nil {
			return ErrClosed
		}
		if c.store == "" {
			return ErrInvalidName
		}
		return c.db.WriteTx(qctx, []string{c.store}, func(tx *Tx) error {
			for _, id := range uniqueIDs {
				f := TxDelete(tx, c.store, c.formatKey(id))
				if err := f.immediateErr(); err != nil {
					return err
				}
			}
			return nil
		})
	}, func(err error) {
		c.mu.Lock()
		if err == nil {
			c.commitSeq++
			commitSeq := c.commitSeq
			var zero T
			for _, id := range uniqueIDs {
				if p, ok := c.pending[id]; ok {
					if p.seq == batchOpSeq {
						delete(c.pending, id)
					} else {
						p.prevItem = zero
						p.hadPrev = false
						p.prevCommitSeq = commitSeq
						c.pending[id] = p
					}
				}
			}
			c.mu.Unlock()
			c.errSig.Set(nil)
			c.notifyPeers("del-many")
		} else {
			var restore []putBatchEntry[K, T]
			for _, id := range uniqueIDs {
				if p, ok := c.pending[id]; ok && p.seq == batchOpSeq {
					delete(c.pending, id)
					if p.hadPrev {
						restore = append(restore, putBatchEntry[K, T]{key: id, item: p.prevItem})
					}
				}
			}
			c.enqueueRollbackLocked(restore, nil)
			c.errSig.Set(err)
		}
		callDone(onDone, err)
	})
}

// Flush waits until all previously enqueued writes and remote reloads on this
// collection's WriteQueue have completed, or until ctx is canceled.
func (c *KeyedCollection[K, T]) Flush(ctx context.Context) error {
	if c == nil || c.queue == nil {
		return ErrClosed
	}
	return c.queue.Flush(ctx)
}

// Close releases resources owned by this KeyedCollection (its BroadcastChannel
// and WriteQueue if created by NewKeyedCollection). Close is idempotent.
func (c *KeyedCollection[K, T]) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	stopAfter := c.stopAfter
	c.stopAfter = nil
	ownBus := c.ownBus
	bus := c.bus
	ownQueue := c.ownQueue
	queue := c.queue
	c.mu.Unlock()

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

func (c *KeyedCollection[K, T]) lookupStateLocked(key K) (T, bool) {
	if !c.publishing {
		return c.list.PeekKey(key)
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
	return c.list.PeekKey(key)
}

// enqueueRollbackLocked must be called with c.mu held and always releases c.mu.
func (c *KeyedCollection[K, T]) enqueueRollbackLocked(restore []putBatchEntry[K, T], remove []K) {
	switch {
	case len(restore) == 0 && len(remove) == 0:
		c.mu.Unlock()
	case len(restore) == 1 && len(remove) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpPut, key: restore[0].key, item: restore[0].item})
	case len(restore) == 0 && len(remove) == 1:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpDelete, key: remove[0]})
	case len(restore) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpDeleteMany, keys: remove})
	case len(remove) == 0:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpPutMany, entries: restore})
	default:
		c.enqueueListOpLocked(listOp[K, T]{kind: listOpRollbackBatch, entries: restore, keys: remove})
	}
}

// enqueueListOpLocked must be called with c.mu held and always releases c.mu.
// If another goroutine or outer reactive frame holds the c.publishing lease, op
// is appended to c.listOps to be applied in strict FIFO order without deadlocking.
func (c *KeyedCollection[K, T]) enqueueListOpLocked(op listOp[K, T]) {
	if c.publishing {
		c.listOps = append(c.listOps, op)
		c.mu.Unlock()
		return
	}
	c.publishing = true
	c.currentOp = op
	c.hasCurrentOp = true
	c.mu.Unlock()
	c.drainListOps(op)
}

func (c *KeyedCollection[K, T]) drainListOps(op listOp[K, T]) {
	finished := false
	defer func() {
		if !finished {
			c.mu.Lock()
			c.currentOp = listOp[K, T]{}
			c.hasCurrentOp = false
			c.publishing = false
			c.mu.Unlock()
		}
	}()
	for {
		c.applyListOp(op)

		c.mu.Lock()
		c.currentOp = listOp[K, T]{}
		if len(c.listOps) == 0 {
			c.hasCurrentOp = false
			c.publishing = false
			finished = true
			c.mu.Unlock()
			return
		}
		op = c.listOps[0]
		c.listOps[0] = listOp[K, T]{}
		c.listOps = c.listOps[1:]
		if len(c.listOps) == 0 {
			c.listOps = c.listOps[:0]
		}
		c.currentOp = op
		c.mu.Unlock()
	}
}

func (c *KeyedCollection[K, T]) applyListOp(op listOp[K, T]) {
	switch op.kind {
	case listOpPut:
		c.applyPutToList(op.key, op.item)
	case listOpDelete:
		c.list.RemoveKey(op.key)
	case listOpPutMany:
		c.applyPutManyToList(op.entries)
	case listOpDeleteMany:
		c.applyDeleteManyToList(op.keys)
	case listOpRollbackBatch:
		c.applyRollbackBatchToList(op.entries, op.keys)
	case listOpReplaceAll:
		c.list.SetAll(op.items)
	}
}

func (c *KeyedCollection[K, T]) sortItems(items []T) {
	if c.less == nil || len(items) <= 1 {
		return
	}
	slices.SortStableFunc(items, func(a, b T) int {
		if c.less(a, b) {
			return -1
		}
		if c.less(b, a) {
			return 1
		}
		return 0
	})
}

func (c *KeyedCollection[K, T]) applyPutToList(key K, item T) {
	untracked := rx.Untracked()
	if c.less == nil {
		if idx := c.list.IndexOf(untracked, key); idx >= 0 {
			c.list.Set(idx, item)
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
			c.list.Set(oldIdx, item)
			return
		}

		var toIdx int
		if !leftOK {
			lo, hi := 0, oldIdx
			for lo < hi {
				mid := lo + (hi-lo)/2
				midItem, _ := c.list.At(untracked, mid)
				if c.less(item, midItem) {
					hi = mid
				} else {
					lo = mid + 1
				}
			}
			toIdx = lo
		} else {
			lo, hi := oldIdx+1, n
			for lo < hi {
				mid := lo + (hi-lo)/2
				midItem, _ := c.list.At(untracked, mid)
				if c.less(midItem, item) {
					lo = mid + 1
				} else {
					hi = mid
				}
			}
			toIdx = lo - 1
		}

		rx.Batch(c.ctx, func() {
			c.list.Set(oldIdx, item)
			c.list.MoveKey(key, toIdx)
		})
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
	lo, hi := 1, n
	for lo < hi {
		mid := lo + (hi-lo)/2
		midItem, _ := c.list.At(untracked, mid)
		if c.less(item, midItem) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	if lo == n {
		c.list.Append(item)
	} else {
		c.list.InsertAt(lo, item)
	}
}

func (c *KeyedCollection[K, T]) applyPutManyToList(entries []putBatchEntry[K, T]) {
	if len(entries) == 0 {
		return
	}
	cur := c.list.PeekAll()
	var out []T
	if len(cur) == 0 {
		out = make([]T, len(entries))
		for i, e := range entries {
			out[i] = e.item
		}
	} else {
		byKey := make(map[K]int, len(entries))
		for i, e := range entries {
			byKey[e.key] = i
		}
		replaced := make([]bool, len(entries))
		out = make([]T, 0, len(cur)+len(entries))
		for _, item := range cur {
			if idx, ok := byKey[c.keyFn(item)]; ok {
				out = append(out, entries[idx].item)
				replaced[idx] = true
			} else {
				out = append(out, item)
			}
		}
		for i, e := range entries {
			if !replaced[i] {
				out = append(out, e.item)
			}
		}
	}
	c.sortItems(out)
	c.list.SetAll(out)
}

func (c *KeyedCollection[K, T]) applyDeleteManyToList(keys []K) {
	if len(keys) == 0 {
		return
	}
	if len(keys) == 1 {
		c.list.RemoveKey(keys[0])
		return
	}
	delSet := make(map[K]struct{}, len(keys))
	for _, k := range keys {
		delSet[k] = struct{}{}
	}
	cur := c.list.PeekAll()
	out := make([]T, 0, len(cur))
	for _, item := range cur {
		if _, drop := delSet[c.keyFn(item)]; !drop {
			out = append(out, item)
		}
	}
	c.list.SetAll(out)
}

func (c *KeyedCollection[K, T]) applyRollbackBatchToList(restore []putBatchEntry[K, T], remove []K) {
	delSet := make(map[K]struct{}, len(remove))
	for _, k := range remove {
		delSet[k] = struct{}{}
	}
	restoreIdx := make(map[K]int, len(restore))
	for i, e := range restore {
		restoreIdx[e.key] = i
	}
	replaced := make([]bool, len(restore))
	cur := c.list.PeekAll()
	out := make([]T, 0, len(cur)+len(restore))
	for _, item := range cur {
		k := c.keyFn(item)
		if _, drop := delSet[k]; drop {
			continue
		}
		if idx, ok := restoreIdx[k]; ok {
			out = append(out, restore[idx].item)
			replaced[idx] = true
			continue
		}
		out = append(out, item)
	}
	for i, e := range restore {
		if !replaced[i] {
			out = append(out, e.item)
		}
	}
	c.sortItems(out)
	c.list.SetAll(out)
}

func (c *KeyedCollection[K, T]) notifyPeers(msg string) {
	c.mu.Lock()
	closed := c.closed
	bus := c.bus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post([]byte(msg))
}

func (c *KeyedCollection[K, T]) scheduleRemoteReload() {
	c.mu.Lock()
	if c.closed || c.reloadPending {
		c.mu.Unlock()
		return
	}
	c.reloadPending = true
	c.mu.Unlock()

	c.queue.Enqueue(func(qctx context.Context) error {
		c.mu.Lock()
		c.reloadPending = false
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return nil
		}
		return c.Reload(qctx)
	})
}

func defaultFormatKey[K comparable](k K) string {
	switch v := any(k).(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uintptr:
		return strconv.FormatUint(uint64(v), 10)
	default:
		return ""
	}
}
