// Package idbsync provides a local-first synchronization engine over IndexedDB
// (*idb.DB), combining instant offline local reads/writes, a reactive sorted
// *rx.KeyedList[string, T], an outbox queue for deferred push synchronization,
// pluggable conflict resolution (including LastWriteWins), and automatic
// multi-tab fanout via BroadcastChannel.
package idbsync

import (
	"context"
	"errors"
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
