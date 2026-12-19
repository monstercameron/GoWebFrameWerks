package idbsync

import (
	"cmp"
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

// List returns the live reactive sorted KeyedList of records.
func (c *Collection[T]) List() *rx.KeyedList[string, T] {
	if c == nil {
		return nil
	}
	return c.engine.List()
}

// Status returns the current SyncStatus and subscribes t.
func (c *Collection[T]) Status(t *rx.Track) SyncStatus {
	if c == nil {
		return StatusIdle
	}
	return c.engine.Status(t)
}

// PendingCount returns the number of pending outbox mutations and subscribes t.
func (c *Collection[T]) PendingCount(t *rx.Track) int {
	if c == nil {
		return 0
	}
	return c.engine.PendingCount(t)
}

// IsLeader reports whether this tab leads the shared connection and subscribes
// t. When ShareConnection is false it is always true until Close.
func (c *Collection[T]) IsLeader(t *rx.Track) bool {
	if c == nil {
		return false
	}
	return c.isLeaderSig.Get(t)
}

// Err returns the last error and subscribes t.
func (c *Collection[T]) Err(t *rx.Track) error {
	if c == nil {
		return nil
	}
	return c.engine.Err(t)
}

// Presence returns the deterministically sorted list of active peer presence
// states across connected tabs and subscribes t.
func (c *Collection[T]) Presence(t *rx.Track) []PeerState {
	if c == nil {
		return nil
	}
	return c.presenceSig.Get(t)
}

// Cursor returns the last server cursor persisted from a Pull or ApplyDelta.
func (c *Collection[T]) Cursor() int64 {
	if c == nil {
		return 0
	}
	return c.engine.Cursor()
}

// PeerID returns this collection instance's peer identifier.
func (c *Collection[T]) PeerID() string {
	if c == nil {
		return ""
	}
	return c.peerID
}

// SetPresence publishes or updates peer presence state locally and broadcasts
// it to all sibling tabs on the BroadcastChannel. When peerID is empty, this
// collection's PeerID is used.
func (c *Collection[T]) SetPresence(peerID, activeKey, status string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if peerID == "" {
		peerID = c.peerID
	}
	nowMs := time.Now().UnixMilli()
	if prev, ok := c.peers[peerID]; ok && nowMs < prev.UpdatedAt {
		nowMs = prev.UpdatedAt
	}
	ps := PeerState{
		PeerID:    peerID,
		ActiveKey: activeKey,
		Status:    status,
		UpdatedAt: nowMs,
	}
	c.peers[peerID] = ps
	c.ownedPeers[peerID] = struct{}{}
	snap := c.sortedPeersLocked()
	c.mu.Unlock()

	c.presenceSig.Set(snap)
	c.postBus(encodeFields("P:set", ps.PeerID, ps.ActiveKey, ps.Status, strconv.FormatInt(ps.UpdatedAt, 10)))
}

// ClearPresence removes peerID from presence tracking and notifies sibling tabs.
func (c *Collection[T]) ClearPresence(peerID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if peerID == "" {
		peerID = c.peerID
	}
	delete(c.peers, peerID)
	delete(c.ownedPeers, peerID)
	snap := c.sortedPeersLocked()
	c.mu.Unlock()

	c.presenceSig.Set(snap)
	c.postBus(encodeFields("P:leave", peerID))
}

// Load reads all records from the local IndexedDB store immediately and
// updates List().
func (c *Collection[T]) Load(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	return c.engine.Load(ctx)
}

// Put writes item locally to IndexedDB immediately, updates List(), enqueues an
// OpPut mutation in the outbox, and broadcasts it to sibling tabs so the leader
// tab can push it to the remote server.
func (c *Collection[T]) Put(ctx context.Context, item T) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.Put(ctx, item); err != nil {
		return err
	}
	id := c.engine.keyFn(item)
	token := c.recordMutToken(id)
	c.postBus(encodeFields("M:put", id, token))
	return nil
}

