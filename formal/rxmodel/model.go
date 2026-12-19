// Package rxmodel provides a pure, zero-dependency executable formal reference
// interpreter for GoWebFrameWerks's 2-phase push-pull reactivity engine (package rx),
// directly implementing the state machine specified in RxScheduler.tla and checking
// all formal safety invariants after every transition.
package rxmodel

import (
	"errors"
	"fmt"
)

// MaxFlushIterations matches rx's per-flush-generation cycle guard (FW-RX-CYCLE).
const MaxFlushIterations = 100

var (
	// ErrCycle is returned when a flush exceeds MaxFlushIterations for a computation (FW-RX-CYCLE).
	ErrCycle = errors.New("rxmodel: reactive cycle detected (FW-RX-CYCLE)")
	// ErrMemoWrite is returned if SetSignal is called during a memo evaluation (FW-RX-MEMO-WRITE).
	ErrMemoWrite = errors.New("rxmodel: signal write inside memo evaluation (FW-RX-MEMO-WRITE)")
	// ErrInvariant is wrapped when VerifyInvariants detects a formal safety violation.
	ErrInvariant = errors.New("rxmodel: formal invariant violated")
)

// Entity identifiers in the formal state machine.
type (
	SignalID int
	MemoID   int
	WatchID  int
	OwnerID  int
)

// InvalidWatchID is returned when WatchSync is called on a disposed owner.
const InvalidWatchID WatchID = -1

// CompState mirrors rx.compState (clean < check < dirty < disposed).
type CompState uint8

const (
	// StateClean means the computation value is up to date.
	StateClean CompState = iota
	// StateCheck means a source may have changed and the computation must verify before reuse.
	StateCheck
	// StateDirty means a source changed and the computation must re-run.
	StateDirty
	// StateDisposed means the owner was disposed and the computation will not run again.
	StateDisposed
)

// String returns the state name.
func (s CompState) String() string {
	switch s {
	case StateClean:
		return "clean"
	case StateCheck:
		return "check"
	case StateDirty:
		return "dirty"
	case StateDisposed:
		return "disposed"
	default:
		return fmt.Sprintf("CompState(%d)", s)
	}
}

// SourceKind distinguishes Signal and Memo dependency sources.
type SourceKind uint8

const (
	// SourceSignal is a dependency on a Signal.
	SourceSignal SourceKind = iota
	// SourceMemo is a dependency on a Memo.
	SourceMemo
)

// SourceRef uniquely identifies a reactive dependency source (Signal or Memo).
type SourceRef struct {
	Kind   SourceKind
	Signal SignalID
	Memo   MemoID
}

func signalRef(id SignalID) SourceRef { return SourceRef{Kind: SourceSignal, Signal: id} }
func memoRef(id MemoID) SourceRef     { return SourceRef{Kind: SourceMemo, Memo: id} }

// EventKind categorizes recorded transition steps in Trace.
type EventKind string

const (
	// EventSetSignal is the trace event for a signal write.
	EventSetSignal EventKind = "SetSignal"
	// EventBeginBatch is the trace event that opens a batch.
	EventBeginBatch EventKind = "BeginBatch"
	// EventEndBatch is the trace event that closes a batch.
	EventEndBatch EventKind = "EndBatch"
	// EventFlushStart is the trace event that starts a flush.
	EventFlushStart EventKind = "FlushStart"
	// EventFlushEnd is the trace event that ends a flush.
	EventFlushEnd EventKind = "FlushEnd"
	// EventInboxDrain is the trace event for draining the update inbox.
	EventInboxDrain EventKind = "InboxDrain"
	// EventMemoEval is the trace event for a Memo evaluation.
	EventMemoEval EventKind = "MemoEval"
	// EventMemoCutoff is the trace event for a Memo whose value did not change.
	EventMemoCutoff EventKind = "MemoCutoff"
	// EventWatchExec is the trace event for a watcher run.
	EventWatchExec EventKind = "WatchExec"
	// EventWatchCutoff is the trace event for a watcher skipped because nothing changed.
	EventWatchCutoff EventKind = "WatchCutoff"
	// EventCompCleanup is the trace event for a computation cleanup.
	EventCompCleanup EventKind = "CompCleanup"
	// EventOwnerCleanup is the trace event for an owner cleaning up its children.
	EventOwnerCleanup EventKind = "OwnerCleanup"
	// EventOwnerDispose is the trace event for an owner being disposed.
	EventOwnerDispose EventKind = "OwnerDispose"
	// EventCycle is the trace event for a detected dependency cycle.
	EventCycle EventKind = "Cycle"
)

// StepEvent captures one observable step in the formal state machine's execution trace.
type StepEvent struct {
	Kind          EventKind
	Wave          uint64
	WaveSegment   uint64
	Signal        SignalID
	Memo          MemoID
	Watch         WatchID
	Owner         OwnerID
	Depth         int
	CreationID    uint64
	Value         int
	PrevValue     int
	Label         string
	Initial       bool
	AliveAtExec   bool
	FromCheck     bool
	AnyDepChanged bool
	MemoChanged   bool
}

