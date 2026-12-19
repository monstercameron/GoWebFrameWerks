package rx

import "context"

// Command represents a single reversible edit operation with optional Do and Undo callbacks.
type Command struct {
	Label string
	Do    func()
	Undo  func()
}

// CommandHistory manages an Owner-scoped, thread-safe command/patch-based undo/redo
// stack with reactive CanUndo/CanRedo signals. Unlike History[T], it stores reversible
// commands rather than whole-state snapshots, making it suitable for large datasets.
type CommandHistory struct {
	rt         *Runtime
	maxHistory int

	canUndoSig *Signal[bool]
	canRedoSig *Signal[bool]

	mu         mutex
	undo       []Command
	redo       []Command
	dropped    int
	seq        uint64
	lastSetSeq uint64
	pubActive  int
	pubDirty   bool

	batchDepth int
	batchCmds  []Command
}

// NewCommandHistory creates a CommandHistory configured with optional HistoryOptions
// (such as WithMaxHistory). By default, CommandHistory retains up to 1000 undo
// commands; pass WithMaxHistory(n) to customize the cap or WithMaxHistory(0) for
// unlimited history. Negative values are ignored. Use MaxHistory and DroppedCount
// to inspect the active limit and any evicted commands.
// If ctx carries an rx.Owner, the undo and redo stacks are automatically released
// when that Owner is disposed.
func NewCommandHistory(ctx context.Context, opts ...HistoryOption) *CommandHistory {
	cfg := historyConfig{
		maxHistory: defaultCommandMaxHistory,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	maxHistory := cfg.maxHistory
	if cfg.hasMaxHistory && cfg.unlimited {
		maxHistory = 0
	}

	owner, hasOwner := OwnerFromContext(ctx)
	var rt *Runtime
	if hasOwner && owner != nil {
		rt = owner.Runtime()
	}

	h := &CommandHistory{
		rt:         rt,
		maxHistory: maxHistory,
		canUndoSig: New(false),
		canRedoSig: New(false),
	}

	if hasOwner && owner != nil {
		owner.OnCleanup(h.cleanup)
	}

	return h
}

// Execute runs cmd.Do (if non-nil) outside the history lock, records cmd on the
// undo stack (or in the active Batch), clears the redo stack, trims to maxHistory,
// and updates reactive signals.
func (h *CommandHistory) Execute(cmd Command) {
	if h == nil {
		return
	}
	run := func() {
		if cmd.Do != nil {
			cmd.Do()
		}
		h.Record(cmd)
	}
	if h.rt != nil {
		h.rt.Batch(run)
	} else {
		run()
	}
}

// Record records an already-applied edit on the undo stack without invoking cmd.Do,
// clears the redo stack, trims to maxHistory, and updates reactive signals. When
// called inside Batch, cmd is buffered into the active composite command.
func (h *CommandHistory) Record(cmd Command) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.batchDepth > 0 {
		h.batchCmds = append(h.batchCmds, cmd)
		h.mu.Unlock()
		return
	}
	h.pushUndoLocked(cmd)
	h.mu.Unlock()

	h.publish()
}

// Undo pops the top command from the undo stack, moves it onto the redo stack,
// invokes cmd.Undo outside the lock, and updates reactive signals. Returns false
// if the undo stack is empty.
func (h *CommandHistory) Undo() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	if len(h.undo) == 0 {
		h.mu.Unlock()
		return false
	}
	last := len(h.undo) - 1
	cmd := h.undo[last]
	h.undo[last] = Command{}
	h.undo = h.undo[:last]
	h.redo = append(h.redo, cmd)
	h.seq++
	h.mu.Unlock()

	run := func() {
		defer h.publish()
		if cmd.Undo != nil {
			cmd.Undo()
		}
	}
	if h.rt != nil {
		h.rt.Batch(run)
	} else {
		run()
	}
	return true
}

// Redo pops the top command from the redo stack, moves it back onto the undo stack,
// invokes cmd.Do outside the lock, and updates reactive signals. Returns false if
// the redo stack is empty.
func (h *CommandHistory) Redo() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	if len(h.redo) == 0 {
		h.mu.Unlock()
		return false
	}
	last := len(h.redo) - 1
	cmd := h.redo[last]
	h.redo[last] = Command{}
	h.redo = h.redo[:last]
	h.undo = append(h.undo, cmd)
	h.trimUndoLocked()
	h.seq++
	h.mu.Unlock()

	run := func() {
		defer h.publish()
		if cmd.Do != nil {
			cmd.Do()
		}
	}
	if h.rt != nil {
		h.rt.Batch(run)
	} else {
		run()
	}
	return true
}

// Group groups all Execute and Record calls made inside fn into a single composite
// Command whose Undo runs sub-commands in reverse order and Do runs them in forward
// order. Group is a clearer alias for Batch that avoids visual confusion with rx.Batch(ctx, fn).
func (h *CommandHistory) Group(label string, fn func()) {
	h.Batch(label, fn)
}