// Delete removes id locally from IndexedDB immediately, removes it from List(),
// enqueues an OpDelete mutation in the outbox, and broadcasts it to sibling
// tabs so the leader tab can push it to the remote server.
func (c *Collection[T]) Delete(ctx context.Context, id string) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.Delete(ctx, id); err != nil {
		return err
	}
	token := c.recordMutToken(id)
	c.postBus(encodeFields("M:del", id, token))
	return nil
}

// SyncNow synchronizes local outbox mutations and pulls remote deltas.
// When ShareConnection is true and this tab is a follower, SyncNow forwards a
// sync request to the elected leader tab instead of calling Push or Pull
// directly, ensuring only one tab maintains server connections.
func (c *Collection[T]) SyncNow(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = c.ctx
	}
	if err := ctx.Err(); err != nil {
		c.engine.errSig.Set(err)
		c.engine.statusSig.Set(c.engine.statusForError(err))
		return err
	}

	if c.shareConnection && !c.isLeaderNow() {
		c.mu.Lock()
		c.lastSyncErr = nil
		c.mu.Unlock()
		c.postBus(encodeFields("S:req"))
		c.mu.Lock()
		err := c.lastSyncErr
		c.mu.Unlock()
		return err
	}

	return c.syncAsLeader(ctx)
}

func (c *Collection[T]) syncAsLeader(ctx context.Context) error {
	c.engine.syncMu.Lock()

	if err := c.engine.checkReady(); err != nil {
		c.engine.syncMu.Unlock()
		return err
	}

	c.engine.statusSig.Set(StatusSyncing)

	snapEntries := c.engine.snapshotOutbox()
	pushedPairs := make([]string, 0, len(snapEntries)*2)
	var pushedDeletes map[string]struct{}

	// Step 1: Push pending outbox mutations.
	if len(snapEntries) > 0 && c.engine.push != nil {
		muts := make([]Mutation[T], len(snapEntries))
		c.mu.Lock()
		for i, entry := range snapEntries {
			muts[i] = entry.mut
			pushedPairs = append(pushedPairs, entry.mut.ID, c.mutTokens[entry.mut.ID])
		}
		c.mu.Unlock()

		if err := c.engine.push(ctx, muts); err != nil {
			st := c.engine.statusForError(err)
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(st)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(st)), err.Error()))
			return err
		}

		pushedDeletes = pushedDeleteIDs(snapEntries)
		remaining := c.engine.clearPushed(snapEntries)
		c.clearMatchingMutTokens(pushedPairs)
		c.engine.pendingSig.Set(remaining)
	}

	// Step 2: Pull remote deltas and merge with local IndexedDB state.
	if c.engine.pull != nil {
		since := c.engine.Cursor()
		remoteItems, deletedIDs, serverCursor, err := c.engine.pull(ctx, since)
		if err != nil {
			st := c.engine.statusForError(err)
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(st)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(st)), err.Error()))
			return err
		}

		merged, err := c.engine.applyRemoteDeltaProtected(ctx, remoteItems, deletedIDs, pushedDeletes)
		if err != nil {
			c.engine.errSig.Set(err)
			c.engine.statusSig.Set(StatusError)
			c.engine.syncMu.Unlock()
			c.postBus(encodeFields("S:err", strconv.Itoa(int(StatusError)), err.Error()))
			return err
		}

		c.advanceCursor(serverCursor)
		c.engine.sortItems(merged)
		c.engine.list.SetAll(merged)
	}

	cursor := c.engine.Cursor()
	c.engine.errSig.Set(nil)
	c.engine.statusSig.Set(StatusIdle)
	c.engine.syncMu.Unlock()

	fields := make([]string, 0, 2+len(pushedPairs))
	fields = append(fields, "S:done", strconv.FormatInt(cursor, 10))
	fields = append(fields, pushedPairs...)
	c.postBus(encodeFields(fields...))
	return nil
}

