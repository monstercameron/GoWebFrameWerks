package realtime

import (
	"bytes"
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultLeaderHeartbeat = 1 * time.Second
	defaultLeaderLeaseMult = 3
)

const (
	leaderMsgHeartbeat byte = 'H'
	leaderMsgResign    byte = 'R'
	leaderMsgClaim     byte = 'C'
	leaderMsgElect     byte = 'E'
)

// LeaderOptions configures a LeaderElection instance.
type LeaderOptions struct {
	// TabID uniquely identifies this tab for deterministic lexicographic tie-breaking
	// (lowest TabID wins). If empty, a unique monotonic ID is generated.
	TabID string
	// HeartbeatInterval controls how often the leader broadcasts heartbeats and how
	// often followers check for lease expiration. Defaults to 1s.
	HeartbeatInterval time.Duration
	// LeaseDuration is how long a leader remains valid without receiving a heartbeat
	// before followers trigger failover. Defaults to 3 * HeartbeatInterval.
	LeaseDuration time.Duration
	// Bus optionally injects an already-opened BroadcastBus instead of calling OpenChannel.
	Bus *BroadcastBus
	// OpenBus optionally overrides how the BroadcastBus is opened when Bus is nil.
	OpenBus BusOpener
	// Now optionally overrides the clock (defaults to time.Now) for deterministic tests.
	Now func() time.Time
}

// LeaderElection coordinates single-leader election across browser tabs sharing a
// BroadcastChannel, with deterministic lexicographic TabID tie-breaking, periodic
// heartbeats, lease-timeout failover, and immediate resignation on Close or Owner.Dispose.
type LeaderElection struct {
	tabID             string
	heartbeatInterval time.Duration
	leaseDuration     time.Duration
	nowFn             func() time.Time

	isLeader *rx.Signal[bool]
	leaderID *rx.Signal[string]

	mu             sync.Mutex
	bus            *BroadcastBus
	ownedBus       bool
	leader         string
	isLead         bool
	lastHeartbeat  time.Time
	onBecome       []func()
	onLose         []func()
	stateVer       uint64
	flushedVer     uint64
	flushing       bool
	notifiedIsLead bool
	electPending   bool
	stopAfter      func() bool
	doneCh         chan struct{}
	closed         bool
}

// NewLeaderElection starts a cross-tab leader election on channelName.
// If ctx carries an *rx.Owner, disposing the owner resigns leadership and stops
// the heartbeat goroutine cleanly.
func NewLeaderElection(ctx context.Context, channelName string, opts ...LeaderOptions) (*LeaderElection, error) {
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

	var opt LeaderOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	hb := opt.HeartbeatInterval
	if hb <= 0 {
		hb = defaultLeaderHeartbeat
	}
	lease := opt.LeaseDuration
	if lease <= 0 {
		lease = hb * defaultLeaderLeaseMult
	}
	if lease <= hb {
		lease = hb * 2
	}
	tabID := opt.TabID
	if tabID == "" {
		tabID = nextCollabID("tab-")
	}
	nowFn := opt.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	bus, ownedBus, err := openBus(ctx, channelName, opt.Bus, opt.OpenBus)
	if err != nil {
		return nil, err
	}

	e := &LeaderElection{
		tabID:             tabID,
		heartbeatInterval: hb,
		leaseDuration:     lease,
		nowFn:             nowFn,
		isLeader:          rx.New(false),
		leaderID:          rx.New(""),
		bus:               bus,
		ownedBus:          ownedBus,
		doneCh:            make(chan struct{}),
	}

	bus.OnMessage(e.handleRaw)

	if hasOwner && owner != nil {
		owner.OnCleanup(func() {
			_ = e.Close()
		})
	}
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, func() {
			_ = e.Close()
		})
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			stop()
			return e, nil
		}
		e.stopAfter = stop
		e.mu.Unlock()
	}

	// Announce presence and allow any existing lower-TabID leader to assert leadership
	// before committing initial leadership locally.
	_ = bus.Post(encodeLeaderFrame(leaderMsgHeartbeat, tabID, ""))

	e.mu.Lock()
	if !e.closed && e.leader == "" {
		e.leader = e.tabID
		e.isLead = true
		e.lastHeartbeat = e.nowFn()
		e.stateVer++
	}
	closed := e.closed
	e.mu.Unlock()

	e.flushState()

	if !closed {
		go e.runLoop()
	}

	return e, nil
}

// IsLeader returns a reactive signal indicating whether this tab is currently the leader.
func (e *LeaderElection) IsLeader() *rx.Signal[bool] {
	return e.isLeader
}

// LeaderID returns a reactive signal holding the current elected leader's TabID.
func (e *LeaderElection) LeaderID() *rx.Signal[string] {
	return e.leaderID
}

// TabID returns this tab's unique election identifier.
func (e *LeaderElection) TabID() string {
	return e.tabID
}

