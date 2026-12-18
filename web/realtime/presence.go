package realtime

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultPresenceHeartbeat = 2 * time.Second
	defaultPresenceTTLMult   = 3
)

const (
	presenceMsgJoin   byte = 'J'
	presenceMsgUpdate byte = 'U'
	presenceMsgLeave  byte = 'L'
)

// Peer represents a single active remote peer tracked by Presence[T].
type Peer[T any] struct {
	ID       string
	State    T
	LastSeen time.Time
}

// PresenceOptions configures a Presence[T] tracker.
type PresenceOptions[T any] struct {
	// PeerID uniquely identifies this local peer/tab. If empty, a unique ID is generated.
	PeerID string
	// InitialState is the initial presence metadata broadcast when joining.
	InitialState T
	// HeartbeatInterval controls how frequently this peer rebroadcasts its state.
	// Defaults to 2s.
	HeartbeatInterval time.Duration
	// PeerTTL is how long a remote peer stays active without receiving a heartbeat
	// before automatic eviction. Defaults to 3 * HeartbeatInterval.
	PeerTTL time.Duration
	// Encode serializes T to bytes (zero-reflection). Required unless Codec is provided.
	Encode func(T) ([]byte, error)
	// Decode deserializes T from bytes (zero-reflection). Required unless Codec is provided.
	Decode func([]byte) (T, error)
	// Codec optionally supplies an rx.TypedCodec[T] instead of Encode/Decode functions.
	Codec rx.TypedCodec[T]
	// OnError optionally receives decode errors from malformed incoming presence frames.
	OnError func(error)
	// Bus optionally injects an already-opened BroadcastBus instead of calling OpenChannel.
	Bus *BroadcastBus
	// OpenBus optionally overrides how the BroadcastBus is opened when Bus is nil.
	OpenBus BusOpener
	// Now optionally overrides the clock (defaults to time.Now) for deterministic tests.
	Now func() time.Time
}

type peerRecord[T any] struct {
	id       string
	state    T
	raw      []byte
	lastSeen time.Time
}

// Presence tracks active remote peers sharing a BroadcastChannel with typed
// metadata T, reactive peer list and count signals, periodic heartbeats, TTL
// eviction, and clean leave broadcasts on Close or Owner.Dispose.
type Presence[T any] struct {
	peerID            string
	heartbeatInterval time.Duration
	peerTTL           time.Duration
	encode            func(T) ([]byte, error)
	decode            func([]byte) (T, error)
	onErr             func(error)
	nowFn             func() time.Time

	peersSig *rx.Signal[[]Peer[T]]
	countSig *rx.Signal[int]

	mu         sync.Mutex
	bus        *BroadcastBus
	ownedBus   bool
	state      T
	encoded    []byte
	peers      map[string]peerRecord[T]
	snapshot   []Peer[T]
	stateVer   uint64
	flushedVer uint64
	flushing   bool
	lastBeat   time.Time
	stopAfter  func() bool
	doneCh     chan struct{}
	closed     bool
}

// NewPresence creates a collaborative Presence[T] tracker on channelName.
// If ctx carries an *rx.Owner, disposing the owner broadcasts a clean leave
// message and stops background heartbeats automatically.
func NewPresence[T any](ctx context.Context, channelName string, opts PresenceOptions[T]) (*Presence[T], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil && owner.Disposed() {
		return nil, ErrClosed
	}

	enc := opts.Encode
	dec := opts.Decode
	if opts.Codec != nil {
		if enc == nil {
			enc = opts.Codec.Encode
		}
		if dec == nil {
			dec = opts.Codec.Decode
		}
	}
	if enc == nil || dec == nil {
		return nil, ErrInvalidCodec
	}

	initialRaw, err := enc(opts.InitialState)
	if err != nil {
		return nil, err
	}
	initialCopy := make([]byte, len(initialRaw))
	copy(initialCopy, initialRaw)

	hb := opts.HeartbeatInterval
	if hb <= 0 {
		hb = defaultPresenceHeartbeat
	}
	ttl := opts.PeerTTL
	if ttl <= 0 {
		ttl = hb * defaultPresenceTTLMult
	}
	peerID := opts.PeerID
	if peerID == "" {
		peerID = nextCollabID("peer-")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	bus, ownedBus, err := openBus(ctx, channelName, opts.Bus, opts.OpenBus)
	if err != nil {
		return nil, err
	}

	p := &Presence[T]{
		peerID:            peerID,
		heartbeatInterval: hb,
		peerTTL:           ttl,
		encode:            enc,
		decode:            dec,
		onErr:             opts.OnError,
		nowFn:             nowFn,
		peersSig:          rx.NewEqual[[]Peer[T]](nil, nil),
		countSig:          rx.New(0),
		bus:               bus,
		ownedBus:          ownedBus,
		state:             opts.InitialState,
		encoded:           initialCopy,
		peers:             make(map[string]peerRecord[T]),
		lastBeat:          nowFn(),
		doneCh:            make(chan struct{}),
	}

	bus.OnMessage(p.handleRaw)

	if hasOwner && owner != nil {
		owner.OnCleanup(func() {
			_ = p.Close()
		})
	}
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, func() {
			_ = p.Close()
		})
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			stop()
			return p, nil
		}
		p.stopAfter = stop
		p.mu.Unlock()
	}

	// Broadcast join frame so existing peers discover us and reply with their state.
	_ = bus.Post(encodePresenceFrame(presenceMsgJoin, peerID, initialCopy))

	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if !closed {
		go p.runLoop()
	}

	return p, nil
}