// Trace is the ordered log of state machine events.
type Trace []StepEvent

type cleanupHook struct {
	seq   uint64
	label string
	fn    func()
}

type depEdge struct {
	src     SourceRef
	seenVer uint64
	used    bool
}

type ownerNode struct {
	id       OwnerID
	parent   OwnerID // -1 for root
	depth    int
	disposed bool
	// children stored newest-first (matches rx Owner.firstChild prepend order)
	children []OwnerID
	// comps stored newest-first (matches rx Owner.compsHead prepend order)
	comps    []*compNode
	cleanups []cleanupHook
}

type signalNode struct {
	id   SignalID
	val  int
	ver  uint64
	subs []*compNode // appended in subscription order
}

type compNode struct {
	isMemo     bool
	memoID     MemoID
	watchID    WatchID
	owner      OwnerID
	ownerDepth int
	creationID uint64
	state      CompState
	inQueue    bool
	executing  bool
	disposed   bool

	// Memo fields
	val    int
	ver    uint64
	memoFn func(tr *TrackCtx) int
	subs   []*compNode

	// Watch fields
	watchFn func(tr *TrackCtx)

	// Dependency edges stored newest-prepended first (matches rx compNode.depsHead)
	deps []depEdge

	// Registered Track.OnCleanup hooks (executed LIFO)
	cleanups []cleanupHook

	// Per-flush cycle guard
	lastFlushGen uint64
	flushRuns    int

	// Tracking flag for self-write re-dirtying (for InvEarlyCutoff accuracy)
	selfInboxDirty bool
}

// TrackCtx is the dependency-tracking token passed to Memo and Watch closures.
type TrackCtx struct {
	m    *Model
	comp *compNode
}

// Owner returns the owning OwnerID of the currently executing computation.
func (tr *TrackCtx) Owner() OwnerID {
	if tr == nil || tr.comp == nil {
		return -1
	}
	return tr.comp.owner
}

// GetSignal reads a Signal's value and records a tracked dependency edge.
func (tr *TrackCtx) GetSignal(id SignalID) int {
	s := tr.m.signals[id]
	val := s.val
	ver := s.ver
	if tr != nil && tr.comp != nil && !tr.comp.disposed {
		tr.m.trackSource(tr.comp, signalRef(id), ver)
	}
	return val
}

// GetMemo reads a Memo's up-to-date value (lazily evaluating if dirty/check)
// and records a tracked dependency edge.
func (tr *TrackCtx) GetMemo(id MemoID) int {
	val, _ := tr.m.readMemo(id, tr)
	return val
}

// OnCleanup registers a cleanup hook to run in LIFO order before the next
// re-execution of this computation and upon its owner's disposal.
func (tr *TrackCtx) OnCleanup(label string, fn func()) {
	if tr == nil || tr.comp == nil {
		return
	}
	tr.m.cleanupSeq++
	tr.comp.cleanups = append(tr.comp.cleanups, cleanupHook{
		seq:   tr.m.cleanupSeq,
		label: label,
		fn:    fn,
	})
}

// Model is the executable formal state machine for gowebframewerks/rx.
type Model struct {
	owners  []*ownerNode
	signals []*signalNode
	memos   []*compNode
	watches []*compNode

	nextCID    uint64
	cleanupSeq uint64
	batchDepth int
	flushing   bool
	evaluating int
	memoEval   int
	flushGen   uint64
	waveSeg    uint64

	queue []*compNode // priority min-heap ordered by (ownerDepth ASC, creationID ASC)
	inbox []*compNode

	trace         Trace
	cycleDetected bool
	invariantErr  error
}

// NewModel creates a fresh Model initialized with a root Owner (OwnerID 0, depth 0).
func NewModel() *Model {
	m := &Model{}
	m.owners = append(m.owners, &ownerNode{
		id:     0,
		parent: -1,
		depth:  0,
	})
	return m
}

// RootOwner returns the root OwnerID (always 0).
func (m *Model) RootOwner() OwnerID { return 0 }

// NewChildOwner creates a synchronous child Owner under parent.
// If parent is already disposed, the new child is created already disposed.
func (m *Model) NewChildOwner(parent OwnerID) OwnerID {
	p := m.owners[parent]
	id := OwnerID(len(m.owners))
	child := &ownerNode{
		id:       id,
		parent:   parent,
		depth:    p.depth + 1,
		disposed: p.disposed,
	}
	m.owners = append(m.owners, child)
	if !p.disposed {
		// Prepend newest child first (matches rx.NewChildOwner firstChild list).
		p.children = append([]OwnerID{id}, p.children...)
	}
	return id
}

// OwnerDisposed reports whether owner o has been disposed.
func (m *Model) OwnerDisposed(o OwnerID) bool {
	return m.owners[o].disposed
}

// OwnerDepth returns the tree depth of owner o (0 for root).
func (m *Model) OwnerDepth(o OwnerID) int {
	return m.owners[o].depth
}