// OnBecomeLeader registers fn to be invoked whenever this tab transitions from
// follower to leader.
func (e *LeaderElection) OnBecomeLeader(fn func()) {
	if fn == nil {
		return
	}
	e.mu.Lock()
	if !e.closed {
		e.onBecome = append(e.onBecome, fn)
	}
	e.mu.Unlock()
}

// OnLoseLeader registers fn to be invoked whenever this tab transitions from
// leader to follower or resigns on Close.
func (e *LeaderElection) OnLoseLeader(fn func()) {
	if fn == nil {
		return
	}
	e.mu.Lock()
	if !e.closed {
		e.onLose = append(e.onLose, fn)
	}
	e.mu.Unlock()
}

// Close stops heartbeating, broadcasts a clean resignation if this tab is the
// leader so another tab takes over immediately, and releases resources.
// Close is safe to call multiple times.
func (e *LeaderElection) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	wasLeader := e.isLead
	if e.isLead || e.leader != "" {
		e.isLead = false
		e.leader = ""
		e.stateVer++
	}
	bus := e.bus
	ownedBus := e.ownedBus
	stop := e.stopAfter
	e.stopAfter = nil
	close(e.doneCh)
	e.mu.Unlock()

	if stop != nil {
		stop()
	}

	// Step down locally before broadcasting resignation to uphold single-leader exclusion.
	e.flushState()

	if wasLeader && bus != nil {
		_ = bus.Post(encodeLeaderFrame(leaderMsgResign, e.tabID, ""))
	}
	if bus != nil {
		if ownedBus {
			return bus.Close()
		}
		bus.OnMessage(nil)
	}
	return nil
}

func (e *LeaderElection) runLoop() {
	ticker := time.NewTicker(e.heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-e.doneCh:
			return
		case <-ticker.C:
			e.tick()
		}
	}
}

func (e *LeaderElection) tick() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	bus := e.bus
	if e.isLead {
		e.lastHeartbeat = e.nowFn()
		e.mu.Unlock()
		if bus != nil {
			_ = bus.Post(encodeLeaderFrame(leaderMsgHeartbeat, e.tabID, ""))
		}
		return
	}

	now := e.nowFn()
	if e.leader == "" || now.Sub(e.lastHeartbeat) >= e.leaseDuration {
		prev := e.leader
		e.leader = e.tabID
		e.isLead = true
		e.lastHeartbeat = now
		e.stateVer++
		e.mu.Unlock()

		e.flushState()
		if bus != nil {
			if prev != "" {
				_ = bus.Post(encodeLeaderFrame(leaderMsgClaim, e.tabID, prev))
			} else {
				_ = bus.Post(encodeLeaderFrame(leaderMsgHeartbeat, e.tabID, ""))
			}
		}
		return
	}
	e.mu.Unlock()
}

func (e *LeaderElection) handleRaw(raw []byte) {
	kind, senderID, prevID, ok := decodeLeaderFrame(raw)
	if !ok || senderID == "" || senderID == e.tabID {
		return
	}

	switch kind {
	case leaderMsgResign:
		e.handleResign(senderID)
	case leaderMsgHeartbeat:
		e.handleHeartbeatOrClaim(senderID, "", false)
	case leaderMsgClaim:
		e.handleHeartbeatOrClaim(senderID, prevID, false)
	case leaderMsgElect:
		e.handleHeartbeatOrClaim(senderID, prevID, true)
	}
}

func (e *LeaderElection) handleResign(senderID string) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	if e.leader != senderID {
		e.mu.Unlock()
		return
	}
	e.leader = ""
	e.isLead = false
	e.electPending = true
	bus := e.bus
	e.mu.Unlock()

	if bus != nil {
		_ = bus.Post(encodeLeaderFrame(leaderMsgElect, e.tabID, senderID))
		// Defer claiming leadership until the current FIFO delivery wave completes
		// so higher-TabID tabs see lower-TabID Elect frames first and avoid spurious flips.
		bus.afterDrain(e.finishResignElection)
		return
	}
	e.finishResignElection()
}

func (e *LeaderElection) finishResignElection() {
	e.mu.Lock()
	e.electPending = false
	if e.closed || e.leader != "" {
		e.mu.Unlock()
		return
	}
	e.leader = e.tabID
	e.isLead = true
	e.lastHeartbeat = e.nowFn()
	e.stateVer++
	bus := e.bus
	e.mu.Unlock()

	e.flushState()
	if bus != nil {
		_ = bus.Post(encodeLeaderFrame(leaderMsgHeartbeat, e.tabID, ""))
	}
}