// PeerID returns this local peer's unique identifier.
func (p *Presence[T]) PeerID() string {
	return p.peerID
}

// State returns this local peer's current metadata state.
func (p *Presence[T]) State() T {
	p.mu.Lock()
	s := p.state
	p.mu.Unlock()
	return s
}

// SetState updates this local peer's presence metadata and immediately broadcasts
// it to all other peers on the channel.
func (p *Presence[T]) SetState(state T) error {
	p.mu.Lock()
	if p.closed || p.bus == nil {
		p.mu.Unlock()
		return ErrClosed
	}
	p.mu.Unlock()

	raw, err := p.encode(state)
	if err != nil {
		return err
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)

	p.mu.Lock()
	if p.closed || p.bus == nil {
		p.mu.Unlock()
		return ErrClosed
	}
	p.state = state
	p.encoded = cp
	p.lastBeat = p.nowFn()
	bus := p.bus
	p.mu.Unlock()

	return bus.Post(encodePresenceFrame(presenceMsgUpdate, p.peerID, cp))
}

// Peers returns a reactive signal containing the sorted snapshot of active remote peers.
func (p *Presence[T]) Peers() *rx.Signal[[]Peer[T]] {
	return p.peersSig
}

// Count returns the current number of active remote peers and subscribes t to count changes.
func (p *Presence[T]) Count(t *rx.Track) int {
	return p.countSig.Get(t)
}

// Close broadcasts a clean leave frame so remote peers evict this peer immediately,
// stops the heartbeat/eviction loop, and releases resources. Close is idempotent.
func (p *Presence[T]) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	bus := p.bus
	ownedBus := p.ownedBus
	stop := p.stopAfter
	p.stopAfter = nil
	if len(p.peers) > 0 {
		clear(p.peers)
		p.snapshot = nil
		p.stateVer++
	}
	close(p.doneCh)
	p.mu.Unlock()

	if stop != nil {
		stop()
	}
	if bus != nil {
		_ = bus.Post(encodePresenceFrame(presenceMsgLeave, p.peerID, nil))
		if ownedBus {
			_ = bus.Close()
		} else {
			bus.OnMessage(nil)
		}
	}
	p.flushState()
	return nil
}

func (p *Presence[T]) runLoop() {
	tickInterval := p.heartbeatInterval
	if halfTTL := p.peerTTL / 2; halfTTL > 0 && halfTTL < tickInterval {
		tickInterval = halfTTL
	}
	if tickInterval < time.Millisecond {
		tickInterval = time.Millisecond
	}

	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-p.doneCh:
			return
		case <-ticker.C:
			p.tick()
		}
	}
}

func (p *Presence[T]) tick() {
	now := p.nowFn()
	var (
		beatFrame []byte
		bus       *BroadcastBus
		evicted   bool
	)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	bus = p.bus
	if now.Sub(p.lastBeat) >= p.heartbeatInterval {
		p.lastBeat = now
		beatFrame = encodePresenceFrame(presenceMsgUpdate, p.peerID, p.encoded)
	}
	for id, rec := range p.peers {
		if now.Sub(rec.lastSeen) >= p.peerTTL {
			delete(p.peers, id)
			evicted = true
		}
	}
	if evicted {
		p.rebuildSnapshotLocked()
	}
	p.mu.Unlock()

	if evicted {
		p.flushState()
	}
	if beatFrame != nil && bus != nil {
		_ = bus.Post(beatFrame)
	}
}

