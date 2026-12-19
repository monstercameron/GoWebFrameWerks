// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package validate

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsAnyValidating reports whether any asynchronous validation is in flight.
func (f *Form[T]) IsAnyValidating(t *rx.Track) bool {
	return f.anyValidatingGetter()(t)
}

// IsAnyValidating reports whether any asynchronous validation is in flight.
func (v *AsyncValidator) IsAnyValidating(t *rx.Track) bool {
	return v.anyValidatingGetter()(t)
}

// IsDirty reports whether the value differs from the initial value.
func (f *TypedForm[T]) IsDirty(t *rx.Track) bool {
	return f.dirtyRead().Get(t)
}

// IsSubmitting reports whether a submission is in flight.
func (f *TypedForm[T]) IsSubmitting(t *rx.Track) bool {
	return f.submittingRead().Get(t)
}

// IsValid reports whether every registered field currently passes validation.
func (f *TypedForm[T]) IsValid(t *rx.Track) bool {
	return f.validRead().Get(t)
}

// IsValid reports whether every row currently passes validation.
func (fa *FieldArray[T]) IsValid(t *rx.Track) bool {
	return fa.validGetter()(t)
}

// IsValidating reports whether an asynchronous validation of field is in flight.
func (f *Form[T]) IsValidating(t *rx.Track, field string) bool {
	return f.validatingGetter(field)(t)
}

// IsValidating reports whether an asynchronous validation of field is in flight.
func (v *AsyncValidator) IsValidating(t *rx.Track, field string) bool {
	return v.validatingGetter(field)(t)
}