// OnOwnerCleanup registers a LIFO cleanup hook on owner o.
// If o is already disposed, the cleanup runs immediately (matching rx.Owner.OnCleanup).
func (m *Model) OnOwnerCleanup(o OwnerID, label string, fn func()) {
	on := m.owners[o]
	if on.disposed {
		m.record(StepEvent{
			Kind:  EventOwnerCleanup,
			Owner: o,
			Label: label,
		})
		if fn != nil {
			fn()
		}
		return
	}
	m.cleanupSeq++
	on.cleanups = append(on.cleanups, cleanupHook{
		seq:   m.cleanupSeq,
		label: label,
		fn:    fn,
	})
}

// NewSignal creates a new integer Signal with the given initial value.
func (m *Model) NewSignal(initial int) SignalID {
	id := SignalID(len(m.signals))
	m.signals = append(m.signals, &signalNode{
		id:  id,
		val: initial,
		ver: 0,
	})
	return id
}

// PeekSignal reads a Signal's value without dependency tracking.
func (m *Model) PeekSignal(id SignalID) int {
	return m.signals[id].val
}

// NewMemo creates a lazy derived Memo bound to owner o.
func (m *Model) NewMemo(o OwnerID, fn func(tr *TrackCtx) int) MemoID {
	on := m.owners[o]
	m.nextCID++
	id := MemoID(len(m.memos))
	c := &compNode{
		isMemo:     true,
		memoID:     id,
		watchID:    InvalidWatchID,
		owner:      o,
		ownerDepth: on.depth,
		creationID: m.nextCID,
		state:      StateDirty,
		memoFn:     fn,
	}
	m.memos = append(m.memos, c)
	if on.disposed {
		c.state = StateDisposed
		c.disposed = true
	} else {
		// Prepend newest comp first (matches rx Owner.compsHead).
		on.comps = append([]*compNode{c}, on.comps...)
	}
	return id
}

// PeekMemo returns the Memo's up-to-date value without tracking dependencies.
func (m *Model) PeekMemo(id MemoID) (int, error) {
	val, err := m.readMemo(id, nil)
	if err != nil {
		return val, err
	}
	if !m.flushing && m.evaluating == 0 {
		if invErr := m.VerifyInvariants(); invErr != nil {
			return val, invErr
		}
	}
	return val, nil
}

// WatchSync creates and immediately executes a synchronous reactive Watch bound to owner o.
func (m *Model) WatchSync(o OwnerID, fn func(tr *TrackCtx)) (WatchID, error) {
	on := m.owners[o]
	if on.disposed || fn == nil {
		return InvalidWatchID, nil
	}
	m.nextCID++
	id := WatchID(len(m.watches))
	c := &compNode{
		isMemo:     false,
		memoID:     -1,
		watchID:    id,
		owner:      o,
		ownerDepth: on.depth,
		creationID: m.nextCID,
		state:      StateClean,
		watchFn:    fn,
	}
	m.watches = append(m.watches, c)
	// Prepend newest comp first (matches rx Owner.compsHead).
	on.comps = append([]*compNode{c}, on.comps...)

	c.executing = true
	m.evaluating++
	m.executeWatch(c, true, false, false)
	m.evaluating--
	c.executing = false

	if c.state == StateDisposed {
		m.finishDisposeComp(c)
		if !m.flushing && m.evaluating == 0 {
			return id, m.VerifyInvariants()
		}
		return id, nil
	}
	if c.state != StateClean && !c.inQueue {
		c.inQueue = true
		m.heapPush(c)
	}
	if m.evaluating == 0 && m.batchDepth == 0 && !m.flushing && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return id, err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		if err := m.VerifyInvariants(); err != nil {
			return id, err
		}
	}
	return id, nil
}