func (p *Presence[T]) handleRaw(raw []byte) {
	kind, senderID, payload, ok := decodePresenceFrame(raw)
	if !ok || senderID == "" || senderID == p.peerID {
		return
	}

	if kind == presenceMsgLeave {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		if _, exists := p.peers[senderID]; exists {
			delete(p.peers, senderID)
			p.rebuildSnapshotLocked()
			p.mu.Unlock()
			p.flushState()
			return
		}
		p.mu.Unlock()
		return
	}

	state, err := p.decode(payload)
	if err != nil {
		if p.onErr != nil {
			p.onErr(err)
		}
		return
	}

	now := p.nowFn()
	var (
		changed    bool
		replyFrame []byte
		bus        *BroadcastBus
	)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	bus = p.bus

	prev, existed := p.peers[senderID]
	payloadChanged := !existed || !bytes.Equal(prev.raw, payload)
	payloadCopy := prev.raw
	if payloadChanged {
		payloadCopy = make([]byte, len(payload))
		copy(payloadCopy, payload)
	}
	p.peers[senderID] = peerRecord[T]{
		id:       senderID,
		state:    state,
		raw:      payloadCopy,
		lastSeen: now,
	}
	if payloadChanged {
		p.rebuildSnapshotLocked()
		changed = true
	}
	if kind == presenceMsgJoin {
		replyFrame = encodePresenceFrame(presenceMsgUpdate, p.peerID, p.encoded)
	}
	p.mu.Unlock()

	if changed {
		p.flushState()
	}
	if replyFrame != nil && bus != nil {
		_ = bus.Post(replyFrame)
	}
}

func (p *Presence[T]) rebuildSnapshotLocked() {
	if len(p.peers) == 0 {
		p.snapshot = nil
		p.stateVer++
		return
	}
	out := make([]Peer[T], 0, len(p.peers))
	for _, rec := range p.peers {
		out = append(out, Peer[T]{
			ID:       rec.id,
			State:    rec.state,
			LastSeen: rec.lastSeen,
		})
	}
	slices.SortFunc(out, func(a, b Peer[T]) int {
		return strings.Compare(a.ID, b.ID)
	})
	p.snapshot = out
	p.stateVer++
}

func (p *Presence[T]) flushState() {
	for {
		p.mu.Lock()
		if p.flushing || p.flushedVer == p.stateVer {
			p.mu.Unlock()
			return
		}
		p.flushing = true
		snap := p.snapshot
		p.flushedVer = p.stateVer
		p.mu.Unlock()

		p.peersSig.Set(snap)
		p.countSig.Set(len(snap))

		p.mu.Lock()
		p.flushing = false
		done := p.flushedVer == p.stateVer
		p.mu.Unlock()
		if done {
			return
		}
	}
}

// Wire framing: "P1|<K>|<idLen>:<id><payload>"
var presenceFramePrefix = []byte("P1|")

func encodePresenceFrame(kind byte, peerID string, payload []byte) []byte {
	buf := make([]byte, 0, len(presenceFramePrefix)+2+12+len(peerID)+len(payload))
	buf = append(buf, presenceFramePrefix...)
	buf = append(buf, kind, '|')
	buf = strconv.AppendInt(buf, int64(len(peerID)), 10)
	buf = append(buf, ':')
	buf = append(buf, peerID...)
	buf = append(buf, payload...)
	return buf
}

func decodePresenceFrame(raw []byte) (kind byte, peerID string, payload []byte, ok bool) {
	if len(raw) < 6 || !bytes.HasPrefix(raw, presenceFramePrefix) || raw[4] != '|' {
		return 0, "", nil, false
	}
	kind = raw[3]
	if kind != presenceMsgJoin && kind != presenceMsgUpdate && kind != presenceMsgLeave {
		return 0, "", nil, false
	}
	idBytes, rest, parsed := cutLengthPrefixed(raw[5:])
	if !parsed {
		return 0, "", nil, false
	}
	return kind, string(idBytes), rest, true
}
