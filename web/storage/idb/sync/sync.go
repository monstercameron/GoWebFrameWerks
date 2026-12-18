// Package sync provides a local-first synchronization engine over IndexedDB
// (*idb.DB), combining instant offline local reads/writes, a reactive sorted
// *rx.KeyedList[string, T], an outbox queue for deferred push synchronization,
// pluggable conflict resolution (including LastWriteWins), and automatic
// multi-tab fanout via BroadcastChannel.
package sync

import (
	"context"
	"errors"
	"runtime"
	"sort"
	gosync "sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

var (
	// ErrOffline indicates a Push or Pull failed because the client is offline
	// or the remote endpoint is unreachable. Errors wrapping ErrOffline set
	// Engine.Status() to StatusOffline while preserving the outbox for retry.
	ErrOffline = errors.New("idb/sync: offline")
	// ErrClosed indicates an operation was attempted on a closed or nil Engine.
	ErrClosed = errors.New("idb/sync: engine closed")
	// ErrInvalidOptions indicates required Engine Options (such as DB, Store, or Key) are missing.
	ErrInvalidOptions = errors.New("idb/sync: invalid options")
)

// OpKind identifies the kind of local mutation recorded in the outbox.
type OpKind uint8

const (
	// OpPut records a local insert or update.
	OpPut OpKind = iota
	// OpDelete records a local deletion.
	OpDelete
)

// String returns the human-readable name of OpKind.
func (k OpKind) String() string {
	switch k {
	case OpPut:
		return "put"
	case OpDelete:
		return "delete"
	default:
		return "unknown"
	}
}

// Mutation represents a single pending local mutation queued for push sync.
type Mutation[T any] struct {
	Kind      OpKind
	ID        string
	Value     T
	UpdatedAt int64
}

// SyncStatus represents the lifecycle state of a sync Engine.
type SyncStatus int

const (
	// StatusIdle indicates no sync operation is currently running.
	StatusIdle SyncStatus = iota
	// StatusSyncing indicates a Push/Pull sync cycle is in progress.
	StatusSyncing
	// StatusOffline indicates the last sync failed due to offline/network unavailability.
	StatusOffline
	// StatusError indicates the last sync failed with a non-offline error.
	StatusError
)

// String returns the human-readable name of SyncStatus.
func (s SyncStatus) String() string {
	switch s {
	case StatusIdle:
		return "idle"
	case StatusSyncing:
		return "syncing"
	case StatusOffline:
		return "offline"
	case StatusError:
		return "error"
	default:
		return "unknown"
	}
}

// ConflictResolver merges a conflicting local and remote version of the same record.
type ConflictResolver[T any] func(local, remote T) T

// LastWriteWins returns a ConflictResolver that selects whichever record has
// the greater UpdatedAt timestamp, breaking ties in favor of remote.
func LastWriteWins[T any](updatedAt func(T) int64) ConflictResolver[T] {
	return func(local, remote T) T {
		if updatedAt == nil {
			return remote
		}
		if updatedAt(local) > updatedAt(remote) {
			return local
		}
		return remote
	}
}

// Options configures a local-first sync Engine[T].
type Options[T any] struct {
	// DB is the opened IndexedDB database storing local records.
	DB *idb.DB
	// Store is the IndexedDB object store name.
	Store string
	// Codec encodes and decodes items of type T without reflection.
	// Optional for built-in types ([]byte, string, int, int64, float64, bool).
	Codec idb.Codec[T]
	// Key extracts the unique string primary key for an item.
	Key func(T) string
	// UpdatedAt extracts a monotonic or timestamp version for an item,
	// used to populate Mutation.UpdatedAt and the default LastWriteWins resolver.
	UpdatedAt func(T) int64
	// Less optionally defines the display sort order of List().
	Less func(a, b T) bool
	// Equal optionally compares two items for value equality in KeyedList and
	// conflict detection. When non-nil and Equal(local, remote) is true,
	// OnConflict is skipped.
	Equal func(a, b T) bool
	// Channel optionally names a BroadcastChannel opened via realtime.OpenChannel
	// for cross-tab fanout.
	Channel string
	// Bus optionally supplies an already-opened *realtime.BroadcastBus (for example
	// via realtime.OpenChannelWithHub in isolated native tests). When non-nil,
	// Bus is used instead of opening Channel.
	Bus *realtime.BroadcastBus
	// Push sends pending local mutations to the remote backend.
	Push func(ctx context.Context, muts []Mutation[T]) error
	// Pull fetches remote changes since the last server cursor.
	Pull func(ctx context.Context, since int64) (items []T, deleted []string, serverCursor int64, err error)
	// OnConflict resolves conflicts between an existing local record and an
	// incoming remote record with the same key. Defaults to LastWriteWins(UpdatedAt).
	OnConflict ConflictResolver[T]
	// IsOffline optionally classifies an error returned by Push or Pull as an
	// offline/network error (setting Status to StatusOffline instead of StatusError).
	// Errors matching ErrOffline are always treated as offline.
	IsOffline func(error) bool
}

type outboxEntry[T any] struct {
	seq uint64
	mut Mutation[T]
}

// Engine is a local-first synchronization engine over an IndexedDB object store.
// Local reads and writes apply immediately against IndexedDB and the reactive
// *rx.KeyedList[string, T], while mutations are queued in an outbox until
// SyncNow pushes them and pulls/merges remote deltas.
type Engine[T any] struct {
	ctx        context.Context
	db         *idb.DB
	store      string
	codecs     []idb.Codec[T]
	keyFn      func(T) string
	updatedAt  func(T) int64
	less       func(a, b T) bool
	eq         func(a, b T) bool
	push       func(ctx context.Context, muts []Mutation[T]) error
	pull       func(ctx context.Context, since int64) ([]T, []string, int64, error)
	onConflict ConflictResolver[T]
	isOffline  func(error) bool

	list       *rx.KeyedList[string, T]
	statusSig  *rx.Signal[SyncStatus]
	pendingSig *rx.Signal[int]
	errSig     *rx.Signal[error]

	bus    *realtime.BroadcastBus
	ownBus bool

	syncMu        gosync.Mutex
	mu            gosync.Mutex
	seq           uint64
	cursor        int64
	outbox        []outboxEntry[T]
	outboxIdx     map[string]int
	reloadPending bool
	closed        bool
	stopAfter     func() bool
}

// New creates a local-first sync Engine[T] bound to ctx and any attached *rx.Owner.
// Owned BroadcastChannel resources are automatically released when ctx is canceled
// or the rx.Owner disposes.
func New[T any](ctx context.Context, opts Options[T]) *Engine[T] {
	if ctx == nil {
		ctx = context.Background()
	}

	keyFn := opts.Key
	if keyFn == nil {
		keyFn = func(T) string { return "" }
	}
	updatedAt := opts.UpdatedAt
	if updatedAt == nil {
		updatedAt = func(T) int64 { return 0 }
	}
	resolver := opts.OnConflict
	if resolver == nil {
		resolver = LastWriteWins(updatedAt)
	}

	var codecs []idb.Codec[T]
	if opts.Codec != nil {
		codecs = []idb.Codec[T]{opts.Codec}
	}

	e := &Engine[T]{
		ctx:        ctx,
		db:         opts.DB,
		store:      opts.Store,
		codecs:     codecs,
		keyFn:      keyFn,
		updatedAt:  updatedAt,
		less:       opts.Less,
		eq:         opts.Equal,
		push:       opts.Push,
		pull:       opts.Pull,
		onConflict: resolver,
		isOffline:  opts.IsOffline,
		list:       rx.NewKeyedListEqual[string, T](nil, keyFn, opts.Equal),
		statusSig:  rx.New(StatusIdle),
		pendingSig: rx.New(0),
		errSig:     rx.NewEqual[error](nil, func(a, b error) bool { return a == nil && b == nil }),
		outboxIdx:  make(map[string]int),
	}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	alreadyDone := ctx.Err() != nil || (hasOwner && owner != nil && owner.Disposed())

	if !alreadyDone {
		if opts.Bus != nil {
			e.bus = opts.Bus
		} else if opts.Channel != "" {
			if bus, err := realtime.OpenChannel(ctx, opts.Channel); err == nil {
				e.bus = bus
				e.ownBus = true
			}
		}
		if e.bus != nil {
			e.bus.OnMessage(func(_ []byte) {
				e.onPeerMessage()
			})
		}

		if hasOwner && owner != nil {
			owner.OnCleanup(e.Close)
		}
		if ctx.Done() != nil {
			e.mu.Lock()
			if !e.closed {
				e.stopAfter = context.AfterFunc(ctx, e.Close)
			}
			e.mu.Unlock()
		}
	} else {
		e.closed = true
	}

	return e
}

// List returns the live reactive sorted KeyedList of records.
func (e *Engine[T]) List() *rx.KeyedList[string, T] {
	if e == nil {
		return nil
	}
	return e.list
}

// Status returns the reactive SyncStatus signal.
func (e *Engine[T]) Status() *rx.Signal[SyncStatus] {
	if e == nil {
		return nil
	}
	return e.statusSig
}

// PendingCount returns the reactive count of pending outbox mutations.
func (e *Engine[T]) PendingCount() *rx.Signal[int] {
	if e == nil {
		return nil
	}
	return e.pendingSig
}

// Err returns the reactive last-error signal.
func (e *Engine[T]) Err() *rx.Signal[error] {
	if e == nil {
		return nil
	}
	return e.errSig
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
	err := e.db.ReadTx(ctx, []string{e.store}, func(tx *idb.Tx) error {
		f := idb.GetAll[T](tx, e.store, e.codecs...)
		idb.Then(tx, f, func(all []T) error {
			items = all
			return nil
		})
		return nil
	})
	if err != nil {
		e.errSig.Set(err)
		return err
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

	if err := idb.Put[T](ctx, e.db, e.store, id, item, e.codecs...); err != nil {
		e.errSig.Set(err)
		return err
	}

	pending := e.recordMutation(Mutation[T]{
		Kind:      OpPut,
		ID:        id,
		Value:     item,
		UpdatedAt: e.updatedAt(item),
	})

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

	if err := idb.Delete(ctx, e.db, e.store, id); err != nil {
		e.errSig.Set(err)
		return err
	}

	pending := e.recordMutation(Mutation[T]{
		Kind: OpDelete,
		ID:   id,
	})

	e.list.RemoveKey(id)
	e.pendingSig.Set(pending)
	e.errSig.Set(nil)
	e.notifyPeers("del:" + id)
	return nil
}

// SyncNow executes a Push-then-Pull synchronization cycle:
//  1. Pushes pending outbox mutations via Options.Push and clears pushed entries.
//  2. Pulls remote deltas since the last cursor via Options.Pull.
//  3. Resolves conflicts against local records via Options.OnConflict.
//  4. Persists merged records/deletions atomically to IndexedDB, updates List(),
//     and broadcasts to sibling tabs.
//
// If Push or Pull fails (for example while offline), unpushed mutations are
// preserved in the outbox for retry and Status transitions to StatusOffline or
// StatusError.
func (e *Engine[T]) SyncNow(ctx context.Context) error {
	if err := e.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = e.ctx
	}
	if err := ctx.Err(); err != nil {
		e.errSig.Set(err)
		e.statusSig.Set(e.statusForError(err))
		return err
	}

	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	if err := e.checkReady(); err != nil {
		return err
	}

	e.statusSig.Set(StatusSyncing)

	// Step 1: Push pending outbox mutations.
	snapEntries := e.snapshotOutbox()
	if len(snapEntries) > 0 && e.push != nil {
		muts := make([]Mutation[T], len(snapEntries))
		for i, entry := range snapEntries {
			muts[i] = entry.mut
		}
		if err := e.push(ctx, muts); err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(e.statusForError(err))
			return err
		}
		remaining := e.clearPushed(snapEntries)
		e.pendingSig.Set(remaining)
	}

	// Step 2: Pull remote deltas and merge with local IndexedDB state.
	if e.pull != nil {
		e.mu.Lock()
		since := e.cursor
		e.mu.Unlock()

		remoteItems, deletedIDs, serverCursor, err := e.pull(ctx, since)
		if err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(e.statusForError(err))
			return err
		}

		merged, err := e.applyRemoteDelta(ctx, remoteItems, deletedIDs)
		if err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(StatusError)
			return err
		}

		e.mu.Lock()
		if serverCursor > e.cursor {
			e.cursor = serverCursor
		}
		e.mu.Unlock()

		e.sortItems(merged)
		e.list.SetAll(merged)
		e.notifyPeers("sync")
	}

	e.errSig.Set(nil)
	e.statusSig.Set(StatusIdle)
	return nil
}

