package idb

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"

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
}

type pendingOp[T any] struct {
	seq       uint64
	insertSeq uint64
	deleted   bool
	item      T
}

// Collection binds an IndexedDB object store to a live sorted *rx.KeyedList[string, T],
// serializing writes via a FIFO WriteQueue and synchronizing across browser tabs
// via BroadcastChannel.
type Collection[T any] struct {
	ctx      context.Context
	db       *DB
	store    string
	codecs   []Codec[T]
	keyFn    func(T) string
	less     func(a, b T) bool
	list     *rx.KeyedList[string, T]
	loading  *rx.Signal[bool]
	errSig   *rx.Signal[error]
	queue    *WriteQueue
	ownQueue bool
	bus      *realtime.BroadcastBus
	ownBus   bool

	mu             sync.Mutex
	seq            uint64
	persisted      map[string]T
	persistedOrder []string
	pending        map[string]pendingOp[T]
	publishing     bool
	listDirty      bool
	reloadPending  bool
	closed         bool
	stopAfter      func() bool
}

// NewCollection creates a live reactive Collection[T] backed by db and opts.Store.
// Owned resources (WriteQueue and BroadcastChannel) are automatically cleaned up
// when the ctx rx.Owner disposes or ctx is canceled.
func NewCollection[T any](ctx context.Context, db *DB, opts CollectionOptions[T]) *Collection[T] {
	if ctx == nil {
		ctx = context.Background()
	}

	keyFn := opts.Key
	if keyFn == nil {
		keyFn = func(T) string { return "" }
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

	c := &Collection[T]{
		ctx:       ctx,
		db:        db,
		store:     opts.Store,
		codecs:    codecs,
		keyFn:     keyFn,
		less:      opts.Less,
		list:      rx.NewKeyedListEqual[string, T](nil, keyFn, opts.Equal),
		loading:   rx.New(false),
		errSig:    rx.NewEqual[error](nil, func(a, b error) bool { return a == nil && b == nil }),
		queue:     queue,
		ownQueue:  ownQueue,
		persisted: make(map[string]T),
		pending:   make(map[string]pendingOp[T]),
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
func (c *Collection[T]) List() *rx.KeyedList[string, T] {
	if c == nil {
		return nil
	}
	return c.list
}

// Loading returns the reactive loading status signal.
func (c *Collection[T]) Loading() *rx.Signal[bool] {
	if c == nil {
		return nil
	}
	return c.loading
}

// Err returns the reactive last-error signal.
func (c *Collection[T]) Err() *rx.Signal[error] {
	if c == nil {
		return nil
	}
	return c.errSig
}

// Load reads all items from the IndexedDB store, applies any in-flight optimistic
// mutations and configured Less sort order, and updates List().
func (c *Collection[T]) Load(ctx context.Context) error {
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
	nextPersisted := make(map[string]T, len(items))
	nextOrder := make([]string, 0, len(items))
	for _, item := range items {
		k := c.keyFn(item)
		if _, dup := nextPersisted[k]; !dup {
			nextOrder = append(nextOrder, k)
		}
		nextPersisted[k] = item
	}
	c.persisted = nextPersisted
	c.persistedOrder = nextOrder
	c.mu.Unlock()

	c.publishList()
	c.errSig.Set(nil)
	return nil
}

// Reload refreshes the collection from IndexedDB.
func (c *Collection[T]) Reload(ctx context.Context) error {
	return c.Load(ctx)
}

// Put optimistically upserts item into List() (maintaining Less sort order when
// configured), enqueues the IndexedDB write on the FIFO WriteQueue, notifies
// peer tabs via BroadcastChannel on success, and invokes any onDone callbacks.
func (c *Collection[T]) Put(item T, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}

	key := c.keyFn(item)
	c.mu.Lock()
	c.seq++
	opSeq := c.seq
	insertSeq := opSeq
	if prev, ok := c.pending[key]; ok && !prev.deleted && prev.insertSeq > 0 {
		insertSeq = prev.insertSeq
	}
	c.pending[key] = pendingOp[T]{seq: opSeq, insertSeq: insertSeq, item: item}
	c.mu.Unlock()

	c.publishList()

	var ran atomic.Bool
	ch := c.queue.Enqueue(func(qctx context.Context) error {
		ran.Store(true)
		var err error
		if c.db == nil {
			err = ErrClosed
		} else if c.store == "" {
			err = ErrInvalidName
		} else {
			err = Put[T](qctx, c.db, c.store, key, item, c.codecs...)
		}

		c.mu.Lock()
		if err == nil {
			if _, exists := c.persisted[key]; !exists {
				c.persistedOrder = append(c.persistedOrder, key)
			}
			c.persisted[key] = item
		}
		if p, ok := c.pending[key]; ok && p.seq == opSeq {
			delete(c.pending, key)
		}
		c.mu.Unlock()

		if err != nil {
			c.errSig.Set(err)
		} else {
			c.errSig.Set(nil)
			c.notifyPeers("put:" + key)
		}
		callDone(onDone, err)
		return err
	})

	select {
	case err := <-ch:
		if !ran.Load() {
			c.clearPendingIfMatch(key, opSeq)
			c.errSig.Set(err)
			callDone(onDone, err)
		}
	default:
	}
}

// Delete optimistically removes id from List(), enqueues the IndexedDB delete
// on the FIFO WriteQueue, notifies peer tabs via BroadcastChannel on success,
// and invokes any onDone callbacks.
func (c *Collection[T]) Delete(id string, onDone ...func(error)) {
	if c == nil {
		callDone(onDone, ErrClosed)
		return
	}

	c.mu.Lock()
	c.seq++
	opSeq := c.seq
	c.pending[id] = pendingOp[T]{seq: opSeq, deleted: true}
	c.mu.Unlock()

	c.publishList()

	var ran atomic.Bool
	ch := c.queue.Enqueue(func(qctx context.Context) error {
		ran.Store(true)
		var err error
		if c.db == nil {
			err = ErrClosed
		} else if c.store == "" {
			err = ErrInvalidName
		} else {
			err = Delete(qctx, c.db, c.store, id)
		}

		c.mu.Lock()
		if err == nil {
			if _, exists := c.persisted[id]; exists {
				delete(c.persisted, id)
				for i, k := range c.persistedOrder {
					if k == id {
						c.persistedOrder = append(c.persistedOrder[:i], c.persistedOrder[i+1:]...)
						break
					}
				}
			}
		}
		if p, ok := c.pending[id]; ok && p.seq == opSeq {
			delete(c.pending, id)
		}
		c.mu.Unlock()

		if err != nil {
			c.errSig.Set(err)
		} else {
			c.errSig.Set(nil)
			c.notifyPeers("del:" + id)
		}
		callDone(onDone, err)
		return err
	})

	select {
	case err := <-ch:
		if !ran.Load() {
			c.clearPendingIfMatch(id, opSeq)
			c.errSig.Set(err)
			callDone(onDone, err)
		}
	default:
	}
}

// Flush waits until all previously enqueued writes and remote reloads on this
// collection's WriteQueue have completed, or until ctx is canceled.
func (c *Collection[T]) Flush(ctx context.Context) error {
	if c == nil || c.queue == nil {
		return ErrClosed
	}
	return c.queue.Flush(ctx)
}

// Close releases resources owned by this Collection (its BroadcastChannel and
// WriteQueue if created by NewCollection). Close is idempotent.
func (c *Collection[T]) Close() {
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

func (c *Collection[T]) publishList() {
	c.mu.Lock()
	c.listDirty = true
	if c.publishing {
		c.mu.Unlock()
		return
	}
	c.publishing = true
	for c.listDirty {
		c.listDirty = false
		items := c.buildListSnapshotLocked()
		c.mu.Unlock()

		c.list.SetAll(items)

		c.mu.Lock()
	}
	c.publishing = false
	c.mu.Unlock()
}

func (c *Collection[T]) buildListSnapshotLocked() []T {
	out := make([]T, 0, len(c.persistedOrder)+len(c.pending))
	seen := make(map[string]struct{}, len(c.persistedOrder))
	for _, k := range c.persistedOrder {
		seen[k] = struct{}{}
		if op, ok := c.pending[k]; ok {
			if op.deleted {
				continue
			}
			out = append(out, op.item)
			continue
		}
		if item, ok := c.persisted[k]; ok {
			out = append(out, item)
		}
	}

	if len(c.pending) > 0 {
		var extra []pendingOp[T]
		for k, op := range c.pending {
			if _, already := seen[k]; already || op.deleted {
				continue
			}
			extra = append(extra, op)
		}
		if len(extra) > 1 {
			sort.Slice(extra, func(i, j int) bool {
				return extra[i].insertSeq < extra[j].insertSeq
			})
		}
		for _, op := range extra {
			out = append(out, op.item)
		}
	}

	if c.less != nil && len(out) > 1 {
		sort.SliceStable(out, func(i, j int) bool {
			return c.less(out[i], out[j])
		})
	}
	return out
}

func (c *Collection[T]) clearPendingIfMatch(key string, opSeq uint64) {
	c.mu.Lock()
	if p, ok := c.pending[key]; ok && p.seq == opSeq {
		delete(c.pending, key)
	}
	c.mu.Unlock()
}

func (c *Collection[T]) notifyPeers(msg string) {
	c.mu.Lock()
	closed := c.closed
	bus := c.bus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post([]byte(msg))
}

func (c *Collection[T]) scheduleRemoteReload() {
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

func callDone(fns []func(error), err error) {
	for _, fn := range fns {
		if fn != nil {
			fn(err)
		}
	}
}