// Batch groups all Execute and Record calls made inside fn into a single composite
// Command whose Undo runs sub-commands in reverse order and Do runs them in forward
// order. If no commands are recorded inside fn, nothing is pushed to the undo stack.
func (h *CommandHistory) Batch(label string, fn func()) {
	if h == nil || fn == nil {
		return
	}
	exec := func() {
		h.mu.Lock()
		h.batchDepth++
		outer := h.batchDepth == 1
		startLen := len(h.batchCmds)
		h.mu.Unlock()

		committed := false
		defer func() {
			if !committed {
				h.mu.Lock()
				h.batchDepth--
				if outer {
					clear(h.batchCmds)
					h.batchCmds = nil
				} else if startLen <= len(h.batchCmds) {
					clear(h.batchCmds[startLen:])
					h.batchCmds = h.batchCmds[:startLen]
				}
				h.mu.Unlock()
			}
		}()

		fn()

		h.mu.Lock()
		h.batchDepth--
		if !outer {
			committed = true
			h.mu.Unlock()
			return
		}
		cmds := h.batchCmds
		h.batchCmds = nil
		committed = true
		if len(cmds) == 0 {
			h.mu.Unlock()
			return
		}
		composite := Command{
			Label: label,
			Do: func() {
				run := func() {
					for _, c := range cmds {
						if c.Do != nil {
							c.Do()
						}
					}
				}
				if h.rt != nil {
					h.rt.Batch(run)
				} else {
					run()
				}
			},
			Undo: func() {
				run := func() {
					for i := len(cmds) - 1; i >= 0; i-- {
						if cmds[i].Undo != nil {
							cmds[i].Undo()
						}
					}
				}
				if h.rt != nil {
					h.rt.Batch(run)
				} else {
					run()
				}
			},
		}
		h.pushUndoLocked(composite)
		h.mu.Unlock()

		h.publish()
	}

	if h.rt != nil {
		h.rt.Batch(exec)
	} else {
		exec()
	}
}

// CanUndo returns a reactive Getter[bool] reporting whether Undo has at least one command.
// For direct tracked reads inside reactive closures, you can also call HasUndo(t).
func (h *CommandHistory) CanUndo() Getter[bool] {
	if h == nil {
		return func(_ *Track) bool { return false }
	}
	return h.canUndoSig.Get
}

// HasUndo reads whether Undo has at least one command and subscribes t.
func (h *CommandHistory) HasUndo(t *Track) bool {
	if h == nil {
		return false
	}
	return h.canUndoSig.Get(t)
}

// CanRedo returns a reactive Getter[bool] reporting whether Redo has at least one command.
// For direct tracked reads inside reactive closures, you can also call HasRedo(t).
func (h *CommandHistory) CanRedo() Getter[bool] {
	if h == nil {
		return func(_ *Track) bool { return false }
	}
	return h.canRedoSig.Get
}

// HasRedo reads whether Redo has at least one command and subscribes t.
func (h *CommandHistory) HasRedo(t *Track) bool {
	if h == nil {
		return false
	}
	return h.canRedoSig.Get(t)
}

// UndoLen returns the number of commands currently in the undo stack.
func (h *CommandHistory) UndoLen() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	n := len(h.undo)
	h.mu.Unlock()
	return n
}

// RedoLen returns the number of commands currently in the redo stack.
func (h *CommandHistory) RedoLen() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	n := len(h.redo)
	h.mu.Unlock()
	return n
}

// LastLabel returns the Label of the command at the top of the undo stack,
// or the empty string if the undo stack is empty.
func (h *CommandHistory) LastLabel() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	var label string
	if n := len(h.undo); n > 0 {
		label = h.undo[n-1].Label
	}
	h.mu.Unlock()
	return label
}

// MaxHistory returns the maximum number of undo commands retained.
// A return value of 0 means history is unlimited.
func (h *CommandHistory) MaxHistory() int {
	if h == nil {
		return 0
	}
	return h.maxHistory
}

// DroppedCount returns the total number of oldest undo commands evicted
// because the configured MaxHistory cap was exceeded.
func (h *CommandHistory) DroppedCount() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	n := h.dropped
	h.mu.Unlock()
	return n
}

// Clear empties both undo and redo stacks, resets DroppedCount, and updates reactive signals.
func (h *CommandHistory) Clear() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.undo) == 0 && len(h.redo) == 0 && h.dropped == 0 {
		h.mu.Unlock()
		return
	}
	hadEntries := len(h.undo) > 0 || len(h.redo) > 0
	clear(h.undo)
	clear(h.redo)
	h.undo = nil
	h.redo = nil
	h.dropped = 0
	if hadEntries {
		h.seq++
	}
	h.mu.Unlock()

	if hadEntries {
		h.publish()
	}
}

func (h *CommandHistory) pushUndoLocked(cmd Command) {
	h.undo = append(h.undo, cmd)
	h.trimUndoLocked()
	if len(h.redo) > 0 {
		clear(h.redo)
		h.redo = h.redo[:0]
	}
	h.seq++
}

func (h *CommandHistory) trimUndoLocked() {
	if h.maxHistory <= 0 {
		return
	}
	if len(h.undo) > h.maxHistory {
		excess := len(h.undo) - h.maxHistory
		copy(h.undo, h.undo[excess:])
		clear(h.undo[len(h.undo)-excess:])
		h.undo = h.undo[:h.maxHistory]
		h.dropped += excess
	}
}

func (h *CommandHistory) cleanup() {
	h.mu.Lock()
	hadEntries := len(h.undo) > 0 || len(h.redo) > 0
	clear(h.undo)
	clear(h.redo)
	clear(h.batchCmds)
	h.undo = nil
	h.redo = nil
	h.batchCmds = nil
	h.dropped = 0
	if hadEntries {
		h.seq++
	}
	h.mu.Unlock()
	if hadEntries {
		h.publish()
	}
}

// publish synchronizes reactive CanUndo/CanRedo signals with the latest stack state
// without holding h.mu across Batch or Signal.Set calls.
func (h *CommandHistory) publish() {
	for {
		h.mu.Lock()
		if !h.pubDirty && h.lastSetSeq == h.seq {
			h.mu.Unlock()
			return
		}
		seq := h.seq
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
				} else if h.pubDirty || h.seq != seq {
					shouldContinue = true
				} else {
					h.lastSetSeq = seq
					shouldContinue = false
				}
				h.mu.Unlock()
			}()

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