func (e *LeaderElection) handleHeartbeatOrClaim(senderID, prevLeader string, fromResign bool) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}

	now := e.nowFn()
	bus := e.bus
	leaseValid := e.leader != "" && e.leader != e.tabID && now.Sub(e.lastHeartbeat) < e.leaseDuration

	// Clear the superseded leader when the claim stems from a clean resignation,
	// when a lower-TabID peer is taking over, or when our lease has already expired.
	if prevLeader != "" && e.leader == prevLeader && (fromResign || senderID < e.tabID || !leaseValid) {
		e.leader = ""
		leaseValid = false
	}

	var reply []byte
	changed := false

	if senderID == e.leader {
		e.lastHeartbeat = now
	} else if senderID < e.tabID {
		if e.leader == "" || e.leader == e.tabID || !leaseValid || senderID < e.leader {
			e.leader = senderID
			e.isLead = false
			e.lastHeartbeat = now
			e.stateVer++
			changed = true
		}
	} else {
		// senderID > e.tabID: this tab outranks the sender.
		if e.isLead {
			reply = encodeLeaderFrame(leaderMsgHeartbeat, e.tabID, "")
		} else if !e.electPending && (e.leader == "" || !leaseValid) {
			prev := e.leader
			e.leader = e.tabID
			e.isLead = true
			e.lastHeartbeat = now
			e.stateVer++
			changed = true
			if prev != "" {
				reply = encodeLeaderFrame(leaderMsgClaim, e.tabID, prev)
			} else {
				reply = encodeLeaderFrame(leaderMsgHeartbeat, e.tabID, "")
			}
		}
	}
	e.mu.Unlock()

	if changed {
		e.flushState()
	}
	if reply != nil && bus != nil {
		_ = bus.Post(reply)
	}
}

func (e *LeaderElection) flushState() {
	for {
		e.mu.Lock()
		if e.flushing || e.flushedVer == e.stateVer {
			e.mu.Unlock()
			return
		}
		e.flushing = true
		wantLeader := e.leader
		wantIsLead := e.isLead
		prevIsLead := e.notifiedIsLead
		e.notifiedIsLead = wantIsLead
		e.flushedVer = e.stateVer

		var becomeCbs []func()
		var loseCbs []func()
		if !prevIsLead && wantIsLead {
			becomeCbs = append([]func(){}, e.onBecome...)
		} else if prevIsLead && !wantIsLead {
			loseCbs = append([]func(){}, e.onLose...)
		}
		e.mu.Unlock()

		e.leaderID.Set(wantLeader)
		e.isLeader.Set(wantIsLead)

		for _, fn := range loseCbs {
			fn()
		}
		for _, fn := range becomeCbs {
			fn()
		}

		e.mu.Lock()
		e.flushing = false
		done := e.flushedVer == e.stateVer
		e.mu.Unlock()
		if done {
			return
		}
	}
}

// Wire framing: "L1|<K>|<len>:<senderID>" or "L1|C|<len>:<senderID>|<len>:<prevID>"
var leaderFramePrefix = []byte("L1|")

func encodeLeaderFrame(kind byte, senderID, prevID string) []byte {
	n := len(leaderFramePrefix) + 2 + 12 + len(senderID)
	if prevID != "" {
		n += 1 + 12 + len(prevID)
	}
	buf := make([]byte, 0, n)
	buf = append(buf, leaderFramePrefix...)
	buf = append(buf, kind, '|')
	buf = strconv.AppendInt(buf, int64(len(senderID)), 10)
	buf = append(buf, ':')
	buf = append(buf, senderID...)
	if prevID != "" {
		buf = append(buf, '|')
		buf = strconv.AppendInt(buf, int64(len(prevID)), 10)
		buf = append(buf, ':')
		buf = append(buf, prevID...)
	}
	return buf
}

func decodeLeaderFrame(raw []byte) (kind byte, senderID, prevID string, ok bool) {
	if len(raw) < 6 || !bytes.HasPrefix(raw, leaderFramePrefix) || raw[4] != '|' {
		return 0, "", "", false
	}
	kind = raw[3]
	if kind != leaderMsgHeartbeat && kind != leaderMsgResign && kind != leaderMsgClaim && kind != leaderMsgElect {
		return 0, "", "", false
	}
	rest := raw[5:]
	sender, rem, parsed := cutLengthPrefixed(rest)
	if !parsed {
		return 0, "", "", false
	}
	senderID = string(sender)
	if len(rem) == 0 {
		return kind, senderID, "", true
	}
	if rem[0] != '|' {
		return 0, "", "", false
	}
	prev, tail, parsed := cutLengthPrefixed(rem[1:])
	if !parsed || len(tail) != 0 {
		return 0, "", "", false
	}
	return kind, senderID, string(prev), true
}

func cutLengthPrefixed(b []byte) (val, rest []byte, ok bool) {
	colon := bytes.IndexByte(b, ':')
	if colon <= 0 {
		return nil, nil, false
	}
	n, err := strconv.Atoi(string(b[:colon]))
	if err != nil || n < 0 {
		return nil, nil, false
	}
	start := colon + 1
	// Compare against remaining bytes before adding to start to prevent int overflow.
	if n > len(b)-start {
		return nil, nil, false
	}
	end := start + n
	return b[start:end], b[end:], true
}
