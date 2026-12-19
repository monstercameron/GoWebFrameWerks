package h

import (
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// BoundField is the minimal structural interface implemented by
// *validate.TypedField[T, string] and *validate.StringFieldAdapter[T, V].
// Keeping it in package h avoids any import cycle between h and validate.
type BoundField interface {
	rx.Writable[string]
	Error(t *rx.Track) string
	IsTouched(t *rx.Track) bool
	MarkTouched()
	ErrorID() string
}

// BindField wires a controlled string input to a BoundField in a single call:
// IME-safe two-way value binding, touch-on-blur, reactive aria-invalid (true
// when touched and error is non-empty), and reactive aria-describedby pointing
// to field.ErrorID() whenever the field has an error.
func BindField(field BoundField) Item {
	if field == nil {
		return nil
	}
	errID := field.ErrorID()

	return Group(
		BindValue(field),
		OnBlur(func(Event) { field.MarkTouched() }),
		BindAttr("aria-invalid", func(t *rx.Track) string {
			if field.IsTouched(t) && field.Error(t) != "" {
				return "true"
			}
			return ""
		}),
		BindAttr("aria-describedby", func(t *rx.Track) string {
			if field.Error(t) != "" {
				return errID
			}
			return ""
		}),
	)
}

// FieldError renders a live-region validation error message bound to field's
// error signal with id set to field.ErrorID() and role="alert".
func FieldError(field BoundField, extra ...Item) Node {
	if field == nil {
		return None()
	}
	items := make([]Item, 0, len(extra)+3)
	items = append(items, ID(field.ErrorID()), Role("alert"))
	items = append(items, extra...)
	items = append(items, Text(field.Error))
	return Span(items...)
}
