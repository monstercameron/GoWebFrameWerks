package idbsync

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// Delta represents an incremental batch of remote upserts and deletions
// delivered by a live server stream (such as WebSocket or SSE) or applied
// directly via Collection.ApplyDelta.
type Delta[T any] struct {
	// Upserts contains remote records to insert or merge via OnConflict.
	Upserts []T
	// Deletes contains record IDs removed on the server.
	Deletes []string
	// Cursor optionally advances the collection's sync cursor when greater
	// than the current cursor.
	Cursor int64
}

// LeaderElection abstracts single-leader coordination across browser tabs.
// External implementations such as *realtime.LeaderElection satisfy this
// interface directly; when nil and CollectionOptions.ShareConnection is true,
// Collection runs built-in single-leader election over realtime.BroadcastBus.
type LeaderElection interface {
	// IsLeader reports whether this tab is the leader and subscribes t.
	IsLeader(t *rx.Track) bool
	Close()
}

// PeerState describes the live presence state of a peer or browser tab.
type PeerState struct {
	PeerID    string
	ActiveKey string
	Status    string
	UpdatedAt int64
}

// CollectionOptions configures a unified local-first sync Collection[T].
type CollectionOptions[T any] struct {
	// DB is the opened IndexedDB database storing local records.
	DB *idb.DB
	// Store is the IndexedDB object store name.
	Store string
	// Codec encodes and decodes items of type T without reflection.
	// Optional for built-in types ([]byte, string, int, int64, float64, bool).
	Codec idb.Codec[T]
	// Key extracts the unique string primary key for an item.
	Key func(T) string
	// UpdatedAt extracts a monotonic or timestamp version for an item.
	UpdatedAt func(T) int64
	// Less optionally defines the display sort order of List().
	Less func(a, b T) bool
	// Equal optionally compares two items for value equality in KeyedList and
	// conflict detection.
	Equal func(a, b T) bool
	// Channel optionally names a BroadcastChannel opened via realtime.OpenChannel
	// for cross-tab fanout, mutation forwarding, presence, and leader election.
	Channel string
	// LeaderChannel optionally names a dedicated BroadcastChannel for leader
	// election when ShareConnection is true. When empty, Channel (or Bus) is used.
	LeaderChannel string
	// Bus optionally supplies an already-opened *realtime.BroadcastBus (for
	// example via realtime.OpenChannelWithHub in isolated native tests). When
	// non-nil, Bus is used instead of opening Channel.
	Bus *realtime.BroadcastBus
	// LeaderBus optionally supplies a dedicated *realtime.BroadcastBus for
	// leader election when ShareConnection is true. When nil, Bus is shared.
	LeaderBus *realtime.BroadcastBus
	// ShareConnection enables single-leader server connection sharing across
	// tabs sharing a BroadcastChannel. When true, only the elected leader tab
	// invokes Push, Pull, and consumes DeltaStream; follower tabs forward
	// mutations and sync requests via local IndexedDB and BroadcastChannel.
	ShareConnection bool
	// Leader optionally supplies an external LeaderElection implementation.
	// When nil and ShareConnection is true, Collection uses its built-in
	// BroadcastBus leader election.
	Leader LeaderElection
	// PeerID optionally identifies this tab/client for leader election
	// tie-breaking and presence tracking. When empty, a unique monotonic ID
	// is generated automatically.
	PeerID string
	// Push sends pending local mutations to the remote backend.
	Push func(ctx context.Context, muts []Mutation[T]) error
	// Pull fetches remote changes since the last server cursor.
	Pull func(ctx context.Context, since int64) (items []T, deleted []string, serverCursor int64, err error)
	// DeltaStream optionally delivers live server deltas (for example from a
	// WebSocket or SSE stream). When ShareConnection is true, only the elected
	// leader consumes DeltaStream and fans applied updates out to sibling tabs.
	DeltaStream <-chan Delta[T]
	// OnConflict resolves conflicts between local and remote versions of the
	// same record. Supports LastWriteWins, LastWriteWinsHLC, FieldMerge, or any
	// custom ConflictResolver[T]. Defaults to LastWriteWins(UpdatedAt).
	OnConflict ConflictResolver[T]
	// IsOffline optionally classifies errors returned by Push or Pull as
	// offline/network errors.
	IsOffline func(error) bool
}

var peerSeq atomic.Uint64

