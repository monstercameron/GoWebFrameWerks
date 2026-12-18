package validate

import (
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// FieldArray manages a reactive repeatable slice of typed form items with
// optional per-item Schema[T] validation.
type FieldArray[T any] struct {
	opMu   sync.Mutex
	items  *rx.Signal[[]T]
	errs   *rx.Signal[[]Errors]
	valid  *rx.Signal[bool]
	schema *Schema[T]
}

// NewFieldArray creates a FieldArray seeded with a defensive copy of initial
// and validated item-by-item using schema (which may be nil).
func NewFieldArray[T any](initial []T, schema *Schema[T]) *FieldArray[T] {
	cp := make([]T, len(initial))
	copy(cp, initial)
	return &FieldArray[T]{
		items:  rx.NewEqual(cp, nil),
		errs:   rx.NewEqual(make([]Errors, len(cp)), nil),
		valid:  rx.New(true),
		schema: schema,
	}
}

// Items returns a reactive Getter[[]T] yielding the current items slice.
func (fa *FieldArray[T]) Items() rx.Getter[[]T] {
	if fa == nil {
		return func(*rx.Track) []T { return nil }
	}
	return func(t *rx.Track) []T {
		cur := fa.items.Get(t)
		cp := make([]T, len(cur))
		copy(cp, cur)
		return cp
	}
}

// Len returns a reactive Getter[int] yielding the current number of items.
func (fa *FieldArray[T]) Len() rx.Getter[int] {
	if fa == nil {
		return func(*rx.Track) int { return 0 }
	}
	return func(t *rx.Track) int {
		return len(fa.items.Get(t))
	}
}

// Append adds item to the end of the array.
func (fa *FieldArray[T]) Append(item T) {
	if fa == nil {
		return
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	next := make([]T, len(cur)+1)
	copy(next, cur)
	next[len(cur)] = item

	curErrs := fa.errs.Peek()
	nextErrs := make([]Errors, len(curErrs)+1)
	copy(nextErrs, curErrs)

	fa.errs.Set(nextErrs)
	fa.items.Set(next)
}

// Remove deletes the item at idx, preserving order of remaining items.
// Out-of-bounds indices are ignored safely.
func (fa *FieldArray[T]) Remove(idx int) {
	if fa == nil {
		return
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	if idx < 0 || idx >= len(cur) {
		return
	}
	next := make([]T, 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)

	curErrs := fa.errs.Peek()
	nextErrs := make([]Errors, 0, len(next))
	if idx < len(curErrs) {
		nextErrs = append(nextErrs, curErrs[:idx]...)
		nextErrs = append(nextErrs, curErrs[idx+1:]...)
	} else {
		nextErrs = make([]Errors, len(next))
	}

	allValid := true
	for _, e := range nextErrs {
		if e.HasErrors() {
			allValid = false
			break
		}
	}

	fa.errs.Set(nextErrs)
	fa.items.Set(next)
	fa.valid.Set(allValid)
}

// Move moves the item at index from to index to, shifting intermediate items
// accordingly. Out-of-bounds indices or from == to are ignored safely.
func (fa *FieldArray[T]) Move(from, to int) {
	if fa == nil {
		return
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	n := len(cur)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		return
	}

	next := make([]T, n)
	copy(next, cur)
	moved := next[from]
	if from < to {
		copy(next[from:to], next[from+1:to+1])
	} else {
		copy(next[to+1:from+1], next[to:from])
	}
	next[to] = moved

	curErrs := fa.errs.Peek()
	nextErrs := make([]Errors, n)
	copy(nextErrs, curErrs)
	movedErr := nextErrs[from]
	if from < to {
		copy(nextErrs[from:to], nextErrs[from+1:to+1])
	} else {
		copy(nextErrs[to+1:from+1], nextErrs[to:from])
	}
	nextErrs[to] = movedErr

	fa.errs.Set(nextErrs)
	fa.items.Set(next)
}

// Set replaces the item at idx. Out-of-bounds indices are ignored safely.
func (fa *FieldArray[T]) Set(idx int, item T) {
	if fa == nil {
		return
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	if idx < 0 || idx >= len(cur) {
		return
	}
	next := make([]T, len(cur))
	copy(next, cur)
	next[idx] = item
	fa.items.Set(next)
}

// Update mutates the item at idx using fn. Out-of-bounds indices or nil fn are
// ignored safely.
func (fa *FieldArray[T]) Update(idx int, fn func(*T)) {
	if fa == nil || fn == nil {
		return
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	if idx < 0 || idx >= len(cur) {
		return
	}
	next := make([]T, len(cur))
	copy(next, cur)
	fn(&next[idx])
	fa.items.Set(next)
}

// Errors returns a reactive Getter[[]Errors] yielding per-item validation errors
// from the most recent ValidateAll call.
func (fa *FieldArray[T]) Errors() rx.Getter[[]Errors] {
	if fa == nil {
		return func(*rx.Track) []Errors { return nil }
	}
	return func(t *rx.Track) []Errors {
		cur := fa.errs.Get(t)
		cp := make([]Errors, len(cur))
		for i, e := range cur {
			if len(e) > 0 {
				m := make(Errors, len(e))
				for k, v := range e {
					m[k] = v
				}
				cp[i] = m
			}
		}
		return cp
	}
}

// ItemError returns a reactive Getter[Errors] yielding validation errors for
// the item at idx (or nil if out of bounds or valid).
func (fa *FieldArray[T]) ItemError(idx int) rx.Getter[Errors] {
	if fa == nil || idx < 0 {
		return func(*rx.Track) Errors { return nil }
	}
	return func(t *rx.Track) Errors {
		cur := fa.errs.Get(t)
		if idx >= len(cur) || len(cur[idx]) == 0 {
			return nil
		}
		m := make(Errors, len(cur[idx]))
		for k, v := range cur[idx] {
			m[k] = v
		}
		return m
	}
}

// Valid returns a reactive Getter[bool] reporting whether all items passed the
// most recent ValidateAll check.
func (fa *FieldArray[T]) Valid() rx.Getter[bool] {
	if fa == nil {
		return func(*rx.Track) bool { return true }
	}
	return fa.valid.Get
}

// ValidateAll validates every item against the configured Schema[T], updates
// per-item error signals and overall validity, and returns true if every item
// is valid.
func (fa *FieldArray[T]) ValidateAll() bool {
	if fa == nil {
		return true
	}
	fa.opMu.Lock()
	defer fa.opMu.Unlock()

	cur := fa.items.Peek()
	nextErrs := make([]Errors, len(cur))
	allValid := true
	if fa.schema != nil {
		for i, item := range cur {
			if e := fa.schema.Validate(item); e.HasErrors() {
				nextErrs[i] = e
				allValid = false
			}
		}
	}
	fa.errs.Set(nextErrs)
	fa.valid.Set(allValid)
	return allValid
}