func (e *Engine[T]) applyRemoteDelta(ctx context.Context, remoteItems []T, deletedIDs []string) ([]T, error) {
	var finalItems []T

	err := e.db.WriteTx(ctx, []string{e.store}, func(tx *idb.Tx) error {
		f := idb.GetAll[T](tx, e.store, e.codecs...)
		idb.Then(tx, f, func(localAll []T) error {
			localMap := make(map[string]T, len(localAll)+len(remoteItems))
			for _, item := range localAll {
				localMap[e.keyFn(item)] = item
			}

			// Snapshot any concurrent local mutations enqueued while Pull was in flight
			// so a remote deletion cannot silently wipe a freshly created local edit.
			dirtyPuts := e.dirtyPutKeys()

			for _, remote := range remoteItems {
				id := e.keyFn(remote)
				if id == "" {
					continue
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

func (e *Engine[T]) recordMutation(m Mutation[T]) int {
	e.mu.Lock()
	e.seq++
	entry := outboxEntry[T]{seq: e.seq, mut: m}
	if idx, exists := e.outboxIdx[m.ID]; exists {
		e.outbox[idx] = entry
	} else {
		e.outboxIdx[m.ID] = len(e.outbox)
		e.outbox = append(e.outbox, entry)
	}
	n := len(e.outbox)
	e.mu.Unlock()
	return n
}

func (e *Engine[T]) snapshotOutbox() []outboxEntry[T] {
	e.mu.Lock()
	if len(e.outbox) == 0 {
		e.mu.Unlock()
		return nil
	}
	snap := make([]outboxEntry[T], len(e.outbox))
	copy(snap, e.outbox)
	e.mu.Unlock()
	return snap
}

func (e *Engine[T]) clearPushed(pushed []outboxEntry[T]) int {
	pushedSeq := make(map[string]uint64, len(pushed))
	for _, entry := range pushed {
		pushedSeq[entry.mut.ID] = entry.seq
	}

	e.mu.Lock()
	kept := e.outbox[:0]
	newIdx := make(map[string]int, len(e.outbox))
	for _, entry := range e.outbox {
		if seq, ok := pushedSeq[entry.mut.ID]; ok && entry.seq <= seq {
			continue
		}
		newIdx[entry.mut.ID] = len(kept)
		kept = append(kept, entry)
	}
	clear(e.outbox[len(kept):])
	e.outbox = kept
	e.outboxIdx = newIdx
	n := len(e.outbox)
	e.mu.Unlock()
	return n
}

func (e *Engine[T]) dirtyPutKeys() map[string]struct{} {
	e.mu.Lock()
	if len(e.outbox) == 0 {
		e.mu.Unlock()
		return nil
	}
	out := make(map[string]struct{}, len(e.outbox))
	for _, entry := range e.outbox {
		if entry.mut.Kind == OpPut {
			out[entry.mut.ID] = struct{}{}
		}
	}
	e.mu.Unlock()
	return out
}

func (e *Engine[T]) statusForError(err error) SyncStatus {
	if errors.Is(err, ErrOffline) {
		return StatusOffline
	}
	if e.isOffline != nil && e.isOffline(err) {
		return StatusOffline
	}
	return StatusError
}

func (e *Engine[T]) sortItems(items []T) {
	if len(items) <= 1 {
		return
	}
	if e.less != nil {
		sort.SliceStable(items, func(i, j int) bool {
			return e.less(items[i], items[j])
		})
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		return e.keyFn(items[i]) < e.keyFn(items[j])
	})
}

func (e *Engine[T]) upsertListItem(id string, item T) {
	if e.less == nil {
		if !e.list.UpdateKey(id, func(cur *T) { *cur = item }) {
			e.list.Append(item)
		}
		return
	}
	cur := e.list.PeekAll()
	replaced := false
	for i := range cur {
		if e.keyFn(cur[i]) == id {
			cur[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		cur = append(cur, item)
	}
	e.sortItems(cur)
	e.list.SetAll(cur)
}

func (e *Engine[T]) notifyPeers(msg string) {
	e.mu.Lock()
	closed := e.closed
	bus := e.bus
	e.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post([]byte(msg))
}

func (e *Engine[T]) onPeerMessage() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	// On js/wasm, BroadcastChannel onmessage executes inside a js.FuncOf
	// callback where blocking on an IndexedDB transaction channel would deadlock
	// the JS event loop, so coalesce reloads onto a goroutine.
	if runtime.GOOS == "js" {
		if e.reloadPending {
			e.mu.Unlock()
			return
		}
		e.reloadPending = true
		e.mu.Unlock()
		go func() {
			for {
				_ = e.Load(e.ctx)
				e.mu.Lock()
				if e.closed {
					e.reloadPending = false
					e.mu.Unlock()
					return
				}
				e.reloadPending = false
				e.mu.Unlock()
				return
			}
		}()
		return
	}
	e.mu.Unlock()

	// On native builds, in-memory IDB ReadTx is synchronous and lock-safe,
	// yielding deterministic cross-tab convergence without sleeps or races.
	_ = e.Load(e.ctx)
}
