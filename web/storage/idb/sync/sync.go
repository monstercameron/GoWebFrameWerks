// Package idbsync provides a local-first synchronization engine over IndexedDB
// (*idb.DB), combining instant offline local reads/writes, a reactive sorted
// *rx.KeyedList[string, T], an outbox queue for deferred push synchronization,
// pluggable conflict resolution (including LastWriteWins), and automatic
// multi-tab fanout via BroadcastChannel.
package idbsync

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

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
	// MetaStore optionally names an IndexedDB object store used to durably
	// persist pending outbox mutations and the pull cursor across page reloads.
	// When non-empty, Put/Delete write outbox entries in the same IndexedDB
	// WriteTx as the record mutation, SyncNow removes pushed outbox entries and
	// persists the cursor atomically, and Load restores both cursor and outbox.
	MetaStore string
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
	metaStore  string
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

	syncMu        sync.Mutex
	mu            sync.Mutex
	seq           uint64
	cursor        int64
	outbox        []outboxEntry[T]
	outboxIdx     map[string]int
	reloadRunning bool
	reloadDirty   bool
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
		metaStore:  opts.MetaStore,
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
	var pushedDeletes map[string]struct{}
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
		if e.metaStore != "" {
			if err := e.deletePersistedOutbox(ctx, snapEntries); err != nil {
				e.errSig.Set(err)
				e.statusSig.Set(StatusError)
				return err
			}
		}
		pushedDeletes = pushedDeleteIDs(snapEntries)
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

		nextCursor := since
		if serverCursor > nextCursor {
			nextCursor = serverCursor
		}

		merged, err := e.applyRemoteDeltaWithCursor(ctx, remoteItems, deletedIDs, since, nextCursor, pushedDeletes)
		if err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(StatusError)
			return err
		}

		e.mu.Lock()
		if nextCursor > e.cursor {
			e.cursor = nextCursor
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

type outboxReconcile[T any] struct {
	id        string
	seq       uint64
	drop      bool
	resolved  T
	updatedAt int64
}

func pushedDeleteIDs[T any](entries []outboxEntry[T]) map[string]struct{} {
	var ids map[string]struct{}
	for _, entry := range entries {
		if entry.mut.Kind == OpDelete && entry.mut.ID != "" {
			if ids == nil {
				ids = make(map[string]struct{})
			}
			ids[entry.mut.ID] = struct{}{}
		}
	}
	return ids
}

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

func (e *Engine[T]) recordMutation(m Mutation[T]) int {
	return e.recordMutationSeq(e.nextSeq(), m)
}

func (e *Engine[T]) nextSeq() uint64 {
	e.mu.Lock()
	e.seq++
	s := e.seq
	e.mu.Unlock()
	return s
}

func (e *Engine[T]) recordMutationSeq(seq uint64, m Mutation[T]) int {
	e.mu.Lock()
	entry := outboxEntry[T]{seq: seq, mut: m}
	if idx, exists := e.outboxIdx[m.ID]; exists {
		if seq >= e.outbox[idx].seq {
			e.outbox[idx] = entry
		}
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

func (e *Engine[T]) reconcileOutbox(reconciles []outboxReconcile[T]) int {
	byID := make(map[string]outboxReconcile[T], len(reconciles))
	for _, rec := range reconciles {
		byID[rec.id] = rec
	}

	e.mu.Lock()
	kept := e.outbox[:0]
	newIdx := make(map[string]int, len(e.outbox))
	for _, entry := range e.outbox {
		if rec, ok := byID[entry.mut.ID]; ok && entry.seq == rec.seq {
			if rec.drop {
				continue
			}
			entry.mut.Value = rec.resolved
			entry.mut.UpdatedAt = rec.updatedAt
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

func (e *Engine[T]) dirtyOutboxKeys() (puts map[string]uint64, deletes map[string]uint64) {
	e.mu.Lock()
	if len(e.outbox) == 0 {
		e.mu.Unlock()
		return nil, nil
	}
	puts = make(map[string]uint64, len(e.outbox))
	deletes = make(map[string]uint64)
	for _, entry := range e.outbox {
		if entry.mut.Kind == OpPut {
			puts[entry.mut.ID] = entry.seq
		} else if entry.mut.Kind == OpDelete {
			deletes[entry.mut.ID] = entry.seq
		}
	}
	e.mu.Unlock()
	return puts, deletes
}

func (e *Engine[T]) itemsEqual(a, b T) bool {
	if e.eq != nil {
		return e.eq(a, b)
	}
	ea, errA := e.encodeItem(a)
	eb, errB := e.encodeItem(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ea, eb)
	}
	return false
}

func (e *Engine[T]) dataAndMetaStores() []string {
	if e.metaStore == "" || e.metaStore == e.store {
		return []string{e.store}
	}
	return []string{e.store, e.metaStore}
}

func (e *Engine[T]) metaPrefix() string {
	return "__fw_sync_meta__:" + strconv.Itoa(len(e.store)) + ":" + e.store + ":"
}

func (e *Engine[T]) cursorKey() string {
	return e.metaPrefix() + "cursor"
}

func (e *Engine[T]) outboxPrefix() string {
	return e.metaPrefix() + "outbox:"
}

func (e *Engine[T]) outboxKey(id string) string {
	return e.outboxPrefix() + id
}

const (
	outboxEntryVersion byte = 1
	outboxHeaderSize        = 1 + 1 + 8 + 8 + 4
)

func (e *Engine[T]) encodeOutboxEntry(entry outboxEntry[T]) ([]byte, error) {
	var valBytes []byte
	if entry.mut.Kind == OpPut {
		var err error
		valBytes, err = e.encodeItem(entry.mut.Value)
		if err != nil {
			return nil, err
		}
	}
	idLen := len(entry.mut.ID)
	buf := make([]byte, outboxHeaderSize+idLen+len(valBytes))
	buf[0] = outboxEntryVersion
	buf[1] = byte(entry.mut.Kind)
	putBEUint64(buf[2:10], entry.seq)
	putBEUint64(buf[10:18], uint64(entry.mut.UpdatedAt))
	putBEUint32(buf[18:22], uint32(idLen))
	copy(buf[22:22+idLen], entry.mut.ID)
	copy(buf[22+idLen:], valBytes)
	return buf, nil
}

func (e *Engine[T]) decodeOutboxEntry(raw []byte) (outboxEntry[T], error) {
	var zero outboxEntry[T]
	if len(raw) < outboxHeaderSize || raw[0] != outboxEntryVersion {
		return zero, errors.New("idb/sync: corrupt outbox entry")
	}
	kind := OpKind(raw[1])
	if kind != OpPut && kind != OpDelete {
		return zero, errors.New("idb/sync: corrupt outbox op kind")
	}
	seq := getBEUint64(raw[2:10])
	updatedAt := int64(getBEUint64(raw[10:18]))
	idLen := int(getBEUint32(raw[18:22]))
	// Guard against int overflow on 32-bit targets and untrusted header lengths.
	if idLen < 0 || idLen > len(raw)-outboxHeaderSize {
		return zero, errors.New("idb/sync: truncated outbox entry")
	}
	id := string(raw[22 : 22+idLen])
	var val T
	if kind == OpPut {
		var err error
		val, err = e.decodeItem(raw[22+idLen:])
		if err != nil {
			return zero, err
		}
	}
	return outboxEntry[T]{
		seq: seq,
		mut: Mutation[T]{
			Kind:      kind,
			ID:        id,
			Value:     val,
			UpdatedAt: updatedAt,
		},
	}, nil
}

func decodeOutboxSeq(raw []byte) (uint64, bool) {
	if len(raw) < outboxHeaderSize || raw[0] != outboxEntryVersion {
		return 0, false
	}
	return getBEUint64(raw[2:10]), true
}

func putBEUint64(b []byte, v uint64) {
	_ = b[7]
	b[0] = byte(v >> 56)
	b[1] = byte(v >> 48)
	b[2] = byte(v >> 40)
	b[3] = byte(v >> 32)
	b[4] = byte(v >> 24)
	b[5] = byte(v >> 16)
	b[6] = byte(v >> 8)
	b[7] = byte(v)
}

func getBEUint64(b []byte) uint64 {
	_ = b[7]
	return uint64(b[7]) | uint64(b[6])<<8 | uint64(b[5])<<16 | uint64(b[4])<<24 |
		uint64(b[3])<<32 | uint64(b[2])<<40 | uint64(b[1])<<48 | uint64(b[0])<<56
}

func putBEUint32(b []byte, v uint32) {
	_ = b[3]
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

func getBEUint32(b []byte) uint32 {
	_ = b[3]
	return uint32(b[3]) | uint32(b[2])<<8 | uint32(b[1])<<16 | uint32(b[0])<<24
}

func (e *Engine[T]) deletePersistedOutbox(ctx context.Context, pushed []outboxEntry[T]) error {
	pushedByKey := make(map[string]uint64, len(pushed))
	for _, entry := range pushed {
		pushedByKey[e.outboxKey(entry.mut.ID)] = entry.seq
	}
	return e.db.WriteTx(ctx, []string{e.metaStore}, func(tx *idb.Tx) error {
		kf := idb.AllKeys(tx, e.metaStore)
		idb.Then(tx, kf, func(keys []string) error {
			for _, k := range keys {
				pushedSeq, ok := pushedByKey[k]
				if !ok {
					continue
				}
				key := k
				maxSeq := pushedSeq
				gf := idb.TxGet[[]byte](tx, e.metaStore, key)
				idb.Then(tx, gf, func(raw []byte) error {
					if storedSeq, valid := decodeOutboxSeq(raw); !valid || storedSeq <= maxSeq {
						df := idb.TxDelete(tx, e.metaStore, key)
						idb.Then(tx, df, func(_ struct{}) error { return nil })
					}
					return nil
				})
			}
			return nil
		})
		return nil
	})
}

func (e *Engine[T]) encodeItem(v T) ([]byte, error) {
	if len(e.codecs) > 0 && e.codecs[0] != nil {
		return e.codecs[0].Encode(v)
	}
	switch x := any(v).(type) {
	case []byte:
		cp := make([]byte, len(x))
		copy(cp, x)
		return cp, nil
	case string:
		return []byte(x), nil
	case int:
		return strconv.AppendInt(nil, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(nil, x, 10), nil
	case float64:
		return strconv.AppendFloat(nil, x, 'g', -1, 64), nil
	case bool:
		return strconv.AppendBool(nil, x), nil
	default:
		return nil, idb.ErrNoCodec
	}
}

func (e *Engine[T]) decodeItem(data []byte) (T, error) {
	var zero T
	if len(e.codecs) > 0 && e.codecs[0] != nil {
		return e.codecs[0].Decode(data)
	}
	switch any(zero).(type) {
	case []byte:
		cp := make([]byte, len(data))
		copy(cp, data)
		return any(cp).(T), nil
	case string:
		return any(string(data)).(T), nil
	case int:
		n, err := strconv.Atoi(string(data))
		if err != nil {
			return zero, err
		}
		return any(n).(T), nil
	case int64:
		n, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil {
			return zero, err
		}
		return any(n).(T), nil
	case float64:
		f, err := strconv.ParseFloat(string(data), 64)
		if err != nil {
			return zero, err
		}
		return any(f).(T), nil
	case bool:
		b, err := strconv.ParseBool(string(data))
		if err != nil {
			return zero, err
		}
		return any(b).(T), nil
	default:
		return zero, idb.ErrNoCodec
	}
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
		slices.SortStableFunc(items, func(a, b T) int {
			if e.less(a, b) {
				return -1
			}
			if e.less(b, a) {
				return 1
			}
			return 0
		})
		return
	}
	slices.SortStableFunc(items, func(a, b T) int {
		return cmp.Compare(e.keyFn(a), e.keyFn(b))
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
	e.reloadDirty = true
	if e.reloadRunning {
		e.mu.Unlock()
		return
	}
	e.reloadRunning = true
	e.mu.Unlock()

	drain := func() {
		for {
			e.mu.Lock()
			if e.closed || !e.reloadDirty {
				e.reloadRunning = false
				e.reloadDirty = false
				e.mu.Unlock()
				return
			}
			e.reloadDirty = false
			e.mu.Unlock()

			_ = e.Load(e.ctx)
		}
	}

	// On js/wasm, BroadcastChannel onmessage executes inside a js.FuncOf
	// callback where blocking on an IndexedDB transaction channel would deadlock
	// the JS event loop, so coalesce reloads onto a goroutine.
	if runtime.GOOS == "js" {
		go drain()
		return
	}

	// On native builds, in-memory IDB ReadTx is synchronous and lock-safe,
	// yielding deterministic cross-tab convergence while still draining any
	// peer notifications that arrive while a Load is in flight.
	drain()
}