func nextPeerID() string {
	n := peerSeq.Add(1)
	digits := strconv.FormatUint(n, 10)
	const width = 12
	if len(digits) < width {
		return "tab-" + strings.Repeat("0", width-len(digits)) + digits
	}
	return "tab-" + digits
}

// Collection is a unified local-first reactive data collection wrapping
// Engine[T] with optional single-leader multi-tab connection sharing,
// live DeltaStream / ApplyDelta ingestion, pluggable conflict resolution,
// and cross-tab peer presence tracking.
type Collection[T any] struct {
	ctx             context.Context
	engine          *Engine[T]
	shareConnection bool
	peerID          string
	deltaStream     <-chan Delta[T]

	bus          *realtime.BroadcastBus
	ownBus       bool
	leaderBus    *realtime.BroadcastBus
	ownLeaderBus bool
	extLeader    LeaderElection

	isLeaderSig *rx.Signal[bool]
	presenceSig *rx.Signal[[]PeerState]

	mu             sync.Mutex
	isLeader       bool
	knownLeader    string
	mutSeq         uint64
	mutTokens      map[string]string
	peers          map[string]PeerState
	ownedPeers     map[string]struct{}
	stopStream     context.CancelFunc
	streamWG       sync.WaitGroup
	reloadPending  bool
	syncReqPending bool
	lastSyncErr    error
	closed         bool
	stopAfter      func() bool
}

// NewCollection creates a unified local-first sync Collection[T] bound to ctx
// and any attached *rx.Owner. Owned BroadcastChannel resources and DeltaStream
// listeners are released automatically when ctx is canceled or the rx.Owner
// disposes.
func NewCollection[T any](ctx context.Context, opts CollectionOptions[T]) *Collection[T] {
	if ctx == nil {
		ctx = context.Background()
	}

	peerID := opts.PeerID
	if peerID == "" {
		peerID = nextPeerID()
	}

	// Pass nil Bus/Channel to the inner Engine so Collection owns the single
	// BroadcastBus OnMessage callback and multiplexes mutations, leader
	// election, sync coordination, deltas, and presence cleanly.
	eng := New(ctx, Options[T]{
		DB:         opts.DB,
		Store:      opts.Store,
		Codec:      opts.Codec,
		Key:        opts.Key,
		UpdatedAt:  opts.UpdatedAt,
		Less:       opts.Less,
		Equal:      opts.Equal,
		Push:       opts.Push,
		Pull:       opts.Pull,
		OnConflict: opts.OnConflict,
		IsOffline:  opts.IsOffline,
	})

	c := &Collection[T]{
		ctx:             ctx,
		engine:          eng,
		shareConnection: opts.ShareConnection,
		peerID:          peerID,
		deltaStream:     opts.DeltaStream,
		extLeader:       opts.Leader,
		isLeaderSig:     rx.New(!opts.ShareConnection),
		presenceSig:     rx.NewEqual[[]PeerState](nil, equalPeerStates),
		isLeader:        !opts.ShareConnection,
		mutTokens:       make(map[string]string),
		peers:           make(map[string]PeerState),
		ownedPeers:      make(map[string]struct{}),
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
			c.bus.OnMessage(func(data []byte) {
				c.onBusMessage(data)
			})
		}

		if opts.ShareConnection {
			if opts.Leader != nil {
				c.setLeadership(opts.Leader.IsLeader(rx.Untracked()), "")
				rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
					c.setLeadership(opts.Leader.IsLeader(tr), "")
				})
			} else {
				if opts.LeaderBus != nil && opts.LeaderBus != c.bus {
					c.leaderBus = opts.LeaderBus
					c.leaderBus.OnMessage(func(data []byte) {
						c.onLeaderMessage(data)
					})
				} else if opts.LeaderChannel != "" && opts.LeaderChannel != opts.Channel && opts.LeaderBus == nil {
					if lbus, err := realtime.OpenChannel(ctx, opts.LeaderChannel); err == nil {
						c.leaderBus = lbus
						c.ownLeaderBus = true
						c.leaderBus.OnMessage(func(data []byte) {
							c.onLeaderMessage(data)
						})
					}
				} else {
					c.leaderBus = c.bus
				}

				if c.leaderBus == nil {
					c.setLeadership(true, c.peerID)
				} else {
					c.startLeaderElection()
				}
			}
		} else {
			c.ensureDeltaStream()
		}

		if c.bus != nil {
			c.postBus(encodeFields("P:req"))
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
		c.isLeader = false
		c.isLeaderSig.Set(false)
	}

	return c
}
