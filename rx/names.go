// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package rx

// At binds arg to a tracked read that takes one argument and returns the
// resulting Getter, so a parameterised read can be handed to a binder without
// a closure: h.If(rx.At(tree.IsExpanded, id), render). It performs no
// memoisation; the returned Getter calls read on every evaluation. A nil read
// yields a Getter that returns the zero value.
func At[A, T any](read func(t *Track, arg A) T, arg A) Getter[T] {
	return func(t *Track) T {
		if read == nil {
			var zero T
			return zero
		}
		return read(t, arg)
	}
}

// CanRedo reports whether Redo has at least one entry.
func (h *CommandHistory) CanRedo(t *Track) bool {
	return h.canRedoGetter()(t)
}

// CanRedo reports whether Redo has at least one entry.
func (h *History[T]) CanRedo(t *Track) bool {
	return h.canRedoGetter()(t)
}

// CanUndo reports whether Undo has at least one entry.
func (h *CommandHistory) CanUndo(t *Track) bool {
	return h.canUndoGetter()(t)
}

// CanUndo reports whether Undo has at least one entry.
func (h *History[T]) CanUndo(t *Track) bool {
	return h.canUndoGetter()(t)
}

// IsDirty reports whether the source has changes that are not saved yet.
func (c *AutoSaveController[T]) IsDirty(t *Track) bool {
	return c.dirtyGetter()(t)
}

// IsPending reports whether any transition or deferred update is queued or running on this controller.
func (tc *TransitionController) IsPending(t *Track) bool {
	if tc == nil || tc.pendingSig == nil {
		return false
	}
	return tc.pendingSig.Get(t)
}

// IsReady reports whether the Resource holds a resolved value. Ready returns
// the value together with the same flag.
func (r *Resource[T]) IsReady(t *Track) bool {
	_, ok := r.Data(t)
	return ok
}