// ApplyDelta merges a live remote Delta[T] atomically into IndexedDB using
// OnConflict, updates List() and the sync cursor, and broadcasts the update
// to all sibling tabs.
func (c *Collection[T]) ApplyDelta(ctx context.Context, delta Delta[T]) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.engine.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = c.ctx
	}
	if err := ctx.Err(); err != nil {
		c.engine.errSig.Set(err)
		return err
	}

	c.engine.syncMu.Lock()
	if err := c.engine.checkReady(); err != nil {
		c.engine.syncMu.Unlock()
		return err
	}

	merged, err := c.engine.applyRemoteDelta(ctx, delta.Upserts, delta.Deletes)
	if err != nil {
		c.engine.errSig.Set(err)
		c.engine.syncMu.Unlock()
		return err
	}

	c.advanceCursor(delta.Cursor)
	cursor := c.engine.Cursor()
	c.engine.sortItems(merged)
	c.engine.list.SetAll(merged)
	c.engine.errSig.Set(nil)
	c.engine.syncMu.Unlock()

	c.postBus(encodeFields("S:delta", strconv.FormatInt(cursor, 10)))
	return nil
}

// Close releases resources owned by Collection, resigns leadership if active,
// removes any presence entries announced by this tab, stops DeltaStream
// consumption, and closes the underlying Engine. Close is idempotent.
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
	wasLeader := c.isLeader
	c.isLeader = false
	stopAfter := c.stopAfter
	c.stopAfter = nil
	stopStream := c.stopStream
	c.stopStream = nil
	bus := c.bus
	ownBus := c.ownBus
	leaderBus := c.leaderBus
	ownLeaderBus := c.ownLeaderBus
	leavePeers := make([]string, 0, len(c.ownedPeers))
	for id := range c.ownedPeers {
		leavePeers = append(leavePeers, id)
	}
	c.ownedPeers = nil
	c.mu.Unlock()

	c.isLeaderSig.Set(false)

	if stopStream != nil {
		stopStream()
		c.streamWG.Wait()
	}
	if stopAfter != nil {
		stopAfter()
	}

	if bus != nil {
		for _, id := range leavePeers {
			_ = bus.Post(encodeFields("P:leave", id))
		}
	}
	if wasLeader && c.shareConnection && c.extLeader == nil && leaderBus != nil {
		_ = leaderBus.Post(encodeFields("L:resign", c.peerID))
	}

	c.engine.Close()

	if ownLeaderBus && leaderBus != nil && leaderBus != bus {
		_ = leaderBus.Close()
	}
	if ownBus && bus != nil {
		_ = bus.Close()
	}
}

func (c *Collection[T]) isLeaderNow() bool {
	c.mu.Lock()
	v := c.isLeader
	c.mu.Unlock()
	return v
}

func (c *Collection[T]) isClosed() bool {
	c.mu.Lock()
	v := c.closed
	c.mu.Unlock()
	return v
}

func (c *Collection[T]) setLeadership(leader bool, knownLeader string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	changed := c.isLeader != leader
	c.isLeader = leader
	if knownLeader != "" {
		c.knownLeader = knownLeader
	} else if leader {
		c.knownLeader = c.peerID
	}
	c.mu.Unlock()

	if changed {
		c.isLeaderSig.Set(leader)
	}
	if leader {
		c.ensureDeltaStream()
	} else {
		c.stopDeltaStream()
	}
}

func (c *Collection[T]) startLeaderElection() {
	c.postLeader(encodeFields("L:hello", c.peerID))

	c.mu.Lock()
	if c.closed || c.knownLeader != "" {
		c.mu.Unlock()
		return
	}
	c.isLeader = true
	c.knownLeader = c.peerID
	c.mu.Unlock()

	c.isLeaderSig.Set(true)
	c.ensureDeltaStream()
	c.postLeader(encodeFields("L:leader", c.peerID))
}

func (c *Collection[T]) ensureDeltaStream() {
	if c.deltaStream == nil {
		return
	}
	c.mu.Lock()
	if c.closed || !c.isLeader || c.stopStream != nil {
		c.mu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancel(c.ctx)
	c.stopStream = cancel
	ch := c.deltaStream
	c.streamWG.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.streamWG.Done()
		for {
			select {
			case <-streamCtx.Done():
				return
			case delta, ok := <-ch:
				if !ok {
					return
				}
				if streamCtx.Err() != nil {
					return
				}
				_ = c.ApplyDelta(streamCtx, delta)
			}
		}
	}()
}

func (c *Collection[T]) stopDeltaStream() {
	c.mu.Lock()
	stop := c.stopStream
	c.stopStream = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
		c.streamWG.Wait()
	}
}