// SetSignal updates a Signal's value. Equal values are a no-op (equality cutoff).
func (m *Model) SetSignal(id SignalID, next int) error {
	if m.memoEval > 0 {
		return ErrMemoWrite
	}
	s := m.signals[id]
	if s.val == next {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}
	prev := s.val
	s.val = next
	s.ver++
	m.record(StepEvent{
		Kind:      EventSetSignal,
		Wave:      m.flushGen,
		Signal:    id,
		PrevValue: prev,
		Value:     next,
	})

	subs := make([]*compNode, len(s.subs))
	copy(subs, s.subs)
	if len(subs) == 0 {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}

	if m.flushing || m.evaluating > 0 {
		for _, c := range subs {
			if c.executing {
				c.selfInboxDirty = true
			}
			m.inbox = append(m.inbox, c)
		}
		return nil
	}

	for _, c := range subs {
		m.markDirty(c, StateDirty)
	}
	if m.batchDepth == 0 {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

// BeginBatch increments batchDepth, deferring reactive flushes until outermost EndBatch.
func (m *Model) BeginBatch() {
	m.batchDepth++
	m.record(StepEvent{
		Kind:  EventBeginBatch,
		Wave:  m.flushGen,
		Depth: m.batchDepth,
	})
}

// EndBatch decrements batchDepth and triggers a single coalesced flush when depth hits 0.
func (m *Model) EndBatch() error {
	if m.batchDepth == 0 {
		return nil
	}
	m.batchDepth--
	m.record(StepEvent{
		Kind:  EventEndBatch,
		Wave:  m.flushGen,
		Depth: m.batchDepth,
	})
	if m.batchDepth == 0 && !m.flushing && m.evaluating == 0 && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

// Batch runs fn inside a BeginBatch/EndBatch pair.
func (m *Model) Batch(fn func()) error {
	if fn == nil {
		return nil
	}
	m.BeginBatch()
	fn()
	return m.EndBatch()
}

// Flush synchronously drains all pending reactive computations.
func (m *Model) Flush() error {
	if !m.flushing && m.evaluating == 0 && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return err
		}
	}
	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

type disposeItem struct {
	owner         OwnerID
	compsToFinish []*compNode
	cleanups      []cleanupHook
}

// DisposeOwner synchronously tears down owner o, all descendant owners,
// owned computations, and registered cleanups in exact post-order LIFO order.
func (m *Model) DisposeOwner(o OwnerID) error {
	on := m.owners[o]
	if on.disposed {
		if !m.flushing && m.evaluating == 0 {
			return m.VerifyInvariants()
		}
		return nil
	}

	// Unlink o from parent's children slice.
	if on.parent >= 0 {
		p := m.owners[on.parent]
		for i, cid := range p.children {
			if cid == o {
				p.children = append(p.children[:i], p.children[i+1:]...)
				break
			}
		}
	}

	// Phase 1: Collect subtree in post-order (children newest-first before parent),
	// marking every owner and computation disposed BEFORE running any cleanup.
	var items []disposeItem
	m.collectDispose(o, &items)

	// Phase 2: Run computation cleanups + unlink deps, then owner cleanups in LIFO order.
	for _, it := range items {
		m.record(StepEvent{
			Kind:  EventOwnerDispose,
			Wave:  m.flushGen,
			Owner: it.owner,
		})
		for _, c := range it.compsToFinish {
			m.finishDisposeComp(c)
		}
		m.runOwnerCleanups(it.owner, it.cleanups)
	}

	if !m.flushing && m.evaluating == 0 {
		return m.VerifyInvariants()
	}
	return nil
}

func (m *Model) collectDispose(o OwnerID, items *[]disposeItem) {
	on := m.owners[o]
	if on.disposed {
		return
	}
	on.disposed = true

	children := on.children
	on.children = nil
	for _, ch := range children {
		m.collectDispose(ch, items)
	}

	comps := on.comps
	on.comps = nil
	cleanups := on.cleanups
	on.cleanups = nil

	var toFinish []*compNode
	for _, c := range comps {
		if c.state == StateDisposed {
			continue
		}
		c.state = StateDisposed
		c.disposed = true
		if !c.executing {
			toFinish = append(toFinish, c)
		}
	}

	*items = append(*items, disposeItem{
		owner:         o,
		compsToFinish: toFinish,
		cleanups:      cleanups,
	})
}

func (m *Model) finishDisposeComp(c *compNode) {
	m.runCompCleanups(c)
	m.unlinkAllDeps(c)
	c.watchFn = nil
	c.memoFn = nil
}

func (m *Model) runCompCleanups(c *compNode) {
	if len(c.cleanups) == 0 {
		return
	}
	hooks := c.cleanups
	c.cleanups = nil
	var prevSeq uint64
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if prevSeq != 0 && h.seq >= prevSeq {
			m.setInvariantErr(fmt.Errorf("%w: Track.OnCleanup out of LIFO order (seq %d after %d)", ErrInvariant, h.seq, prevSeq))
		}
		prevSeq = h.seq
		m.record(StepEvent{
			Kind:  EventCompCleanup,
			Wave:  m.flushGen,
			Memo:  c.memoID,
			Watch: c.watchID,
			Owner: c.owner,
			Label: h.label,
			Depth: c.ownerDepth,
		})
		if h.fn != nil {
			h.fn()
		}
	}
}

func (m *Model) runOwnerCleanups(o OwnerID, hooks []cleanupHook) {
	var prevSeq uint64
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if prevSeq != 0 && h.seq >= prevSeq {
			m.setInvariantErr(fmt.Errorf("%w: Owner.OnCleanup out of LIFO order on owner %d (seq %d after %d)", ErrInvariant, o, h.seq, prevSeq))
		}
		prevSeq = h.seq
		m.record(StepEvent{
			Kind:  EventOwnerCleanup,
			Wave:  m.flushGen,
			Owner: o,
			Label: h.label,
		})
		if h.fn != nil {
			h.fn()
		}
	}
}

// --- Push / Pull Scheduler Internals ---

func (m *Model) markDirty(c *compNode, target CompState) {
	if c.state == StateDisposed || c.state >= target {
		return
	}
	c.state = target
	if c.isMemo {
		for _, sub := range c.subs {
			m.markDirty(sub, StateCheck)
		}
		return
	}
	if !c.inQueue {
		c.inQueue = true
		m.heapPush(c)
	}
}

