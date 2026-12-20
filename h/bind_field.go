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

// BoundIntField is the structural interface implemented by a typed int field
// such as *validate.TypedField[T, int]. BindIntField accepts it directly, so
// an int field needs no string adapter.
type BoundIntField interface {
	rx.Writable[int]
	fieldState
}

// BoundFloatField is the structural interface implemented by a typed float64
// field such as *validate.TypedField[T, float64]. BindFloatField accepts it
// directly, so a float field needs no string adapter.
type BoundFloatField interface {
	rx.Writable[float64]
	fieldState
}

// FieldState is the validation state shared by string, int, and float fields.
// Embedding it keeps field helpers consistent across value types.
type FieldState interface {
	Error(t *rx.Track) string
	IsTouched(t *rx.Track) bool
	MarkTouched()
	ErrorID() string
}

// fieldState keeps the existing bound-field interfaces structurally aligned.
type fieldState interface {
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
	return bindFieldState(field, BindValue(field))
}

// BindIntField wires a controlled number input to a typed int field with the
// same behaviour as BindField: IME-safe two-way binding through BindIntValue,
// touch-on-blur, and reactive aria-invalid and aria-describedby. Input that is
// not a valid integer is not written to the field; the field's own parse error
// is shown by FieldError.
func BindIntField(field BoundIntField) Item {
	if field == nil {
		return nil
	}
	return bindFieldState(field, BindIntValue(field))
}

// BindFloatField wires a controlled number input to a typed float64 field with
// the same behaviour as BindField: IME-safe two-way binding through
// BindFloatValue, touch-on-blur, and reactive aria-invalid and
// aria-describedby. Non-finite or unparsable input is not written to the field.
func BindFloatField(field BoundFloatField) Item {
	if field == nil {
		return nil
	}
	return bindFieldState(field, BindFloatValue(field))
}

// bindFieldState adds the touch, invalid and error-description wiring shared by
// every Bind*Field helper to an already-built input binding.
func bindFieldState(field FieldState, input Item) Item {
	errID := field.ErrorID()
	return Group(
		input,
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
	return FieldErrorOf(field, extra...)
}

// FieldErrorOf renders a live-region validation error message bound to any
// field's error signal with id set to field.ErrorID() and role="alert".
func FieldErrorOf(field FieldState, extra ...Item) Node {
	if field == nil {
		return None()
	}
	items := make([]Item, 0, len(extra)+3)
	items = append(items, ID(field.ErrorID()), Role("alert"))
	items = append(items, extra...)
	items = append(items, Text(field.Error))
	return Span(items...)
}

// FieldGroup renders the standard form-field wrapper: a <label> whose for
// attribute is inputID, control, an optional description, and the live error
// from FieldError. The caller gives control the id inputID and binds it with
// BindField, BindIntField or BindFloatField, which wire aria-invalid and
// aria-describedby to the error. The description gets the id
// inputID + "-description" but is not referenced by aria-describedby, because
// the bind helpers own that attribute.
func FieldGroup(field BoundField, inputID, label string, control Node, description string) Node {
	return FieldGroupOf(field, inputID, label, control, description)
}

// FieldGroupOf renders the standard form-field wrapper for any field state,
// including int and float fields.
func FieldGroupOf(field FieldState, inputID, label string, control Node, description string) Node {
	if field == nil {
		return None()
	}
	var desc Node
	if description != "" {
		desc = Span(ID(inputID+"-description"), T(description))
	}
	return Div(
		Label(Attr("for", inputID), T(label)),
		control,
		desc,
		FieldErrorOf(field),
	)
}