func (c *Collection[T]) onBusMessage(data []byte) {
	if c.isClosed() {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) == 0 {
		return
	}

	switch fields[0] {
	case "L:hello", "L:leader", "L:resign":
		if c.shareConnection && c.extLeader == nil && c.leaderBus == c.bus {
			c.handleLeaderFields(fields)
		}
	case "M:put":
		if len(fields) >= 3 {
			c.handlePeerPut(fields[1], fields[2])
		}
	case "M:del":
		if len(fields) >= 3 {
			c.handlePeerDelete(fields[1], fields[2])
		}
	case "S:req":
		c.handleSyncRequest()
	case "S:done":
		if len(fields) >= 2 {
			c.handleSyncDone(fields[1], fields[2:])
		}
	case "S:err":
		if len(fields) >= 3 {
			c.handleSyncErr(fields[1], fields[2])
		}
	case "S:delta":
		if len(fields) >= 2 {
			c.handlePeerDelta(fields[1])
		}
	case "P:set":
		if len(fields) >= 5 {
			c.handlePresenceSet(fields[1], fields[2], fields[3], fields[4])
		}
	case "P:leave":
		if len(fields) >= 2 {
			c.handlePresenceLeave(fields[1])
		}
	case "P:req":
		c.handlePresenceReq()
	}
}

func (c *Collection[T]) onLeaderMessage(data []byte) {
	if c.isClosed() || !c.shareConnection || c.extLeader != nil {
		return
	}
	fields, ok := decodeFields(data)
	if !ok || len(fields) == 0 {
		return
	}
	c.handleLeaderFields(fields)
}

func (c *Collection[T]) handleLeaderFields(fields []string) {
	if len(fields) < 2 {
		return
	}
	otherID := fields[1]
	if otherID == "" || otherID == c.peerID {
		return
	}

	switch fields[0] {
	case "L:hello":
		if c.isLeaderNow() {
			c.postLeader(encodeFields("L:leader", c.peerID))
		}
	case "L:leader":
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		if c.isLeader {
			if otherID < c.peerID {
				// Tie-break: lower PeerID keeps leadership.
				c.isLeader = false
				c.knownLeader = otherID
				c.mu.Unlock()
				c.isLeaderSig.Set(false)
				c.stopDeltaStream()
				return
			}
			c.mu.Unlock()
			c.postLeader(encodeFields("L:leader", c.peerID))
			return
		}
		c.knownLeader = otherID
		c.mu.Unlock()
	case "L:resign":
		c.mu.Lock()
		if c.closed || c.isLeader {
			c.mu.Unlock()
			return
		}
		if c.knownLeader != "" && c.knownLeader != otherID {
			c.mu.Unlock()
			return
		}
		c.isLeader = true
		c.knownLeader = c.peerID
		c.mu.Unlock()

		c.isLeaderSig.Set(true)
		c.ensureDeltaStream()
		c.postLeader(encodeFields("L:leader", c.peerID))
	}
}

func (c *Collection[T]) handlePeerPut(id, token string) {
	if id == "" || c.isClosed() {
		return
	}
	apply := func() {
		if c.isClosed() {
			return
		}
		if item, found, err := idb.Get[T](c.ctx, c.engine.db, c.engine.store, id, c.engine.codecs...); err == nil && found {
			pending := c.engine.recordMutation(Mutation[T]{
				Kind:      OpPut,
				ID:        id,
				Value:     item,
				UpdatedAt: c.engine.updatedAt(item),
			})
			c.mu.Lock()
			c.mutTokens[id] = token
			c.mu.Unlock()
			c.engine.pendingSig.Set(pending)
		}
		_ = c.engine.Load(c.ctx)
	}

	if runtime.GOOS == "js" {
		go apply()
		return
	}
	apply()
}

func (c *Collection[T]) handlePeerDelete(id, token string) {
	if id == "" || c.isClosed() {
		return
	}
	pending := c.engine.recordMutation(Mutation[T]{
		Kind: OpDelete,
		ID:   id,
	})
	c.mu.Lock()
	c.mutTokens[id] = token
	c.mu.Unlock()
	c.engine.pendingSig.Set(pending)
	c.engine.list.RemoveKey(id)
}