func (m *Model) drainInbox() {
	if len(m.inbox) > 0 {
		m.waveSeg++
		m.record(StepEvent{
			Kind:        EventInboxDrain,
			Wave:        m.flushGen,
			WaveSegment: m.waveSeg,
		})
	}
	for len(m.inbox) > 0 {
		batch := m.inbox
		m.inbox = nil
		for _, c := range batch {
			m.markDirty(c, StateDirty)
		}
	}
}

func (m *Model) readMemo(id MemoID, tr *TrackCtx) (int, error) {
	c := m.memos[id]
	if len(m.inbox) > 0 {
		m.drainInbox()
	}
	if c.state != StateClean && c.state != StateDisposed && !c.executing {
		m.ensureMemoFresh(c)
	}
	if m.evaluating == 0 && m.batchDepth == 0 && !m.flushing && (len(m.queue) > 0 || len(m.inbox) > 0) {
		if err := m.flush(); err != nil {
			return c.val, err
		}
	}
	val := c.val
	ver := c.ver
	if tr != nil && tr.comp != nil && !tr.comp.disposed {
		// Glitch-freedom check: a live, non-reentrant memo read must be Clean!
		if !c.disposed && !c.executing && c.state != StateClean {
			m.setInvariantErr(fmt.Errorf("%w: glitch detected: memo %d read in state %s", ErrInvariant, id, c.state))
		}
		m.trackSource(tr.comp, memoRef(id), ver)
	}
	return val, nil
}

func (m *Model) ensureSourceFresh(src SourceRef) uint64 {
	if src.Kind == SourceSignal {
		return m.signals[src.Signal].ver
	}
	return m.ensureMemoFresh(m.memos[src.Memo])
}

func (m *Model) sourceVersion(src SourceRef) uint64 {
	if src.Kind == SourceSignal {
		return m.signals[src.Signal].ver
	}
	return m.memos[src.Memo].ver
}

func (m *Model) ensureMemoFresh(c *compNode) uint64 {
	if c.state == StateClean || c.state == StateDisposed || c.executing {
		return c.ver
	}
	if c.state == StateCheck {
		c.executing = true
		changed := m.depsChanged(c)
		c.executing = false
		if c.state == StateDisposed {
			m.finishDisposeComp(c)
			return c.ver
		}
		if !changed {
			if c.state == StateCheck {
				c.state = StateClean
			}
			m.record(StepEvent{
				Kind:        EventMemoCutoff,
				Wave:        m.flushGen,
				WaveSegment: m.waveSeg,
				Memo:        c.memoID,
				Owner:       c.owner,
				Value:       c.val,
			})
			return c.ver
		}
		c.state = StateDirty
	}
	if c.state == StateDirty {
		c.state = StateClean
		c.executing = true
		m.evaluating++
		m.evaluateMemo(c)
		m.evaluating--
		c.executing = false
		if c.state == StateDisposed {
			m.finishDisposeComp(c)
		}
	}
	return c.ver
}

func (m *Model) evaluateMemo(c *compNode) {
	if c.disposed {
		return
	}
	alive := !m.owners[c.owner].disposed && !c.disposed
	m.runCompCleanups(c)
	m.markDepsUnused(c)
	m.memoEval++
	next := c.memoFn(&TrackCtx{m: m, comp: c})
	m.memoEval--
	m.unlinkUnusedDeps(c)

	prevVal := c.val
	changed := c.ver == 0 || c.val != next
	if changed {
		c.val = next
		c.ver++
	}
	m.record(StepEvent{
		Kind:        EventMemoEval,
		Wave:        m.flushGen,
		WaveSegment: m.waveSeg,
		Memo:        c.memoID,
		Owner:       c.owner,
		Depth:       c.ownerDepth,
		CreationID:  c.creationID,
		PrevValue:   prevVal,
		Value:       c.val,
		AliveAtExec: alive,
		MemoChanged: changed,
	})
}

func (m *Model) depsChanged(c *compNode) bool {
	for i := 0; i < len(c.deps); i++ {
		e := c.deps[i]
		v := m.ensureSourceFresh(e.src)
		if v != e.seenVer {
			return true
		}
	}
	return false
}

func (m *Model) anyDepVerChangedNoPull(c *compNode) bool {
	for i := 0; i < len(c.deps); i++ {
		e := c.deps[i]
		if m.sourceVersion(e.src) != e.seenVer {
			return true
		}
	}
	return false
}

func (m *Model) executeWatch(c *compNode, initial, fromCheck, anyDepChanged bool) {
	if c.disposed {
		return
	}
	alive := !m.owners[c.owner].disposed && !c.disposed
	m.runCompCleanups(c)
	m.markDepsUnused(c)
	m.record(StepEvent{
		Kind:          EventWatchExec,
		Wave:          m.flushGen,
		WaveSegment:   m.waveSeg,
		Watch:         c.watchID,
		Owner:         c.owner,
		Depth:         c.ownerDepth,
		CreationID:    c.creationID,
		Initial:       initial,
		AliveAtExec:   alive,
		FromCheck:     fromCheck,
		AnyDepChanged: anyDepChanged,
	})
	c.watchFn(&TrackCtx{m: m, comp: c})
	m.unlinkUnusedDeps(c)
}

