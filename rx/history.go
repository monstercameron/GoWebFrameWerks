package rx

import "context"

const (
	defaultMaxHistory        = 100
	defaultCommandMaxHistory = 1000
)

type historyConfig struct {
	maxHistory    int
	hasMaxHistory bool
	unlimited     bool
}

// HistoryOption configures a History or CommandHistory instance.
type HistoryOption func(*historyConfig)

// WithMaxHistory sets the maximum number of undo entries retained.
// For History, values <= 0 are ignored and keep the default limit (100).
// For CommandHistory, 0 explicitly means unlimited history (no eviction), while
// negative values are ignored and keep the default limit (1000).
func WithMaxHistory(n int) HistoryOption {
	return func(cfg *historyConfig) {
		if n > 0 {
			cfg.maxHistory = n
			cfg.hasMaxHistory = true
			cfg.unlimited = false
		} else if n == 0 {
			cfg.hasMaxHistory = true
			cfg.unlimited = true
		}
	}
}

// History manages an Owner-scoped, thread-safe undo/redo command stack backed by
// reactive signals for the current value and CanUndo/CanRedo availability.
type History[T any] struct {
	rt         *Runtime
	eq         func(a, b T) bool
	maxHistory int

	currentSig *Signal[T]
	canUndoSig *Signal[bool]
	canRedoSig *Signal[bool]

	mu            mutex
	cur           T
	undo          []T
	redo          []T
	seq           uint64
	curSeq        uint64
	lastSetSeq    uint64
	lastCurSetSeq uint64
	pubActive     int
	pubDirty      bool
}

// NewHistory creates a History initialized with initial. Every Push records a
// new snapshot (no equality deduplication). If ctx carries an rx.Owner, the
// undo/redo stacks are automatically released when that Owner is disposed.
func NewHistory[T any](ctx context.Context, initial T, opts ...HistoryOption) *History[T] {
	return NewHistoryEqual(ctx, initial, nil, opts...)
}

// NewHistoryEqual creates a History initialized with initial and an optional
// equality predicate eq. When eq is non-nil, Push skips no-op updates where
// eq(current, next) is true and reactive subscribers on Current are only
// notified when values differ according to eq. If ctx carries an rx.Owner,
// the undo/redo stacks are automatically released when that Owner is disposed.
func NewHistoryEqual[T any](ctx context.Context, initial T, eq func(a, b T) bool, opts ...HistoryOption) *History[T] {
	cfg := historyConfig{
		maxHistory: defaultMaxHistory,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	owner, hasOwner := OwnerFromContext(ctx)
	var rt *Runtime
	if hasOwner && owner != nil {
		rt = owner.Runtime()
	}

	h := &History[T]{
		rt:         rt,
		eq:         eq,
		maxHistory: cfg.maxHistory,
		currentSig: NewEqual(initial, eq),
		canUndoSig: New(false),
		canRedoSig: New(false),
		cur:        initial,
	}

	if hasOwner && owner != nil {
		owner.OnCleanup(h.cleanup)
	}

	return h
}

// Current returns a reactive Getter[T] for the current value.
func (h *History[T]) Current() Getter[T] {
	if h == nil {
		return func(_ *Track) T {
			var zero T
			return zero
		}
	}
	return h.currentSig.Get
}

// Get returns the current value without tracking reactive dependencies.
func (h *History[T]) Get() T {
	if h == nil {
		var zero T
		return zero
	}
	h.mu.Lock()
	val := h.cur
	h.mu.Unlock()
	return val
}

// Peek returns the current value without tracking reactive dependencies.
func (h *History[T]) Peek() T {
	return h.Get()
}

// CanUndo returns a reactive Getter[bool] reporting whether Undo has at least one entry.
func (h *History[T]) CanUndo() Getter[bool] {
	if h == nil {
		return func(_ *Track) bool { return false }
	}
	return h.canUndoSig.Get
}

// CanRedo returns a reactive Getter[bool] reporting whether Redo has at least one entry.
func (h *History[T]) CanRedo() Getter[bool] {
	if h == nil {
		return func(_ *Track) bool { return false }
	}
	return h.canRedoSig.Get
}

// UndoLen returns the number of entries currently in the undo stack.
func (h *History[T]) UndoLen() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	n := len(h.undo)
	h.mu.Unlock()
	return n
}

// RedoLen returns the number of entries currently in the redo stack.
func (h *History[T]) RedoLen() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	n := len(h.redo)
	h.mu.Unlock()
	return n
}