func (c *Collection[T]) handleSyncRequest() {
	if !c.isLeaderNow() || c.isClosed() {
		return
	}
	if runtime.GOOS == "js" {
		c.mu.Lock()
		if c.syncReqPending {
			c.mu.Unlock()
			return
		}
		c.syncReqPending = true
		c.mu.Unlock()
		go func() {
			_ = c.syncAsLeader(c.ctx)
			c.mu.Lock()
			c.syncReqPending = false
			c.mu.Unlock()
		}()
		return
	}
	_ = c.syncAsLeader(c.ctx)
}

func (c *Collection[T]) handleSyncDone(cursorStr string, pushedPairs []string) {
	if c.isClosed() {
		return
	}
	if cur, err := strconv.ParseInt(cursorStr, 10, 64); err == nil {
		c.advanceCursor(cur)
	}
	if len(pushedPairs) >= 2 {
		c.clearFollowerPushed(pushedPairs)
	}
	c.mu.Lock()
	c.lastSyncErr = nil
	c.mu.Unlock()
	c.engine.errSig.Set(nil)
	c.engine.statusSig.Set(StatusIdle)
	c.reloadFromIDB()
}

func (c *Collection[T]) handleSyncErr(statusStr, errMsg string) {
	if c.isClosed() {
		return
	}
	st := StatusError
	if n, err := strconv.Atoi(statusStr); err == nil {
		st = SyncStatus(n)
	}
	var syncErr error
	if st == StatusOffline && errMsg == ErrOffline.Error() {
		syncErr = ErrOffline
	} else if errMsg != "" {
		syncErr = errors.New(errMsg)
	}
	c.mu.Lock()
	c.lastSyncErr = syncErr
	c.mu.Unlock()
	c.engine.errSig.Set(syncErr)
	c.engine.statusSig.Set(st)
}

func (c *Collection[T]) handlePeerDelta(cursorStr string) {
	if c.isClosed() {
		return
	}
	if cur, err := strconv.ParseInt(cursorStr, 10, 64); err == nil {
		c.advanceCursor(cur)
	}
	c.reloadFromIDB()
}

func (c *Collection[T]) handlePresenceSet(peerID, activeKey, status, updatedAtStr string) {
	if peerID == "" || c.isClosed() {
		return
	}
	updatedAt, _ := strconv.ParseInt(updatedAtStr, 10, 64)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if prev, ok := c.peers[peerID]; ok && updatedAt < prev.UpdatedAt {
		c.mu.Unlock()
		return
	}
	c.peers[peerID] = PeerState{
		PeerID:    peerID,
		ActiveKey: activeKey,
		Status:    status,
		UpdatedAt: updatedAt,
	}
	snap := c.sortedPeersLocked()
	c.mu.Unlock()
	c.presenceSig.Set(snap)
}

func (c *Collection[T]) handlePresenceLeave(peerID string) {
	if peerID == "" || c.isClosed() {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if _, exists := c.peers[peerID]; !exists {
		c.mu.Unlock()
		return
	}
	delete(c.peers, peerID)
	snap := c.sortedPeersLocked()
	c.mu.Unlock()
	c.presenceSig.Set(snap)
}

func (c *Collection[T]) handlePresenceReq() {
	c.mu.Lock()
	if c.closed || len(c.ownedPeers) == 0 {
		c.mu.Unlock()
		return
	}
	owned := make([]PeerState, 0, len(c.ownedPeers))
	for id := range c.ownedPeers {
		if ps, ok := c.peers[id]; ok {
			owned = append(owned, ps)
		}
	}
	c.mu.Unlock()

	for _, ps := range owned {
		c.postBus(encodeFields("P:set", ps.PeerID, ps.ActiveKey, ps.Status, strconv.FormatInt(ps.UpdatedAt, 10)))
	}
}

func (c *Collection[T]) reloadFromIDB() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if runtime.GOOS == "js" {
		if c.reloadPending {
			c.mu.Unlock()
			return
		}
		c.reloadPending = true
		c.mu.Unlock()
		go func() {
			_ = c.engine.Load(c.ctx)
			c.mu.Lock()
			c.reloadPending = false
			c.mu.Unlock()
		}()
		return
	}
	c.mu.Unlock()

	_ = c.engine.Load(c.ctx)
}