func (m *Model) flush() error {
	if m.flushing {
		return nil
	}
	m.flushing = true
	defer func() {
		m.flushing = false
	}()

	m.flushGen++
	gen := m.flushGen
	m.waveSeg++
	m.record(StepEvent{
		Kind:        EventFlushStart,
		Wave:        gen,
		WaveSegment: m.waveSeg,
	})

	for len(m.queue) > 0 || len(m.inbox) > 0 {
		if len(m.inbox) > 0 {
			m.drainInbox()
			if len(m.queue) == 0 {
				continue
			}
		}
		c := m.heapPop()
		c.inQueue = false
		if c.state == StateDisposed || c.executing {
			continue
		}
		if c.lastFlushGen == gen {
			c.flushRuns++
			if c.flushRuns > MaxFlushIterations {
				for len(m.queue) > 0 {
					rem := m.heapPop()
					rem.inQueue = false
				}
				m.inbox = nil
				m.cycleDetected = true
				m.record(StepEvent{
					Kind:       EventCycle,
					Wave:       gen,
					Watch:      c.watchID,
					Owner:      c.owner,
					Depth:      c.ownerDepth,
					CreationID: c.creationID,
				})
				return ErrCycle
			}
		} else {
			c.lastFlushGen = gen
			c.flushRuns = 1
		}

		fromCheck := false
		anyDepChanged := false
		if c.state == StateCheck {
			fromCheck = true
			c.executing = true
			changed := m.depsChanged(c)
			c.executing = false
			if c.state == StateDisposed {
				m.finishDisposeComp(c)
				continue
			}
			if !changed {
				if c.state == StateCheck {
					c.state = StateClean
				}
				m.record(StepEvent{
					Kind:        EventWatchCutoff,
					Wave:        gen,
					WaveSegment: m.waveSeg,
					Watch:       c.watchID,
					Owner:       c.owner,
					Depth:       c.ownerDepth,
					CreationID:  c.creationID,
				})
				continue
			}
			anyDepChanged = true
			c.state = StateDirty
		} else if c.state == StateDirty {
			anyDepChanged = m.anyDepVerChangedNoPull(c) || c.selfInboxDirty
			c.selfInboxDirty = false
		}

		if c.state == StateDirty {
			c.state = StateClean
			c.executing = true
			m.executeWatch(c, false, fromCheck, anyDepChanged)
			c.executing = false
			if c.state == StateDisposed {
				m.finishDisposeComp(c)
			}
		}
	}

	m.record(StepEvent{
		Kind:        EventFlushEnd,
		Wave:        gen,
		WaveSegment: m.waveSeg,
	})
	return nil
}

// --- Dependency Edge Management (exact rx prepend-list semantics) ---

func (m *Model) markDepsUnused(c *compNode) {
	for i := range c.deps {
		c.deps[i].used = false
	}
}

func (m *Model) trackSource(c *compNode, src SourceRef, ver uint64) {
	for i := range c.deps {
		if c.deps[i].src == src {
			c.deps[i].used = true
			c.deps[i].seenVer = ver
			return
		}
	}
	// Prepend new dep edge to match rx compNode.depsHead prepend order.
	e := depEdge{src: src, seenVer: ver, used: true}
	c.deps = append([]depEdge{e}, c.deps...)
	m.addSub(src, c)
}

func (m *Model) unlinkUnusedDeps(c *compNode) {
	out := c.deps[:0]
	for _, e := range c.deps {
		if e.used {
			out = append(out, e)
		} else {
			m.removeSub(e.src, c)
		}
	}
	c.deps = out
}

func (m *Model) unlinkAllDeps(c *compNode) {
	for _, e := range c.deps {
		m.removeSub(e.src, c)
	}
	c.deps = nil
}

func (m *Model) addSub(src SourceRef, c *compNode) {
	if src.Kind == SourceSignal {
		s := m.signals[src.Signal]
		s.subs = append(s.subs, c)
		return
	}
	mc := m.memos[src.Memo]
	mc.subs = append(mc.subs, c)
}

func (m *Model) removeSub(src SourceRef, c *compNode) {
	if src.Kind == SourceSignal {
		s := m.signals[src.Signal]
		s.subs = removeComp(s.subs, c)
		return
	}
	mc := m.memos[src.Memo]
	mc.subs = removeComp(mc.subs, c)
}

func removeComp(slice []*compNode, target *compNode) []*compNode {
	for i, x := range slice {
		if x == target {
			return append(slice[:i], slice[i+1:]...)
		}
	}
	return slice
}

// --- Deterministic Min-Heap ordered by (ownerDepth ASC, creationID ASC) ---

func compLess(a, b *compNode) bool {
	if a.ownerDepth != b.ownerDepth {
		return a.ownerDepth < b.ownerDepth
	}
	return a.creationID < b.creationID
}