// Push records next as the new current value, pushing the previous value onto
// the undo stack, truncating the redo stack, and evicting the oldest undo
// entry if max history is exceeded. If an equality predicate was configured and
// eq(current, next) is true, Push is a no-op.
func (h *History[T]) Push(next T) {
	if h == nil {
		return
	}
	h.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			h.mu.Unlock()
		}
	}()
	if h.eq != nil && h.eq(h.cur, next) {
		unlocked = true
		h.mu.Unlock()
		return
	}
	h.undo = append(h.undo, h.cur)
	if len(h.undo) > h.maxHistory {
		excess := len(h.undo) - h.maxHistory
		copy(h.undo, h.undo[excess:])
		clear(h.undo[len(h.undo)-excess:])
		h.undo = h.undo[:h.maxHistory]
	}
	if len(h.redo) > 0 {
		clear(h.redo)
		h.redo = h.redo[:0]
	}
	h.cur = next
	h.seq++
	h.curSeq++
	unlocked = true
	h.mu.Unlock()

	h.publish()
}

// Undo steps back one entry in the history, moving the current value onto the
// redo stack, and updates reactive signals in a single Batch. Returns false if
// there is nothing to undo.
func (h *History[T]) Undo() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	if len(h.undo) == 0 {
		h.mu.Unlock()
		return false
	}
	last := len(h.undo) - 1
	prev := h.undo[last]
	var zero T
	h.undo[last] = zero
	h.undo = h.undo[:last]
	h.redo = append(h.redo, h.cur)
	h.cur = prev
	h.seq++
	h.curSeq++
	h.mu.Unlock()

	h.publish()
	return true
}

// Redo steps forward one entry in the history, moving the current value back
// onto the undo stack, and updates reactive signals in a single Batch. Returns
// false if there is nothing to redo.
func (h *History[T]) Redo() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	if len(h.redo) == 0 {
		h.mu.Unlock()
		return false
	}
	last := len(h.redo) - 1
	next := h.redo[last]
	var zero T
	h.redo[last] = zero
	h.redo = h.redo[:last]
	h.undo = append(h.undo, h.cur)
	if len(h.undo) > h.maxHistory {
		excess := len(h.undo) - h.maxHistory
		copy(h.undo, h.undo[excess:])
		clear(h.undo[len(h.undo)-excess:])
		h.undo = h.undo[:h.maxHistory]
	}
	h.cur = next
	h.seq++
	h.curSeq++
	h.mu.Unlock()

	h.publish()
	return true
}

// Reset clears both undo and redo stacks and sets the current value to initial.
func (h *History[T]) Reset(initial T) {
	if h == nil {
		return
	}
	h.mu.Lock()
	clear(h.undo)
	clear(h.redo)
	h.undo = nil
	h.redo = nil
	h.cur = initial
	h.seq++
	h.curSeq++
	h.mu.Unlock()

	h.publish()
}

// Clear empties both undo and redo stacks while keeping the current value.
func (h *History[T]) Clear() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.undo) == 0 && len(h.redo) == 0 {
		h.mu.Unlock()
		return
	}
	clear(h.undo)
	clear(h.redo)
	h.undo = nil
	h.redo = nil
	h.seq++
	h.mu.Unlock()

	h.publish()
}

func (h *History[T]) cleanup() {
	h.mu.Lock()
	hadEntries := len(h.undo) > 0 || len(h.redo) > 0
	clear(h.undo)
	clear(h.redo)
	h.undo = nil
	h.redo = nil
	if hadEntries {
		h.seq++
	}
	h.mu.Unlock()
	if hadEntries {
		h.publish()
	}
}

// publish synchronizes reactive signals with the latest History state without
// holding h.mu across Batch or Signal.Set calls (avoiding lock-order inversion
// and re-entrant watcher deadlocks) while converging safely under concurrent writes.
func (h *History[T]) publish() {
	for {
		h.mu.Lock()
		if !h.pubDirty && h.lastSetSeq == h.seq && h.lastCurSetSeq == h.curSeq {
			h.mu.Unlock()
			return
		}
		seq := h.seq
		curSeq := h.curSeq
		needCur := h.pubDirty || h.lastCurSetSeq != curSeq
		cur := h.cur
		canUndo := len(h.undo) > 0
		canRedo := len(h.redo) > 0
		if h.pubActive > 0 {
			h.pubDirty = true
		} else {
			h.pubDirty = false
		}
		h.pubActive++
		h.mu.Unlock()

		var shouldContinue bool
		apply := func() {
			completed := false
			defer func() {
				h.mu.Lock()
				h.pubActive--
				if !completed {
					h.pubDirty = true
					shouldContinue = false
				} else if h.pubActive > 0 {
					h.pubDirty = true
					shouldContinue = false
				} else if h.pubDirty || h.seq != seq || h.curSeq != curSeq {
					shouldContinue = true
				} else {
					h.lastSetSeq = seq
					h.lastCurSetSeq = curSeq
					shouldContinue = false
				}
				h.mu.Unlock()
			}()

			if needCur {
				h.currentSig.Set(cur)
			}
			h.canUndoSig.Set(canUndo)
			h.canRedoSig.Set(canRedo)
			completed = true
		}

		if h.rt != nil {
			h.rt.Batch(apply)
		} else {
			apply()
		}

		if !shouldContinue {
			return
		}
	}
}