func (c *Collection[T]) recordMutToken(id string) string {
	c.mu.Lock()
	c.mutSeq++
	tok := c.peerID + "#" + strconv.FormatUint(c.mutSeq, 10)
	c.mutTokens[id] = tok
	c.mu.Unlock()
	return tok
}

func (c *Collection[T]) clearMatchingMutTokens(pairs []string) {
	c.mu.Lock()
	for i := 0; i+1 < len(pairs); i += 2 {
		id, tok := pairs[i], pairs[i+1]
		if c.mutTokens[id] == tok {
			delete(c.mutTokens, id)
		}
	}
	c.mu.Unlock()
}

func (c *Collection[T]) clearFollowerPushed(pairs []string) {
	pushed := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		pushed[pairs[i]] = pairs[i+1]
	}

	c.mu.Lock()
	c.engine.mu.Lock()
	kept := c.engine.outbox[:0]
	newIdx := make(map[string]int, len(c.engine.outbox))
	for _, entry := range c.engine.outbox {
		id := entry.mut.ID
		if tok, ok := pushed[id]; ok && c.mutTokens[id] == tok {
			delete(c.mutTokens, id)
			continue
		}
		newIdx[id] = len(kept)
		kept = append(kept, entry)
	}
	clear(c.engine.outbox[len(kept):])
	c.engine.outbox = kept
	c.engine.outboxIdx = newIdx
	remaining := len(c.engine.outbox)
	c.engine.mu.Unlock()
	c.mu.Unlock()

	c.engine.pendingSig.Set(remaining)
}

func (c *Collection[T]) advanceCursor(serverCursor int64) {
	c.engine.mu.Lock()
	if serverCursor > c.engine.cursor {
		c.engine.cursor = serverCursor
	}
	c.engine.mu.Unlock()
}

func (c *Collection[T]) sortedPeersLocked() []PeerState {
	if len(c.peers) == 0 {
		return nil
	}
	out := make([]PeerState, 0, len(c.peers))
	for _, ps := range c.peers {
		out = append(out, ps)
	}
	slices.SortFunc(out, func(a, b PeerState) int {
		return cmp.Compare(a.PeerID, b.PeerID)
	})
	return out
}

func (c *Collection[T]) postBus(data []byte) {
	c.mu.Lock()
	closed := c.closed
	bus := c.bus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(data)
}

func (c *Collection[T]) postLeader(data []byte) {
	c.mu.Lock()
	closed := c.closed
	bus := c.leaderBus
	c.mu.Unlock()
	if closed || bus == nil {
		return
	}
	_ = bus.Post(data)
}

func equalPeerStates(a, b []PeerState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// encodeFields packs arbitrary strings into length-prefixed frames without
// reflection, fmt, or encoding/json.
func encodeFields(fields ...string) []byte {
	total := 0
	for _, f := range fields {
		total += len(f) + 8
	}
	buf := make([]byte, 0, total)
	for _, f := range fields {
		buf = strconv.AppendInt(buf, int64(len(f)), 10)
		buf = append(buf, ':')
		buf = append(buf, f...)
	}
	return buf
}

// decodeFields unpacks length-prefixed frames encoded by encodeFields.
func decodeFields(data []byte) ([]string, bool) {
	if len(data) == 0 {
		return nil, false
	}
	var out []string
	pos := 0
	for pos < len(data) {
		colon := -1
		for i := pos; i < len(data); i++ {
			if data[i] == ':' {
				colon = i
				break
			}
		}
		if colon <= pos {
			return nil, false
		}
		n, err := strconv.Atoi(string(data[pos:colon]))
		if err != nil || n < 0 {
			return nil, false
		}
		start := colon + 1
		// Compare against remaining bytes before adding to start to prevent int overflow.
		if n > len(data)-start {
			return nil, false
		}
		end := start + n
		out = append(out, string(data[start:end]))
		pos = end
	}
	return out, true
}