func (m *Model) heapPush(c *compNode) {
	m.queue = append(m.queue, c)
	j := len(m.queue) - 1
	for {
		i := (j - 1) / 2
		if i == j || !compLess(m.queue[j], m.queue[i]) {
			break
		}
		m.queue[i], m.queue[j] = m.queue[j], m.queue[i]
		j = i
	}
}

func (m *Model) heapPop() *compNode {
	s := m.queue
	n := len(s) - 1
	top := s[0]
	s[0] = s[n]
	s[n] = nil
	m.queue = s[:n]
	if n > 0 {
		i := 0
		for {
			j1 := 2*i + 1
			if j1 >= n || j1 < 0 {
				break
			}
			j := j1
			if j2 := j1 + 1; j2 < n && compLess(m.queue[j2], m.queue[j1]) {
				j = j2
			}
			if !compLess(m.queue[j], m.queue[i]) {
				break
			}
			m.queue[i], m.queue[j] = m.queue[j], m.queue[i]
			i = j
		}
	}
	return top
}

// --- Observability & Formal Invariant Checker ---

func (m *Model) record(ev StepEvent) {
	m.trace = append(m.trace, ev)
}

func (m *Model) setInvariantErr(err error) {
	if m.invariantErr == nil {
		m.invariantErr = err
	}
}

// Trace returns a copy of all recorded StepEvents.
func (m *Model) Trace() Trace {
	cp := make(Trace, len(m.trace))
	copy(cp, m.trace)
	return cp
}

// ResetTrace clears the recorded trace (without altering scheduler state).
func (m *Model) ResetTrace() {
	m.trace = nil
}

// CycleDetected reports whether the cycle guard has fired.
func (m *Model) CycleDetected() bool {
	return m.cycleDetected
}

// MemoState returns the current CompState of memo id.
func (m *Model) MemoState(id MemoID) CompState {
	return m.memos[id].state
}

// WatchState returns the current CompState of watch id.
func (m *Model) WatchState(id WatchID) CompState {
	return m.watches[id].state
}

// MemoDeps returns a snapshot of the active dependency sources of memo id.
func (m *Model) MemoDeps(id MemoID) []SourceRef {
	deps := m.memos[id].deps
	out := make([]SourceRef, len(deps))
	for i, d := range deps {
		out[i] = d.src
	}
	return out
}

// WatchDeps returns a snapshot of the active dependency sources of watch id.
func (m *Model) WatchDeps(id WatchID) []SourceRef {
	deps := m.watches[id].deps
	out := make([]SourceRef, len(deps))
	for i, d := range deps {
		out[i] = d.src
	}
	return out
}

