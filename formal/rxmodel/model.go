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
