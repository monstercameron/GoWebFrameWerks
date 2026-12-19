package realtime

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	hasEpoch bool
	epoch    uint64
	lastSeq  uint64
}

type peerTombstone struct {
	hasEpoch bool
	epoch    uint64
	seq      uint64
	leftAt   time.Time
}

var presenceEpochCounter atomic.Uint64

// Presence tracks active remote peers sharing a BroadcastChannel with typed
// metadata T, reactive peer list and count signals, periodic heartbeats, TTL
// eviction, and clean leave broadcasts on Close or Owner.Dispose.
type Presence[T any] struct {
	peerID            string
	epoch             uint64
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
	seq        uint64
	state      T
	encoded    []byte
	peers      map[string]peerRecord[T]
	tombstones map[string]peerTombstone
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

	epoch := presenceEpochCounter.Add(1)
	p := &Presence[T]{
		peerID:            peerID,
		epoch:             epoch,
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
		seq:               1,
		state:             opts.InitialState,
		encoded:           initialCopy,
		peers:             make(map[string]peerRecord[T]),
		tombstones:        make(map[string]peerTombstone),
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
	_ = bus.Post(encodePresenceFrameSeq(presenceMsgJoin, peerID, epoch, 1, initialCopy))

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
	p.seq++
	seq := p.seq
	p.state = state
	p.encoded = cp
	p.lastBeat = p.nowFn()
	bus := p.bus
	p.mu.Unlock()

	return bus.Post(encodePresenceFrameSeq(presenceMsgUpdate, p.peerID, p.epoch, seq, cp))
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
	p.seq++
	leaveSeq := p.seq
	bus := p.bus
	ownedBus := p.ownedBus
	stop := p.stopAfter
	p.stopAfter = nil
	if len(p.peers) > 0 {
		clear(p.peers)
		p.snapshot = nil
		p.stateVer++
	}
	clear(p.tombstones)
	close(p.doneCh)
	p.mu.Unlock()

	if stop != nil {
		stop()
	}
	if bus != nil {
		_ = bus.Post(encodePresenceFrameSeq(presenceMsgLeave, p.peerID, p.epoch, leaveSeq, nil))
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
		p.seq++
		beatFrame = encodePresenceFrameSeq(presenceMsgUpdate, p.peerID, p.epoch, p.seq, p.encoded)
	}
	for id, rec := range p.peers {
		if now.Sub(rec.lastSeen) >= p.peerTTL {
			delete(p.peers, id)
			evicted = true
		}
	}
	for id, tomb := range p.tombstones {
		if now.Sub(tomb.leftAt) >= p.peerTTL {
			delete(p.tombstones, id)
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
	kind, senderID, epoch, seq, payload, hasSeq, ok := decodePresenceFrameSeq(raw)
	if !ok || senderID == "" || senderID == p.peerID {
		return
	}

	now := p.nowFn()

	if kind == presenceMsgLeave {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		prev, exists := p.peers[senderID]
		// Ignore a stale sequenced leave from an older epoch or earlier sequence.
		if hasSeq && exists && prev.hasEpoch {
			if prev.epoch != epoch {
				p.mu.Unlock()
				return
			}
		}
		tomb := peerTombstone{
			hasEpoch: hasSeq,
			epoch:    epoch,
			seq:      seq,
			leftAt:   now,
		}
		if !hasSeq && exists && prev.hasEpoch {
			// Legacy P1 leave terminates the peer's currently active P2 session epoch
			// so delayed pre-leave updates from that session cannot resurrect it.
			tomb.hasEpoch = true
			tomb.epoch = prev.epoch
			tomb.seq = prev.lastSeq
		}
		p.tombstones[senderID] = tomb
		if exists {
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

	// Reject delayed updates/joins belonging to a departed session tombstone so
	// out-of-order frames cannot resurrect a peer that already left.
	if tomb, hasTomb := p.tombstones[senderID]; hasTomb {
		if now.Sub(tomb.leftAt) >= p.peerTTL {
			delete(p.tombstones, senderID)
		} else if kind == presenceMsgUpdate {
			if !hasSeq || !tomb.hasEpoch || epoch == tomb.epoch {
				p.mu.Unlock()
				return
			}
			// A sequenced update from a distinct new epoch indicates a rejoined session.
			delete(p.tombstones, senderID)
		} else {
			// presenceMsgJoin: reject delayed join from the same departed epoch; allow genuine rejoin.
			if hasSeq && tomb.hasEpoch && epoch == tomb.epoch {
				p.mu.Unlock()
				return
			}
			delete(p.tombstones, senderID)
		}
	}

	prev, existed := p.peers[senderID]
	if existed && hasSeq && prev.hasEpoch && epoch == prev.epoch && seq <= prev.lastSeq {
		// Drop stale out-of-order update/join within the same active session.
		p.mu.Unlock()
		return
	}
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
		hasEpoch: hasSeq,
		epoch:    epoch,
		lastSeq:  seq,
	}
	if payloadChanged {
		p.rebuildSnapshotLocked()
		changed = true
	}
	if kind == presenceMsgJoin {
		p.seq++
		replyFrame = encodePresenceFrameSeq(presenceMsgUpdate, p.peerID, p.epoch, p.seq, p.encoded)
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

// Wire framing:
//   - Legacy v1: "P1|<K>|<idLen>:<id><payload>" (accepted for backwards compatibility)
//   - Sequenced v2: "P2|<K>|<epoch>:<seq>|<idLen>:<id><payload>" (emitted by Presence)
var (
	presenceFramePrefix   = []byte("P1|")
	presenceFrameV2Prefix = []byte("P2|")
)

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

func encodePresenceFrameSeq(kind byte, peerID string, epoch, seq uint64, payload []byte) []byte {
	buf := make([]byte, 0, len(presenceFrameV2Prefix)+2+42+12+len(peerID)+len(payload))
	buf = append(buf, presenceFrameV2Prefix...)
	buf = append(buf, kind, '|')
	buf = strconv.AppendUint(buf, epoch, 10)
	buf = append(buf, ':')
	buf = strconv.AppendUint(buf, seq, 10)
	buf = append(buf, '|')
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

func decodePresenceFrameSeq(raw []byte) (kind byte, peerID string, epoch, seq uint64, payload []byte, hasSeq bool, ok bool) {
	if bytes.HasPrefix(raw, presenceFramePrefix) {
		k, id, pl, parsed := decodePresenceFrame(raw)
		return k, id, 0, 0, pl, false, parsed
	}
	if len(raw) < 9 || !bytes.HasPrefix(raw, presenceFrameV2Prefix) || raw[4] != '|' {
		return 0, "", 0, 0, nil, false, false
	}
	kind = raw[3]
	if kind != presenceMsgJoin && kind != presenceMsgUpdate && kind != presenceMsgLeave {
		return 0, "", 0, 0, nil, false, false
	}
	rest := raw[5:]
	pipe := bytes.IndexByte(rest, '|')
	if pipe <= 0 {
		return 0, "", 0, 0, nil, false, false
	}
	meta := rest[:pipe]
	colon := bytes.IndexByte(meta, ':')
	if colon <= 0 || colon >= len(meta)-1 {
		return 0, "", 0, 0, nil, false, false
	}
	ep, err := strconv.ParseUint(string(meta[:colon]), 10, 64)
	if err != nil {
		return 0, "", 0, 0, nil, false, false
	}
	sq, err := strconv.ParseUint(string(meta[colon+1:]), 10, 64)
	if err != nil {
		return 0, "", 0, 0, nil, false, false
	}
	idBytes, tail, parsed := cutLengthPrefixed(rest[pipe+1:])
	if !parsed {
		return 0, "", 0, 0, nil, false, false
	}
	return kind, string(idBytes), ep, sq, tail, true, true
}