// VerifyInvariants checks ALL formal safety invariants of the reactivity engine:
//  1. Runtime-detected LIFO cleanup or mid-execution glitch violations
//  2. InvCleanDisposal: cascading owner disposal, disposed comps retain 0 edges,
//     disposed comps never execute
//  3. Graph edge symmetry between comp.deps and source.subs
//  4. InvTopoOrder: strict (ownerDepth ASC, creationID ASC) order within every
//     uninterrupted flush wave segment
//  5. InvEarlyCutoff & InvGlitchFree: no flush watch execution without changed
//     dependencies; every clean computation's seenVer equals current source version
//  6. Quiescence consistency: outside batches/flushes (and absent cycle abort),
//     no live watch remains dirty/check or queued
func (m *Model) VerifyInvariants() error {
	if m.invariantErr != nil {
		return m.invariantErr
	}

	// 1. InvCleanDisposal: owner hierarchy cascading disposal
	for _, o := range m.owners {
		if o.parent >= 0 && m.owners[o.parent].disposed && !o.disposed {
			return fmt.Errorf("%w: InvCleanDisposal: child owner %d alive under disposed parent %d", ErrInvariant, o.id, o.parent)
		}
		if o.disposed && len(o.children) > 0 {
			return fmt.Errorf("%w: InvCleanDisposal: disposed owner %d still retains children %v", ErrInvariant, o.id, o.children)
		}
		if o.disposed && len(o.comps) > 0 {
			return fmt.Errorf("%w: InvCleanDisposal: disposed owner %d still retains %d comps", ErrInvariant, o.id, len(o.comps))
		}
	}

	allComps := make([]*compNode, 0, len(m.memos)+len(m.watches))
	allComps = append(allComps, m.memos...)
	allComps = append(allComps, m.watches...)

	// 2. InvCleanDisposal & InvEarlyCutoff/InvGlitchFree on all computations
	for _, c := range allComps {
		if m.owners[c.owner].disposed && c.state != StateDisposed {
			return fmt.Errorf("%w: InvCleanDisposal: comp cid=%d alive (state=%s) under disposed owner %d", ErrInvariant, c.creationID, c.state, c.owner)
		}
		if c.state == StateDisposed && !c.executing {
			if len(c.deps) != 0 {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d retains %d dep edges", ErrInvariant, c.creationID, len(c.deps))
			}
			if len(c.cleanups) != 0 {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d retains %d unrun cleanups", ErrInvariant, c.creationID, len(c.cleanups))
			}
		}
		// Edge symmetry: every dep in c.deps must appear in src.subs
		for _, d := range c.deps {
			if !m.hasSub(d.src, c) {
				return fmt.Errorf("%w: dep edge symmetry broken: comp cid=%d has dep %+v missing from subs", ErrInvariant, c.creationID, d.src)
			}
		}
		// Clean computation version consistency (when inbox is empty and not executing)
		if len(m.inbox) == 0 && !c.executing && c.state == StateClean && !m.cycleDetected {
			for _, d := range c.deps {
				curVer := m.sourceVersion(d.src)
				if d.seenVer != curVer {
					return fmt.Errorf("%w: InvGlitchFree/InvEarlyCutoff: clean comp cid=%d has stale seenVer=%d != curVer=%d for %+v",
						ErrInvariant, c.creationID, d.seenVer, curVer, d.src)
				}
			}
		}
	}

	// 3. Reverse edge symmetry: no subscriber list may contain a disposed non-executing comp or missing edge
	for _, s := range m.signals {
		for _, sub := range s.subs {
			if sub.state == StateDisposed && !sub.executing {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d still subscribed to signal %d", ErrInvariant, sub.creationID, s.id)
			}
			if !hasDep(sub, signalRef(s.id)) {
				return fmt.Errorf("%w: sub edge symmetry broken: signal %d lists comp cid=%d without matching dep", ErrInvariant, s.id, sub.creationID)
			}
		}
	}
	for _, mc := range m.memos {
		for _, sub := range mc.subs {
			if sub.state == StateDisposed && !sub.executing {
				return fmt.Errorf("%w: InvCleanDisposal: disposed comp cid=%d still subscribed to memo %d", ErrInvariant, sub.creationID, mc.memoID)
			}
			if !hasDep(sub, memoRef(mc.memoID)) {
				return fmt.Errorf("%w: sub edge symmetry broken: memo %d lists comp cid=%d without matching dep", ErrInvariant, mc.memoID, sub.creationID)
			}
		}
	}

	// 4. Trace invariants: InvCleanDisposal, InvTopoOrder, InvEarlyCutoff
	var hasPrev bool
	var prevEv StepEvent
	for i, ev := range m.trace {
		switch ev.Kind {
		case EventFlushStart, EventInboxDrain, EventFlushEnd:
			hasPrev = false
		case EventMemoEval:
			if !ev.AliveAtExec {
				return fmt.Errorf("%w: InvCleanDisposal: disposed memo %d evaluated at trace[%d]", ErrInvariant, ev.Memo, i)
			}
		case EventWatchExec:
			if !ev.AliveAtExec {
				return fmt.Errorf("%w: InvCleanDisposal: disposed watch %d executed at trace[%d]", ErrInvariant, ev.Watch, i)
			}
			if !ev.Initial {
				if !ev.AnyDepChanged {
					return fmt.Errorf("%w: InvEarlyCutoff: watch %d executed at trace[%d] with no changed dependency (fromCheck=%v)",
						ErrInvariant, ev.Watch, i, ev.FromCheck)
				}
				if hasPrev && prevEv.Wave == ev.Wave && prevEv.WaveSegment == ev.WaveSegment {
					if !(prevEv.Depth < ev.Depth || (prevEv.Depth == ev.Depth && prevEv.CreationID < ev.CreationID)) {
						return fmt.Errorf("%w: InvTopoOrder: watch %d (depth=%d,cid=%d) ran after watch %d (depth=%d,cid=%d) in wave %d seg %d",
							ErrInvariant, ev.Watch, ev.Depth, ev.CreationID, prevEv.Watch, prevEv.Depth, prevEv.CreationID, ev.Wave, ev.WaveSegment)
					}
				}
				prevEv = ev
				hasPrev = true
			}
		}
	}

	// 5. Quiescence check: when idle, unbatched, and not cycle-aborted, no alive watch is pending
	if m.batchDepth == 0 && !m.flushing && m.evaluating == 0 && len(m.inbox) == 0 && !m.cycleDetected {
		if len(m.queue) != 0 {
			return fmt.Errorf("%w: quiescent model has %d queued watches", ErrInvariant, len(m.queue))
		}
		for _, w := range m.watches {
			if w.state == StateDirty || w.state == StateCheck {
				return fmt.Errorf("%w: quiescent model has live watch %d stuck in state %s", ErrInvariant, w.watchID, w.state)
			}
		}
	}

	return nil
}

func (m *Model) hasSub(src SourceRef, c *compNode) bool {
	var subs []*compNode
	if src.Kind == SourceSignal {
		subs = m.signals[src.Signal].subs
	} else {
		subs = m.memos[src.Memo].subs
	}
	for _, x := range subs {
		if x == c {
			return true
		}
	}
	return false
}

func hasDep(c *compNode, src SourceRef) bool {
	for _, d := range c.deps {
		if d.src == src {
			return true
		}
	}
	return false
}
