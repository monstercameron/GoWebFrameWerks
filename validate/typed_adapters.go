package validate

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// StringFieldAdapter adapts a non-string *TypedField[T, V] to satisfy
// h.BoundField using explicit parse and format functions.
type StringFieldAdapter[T any, V any] struct {
	tf     *TypedField[T, V]
	text   *rx.Signal[string]
	parse  func(string) (V, error)
	format func(V) string
	mu     sync.Mutex
	hasErr bool
}

// StringAdapter creates a StringFieldAdapter satisfying h.BoundField for tf.
func (tf *TypedField[T, V]) StringAdapter(parse func(string) (V, error), format func(V) string) *StringFieldAdapter[T, V] {
	if tf == nil {
		return nil
	}
	initText := ""
	if format != nil {
		initText = format(tf.Peek())
	}
	a := &StringFieldAdapter[T, V]{
		tf:     tf,
		text:   rx.New(initText),
		parse:  parse,
		format: format,
	}

	tf.addResetHook(func() {
		a.mu.Lock()
		a.hasErr = false
		a.mu.Unlock()
		if a.format != nil {
			a.text.Set(a.format(tf.initial))
		} else {
			a.text.Set("")
		}
	})

	if _, hasOwner := rx.OwnerFromContext(tf.form.ctx); hasOwner && format != nil {
		rx.WatchSync(tf.form.ctx, func(t *rx.Track) {
			cur := tf.field.Get(t)
			a.mu.Lock()
			inErr := a.hasErr
			a.mu.Unlock()
			if inErr {
				return
			}
			formatted := format(cur)
			if a.parse != nil {
				if existing, err := a.parse(a.text.Peek()); err == nil {
					if tf.eq != nil && tf.eq(existing, cur) {
						return
					}
				}
			}
			a.text.Set(formatted)
		})
	}

	return a
}

func (a *StringFieldAdapter[T, V]) setRaw(raw string) {
	a.text.Set(raw)
	if a.parse == nil {
		return
	}
	val, err := a.parse(raw)
	if err != nil {
		a.mu.Lock()
		a.hasErr = true
		a.mu.Unlock()
		a.tf.mu.Lock()
		a.tf.modified = true
		a.tf.mu.Unlock()
		a.tf.setParseError(err.Error())
		a.tf.form.recomputeDirty()
		return
	}
	a.mu.Lock()
	a.hasErr = false
	a.mu.Unlock()
	hadParseError := a.tf.hasParseError()
	a.tf.Set(val)
	if hadParseError && !a.tf.IsTouched(rx.Untracked()) {
		// A parse error is shown immediately even before blur, so clear that
		// message on correction without running ordinary field validation.
		a.tf.setError("")
		a.tf.form.recomputeValid()
	}
}

// Get returns the text shown in the input and subscribes t to it. Together
// with Peek and Set it makes the adapter an rx.Writable[string].
func (a *StringFieldAdapter[T, V]) Get(t *rx.Track) string {
	if a == nil {
		return ""
	}
	return a.text.Get(t)
}

// Peek returns the text shown in the input without subscribing.
func (a *StringFieldAdapter[T, V]) Peek() string {
	if a == nil {
		return ""
	}
	return a.text.Peek()
}

// Set stores raw as the input text, parses it and updates the typed field,
// or records the parse error on it.
func (a *StringFieldAdapter[T, V]) Set(raw string) {
	if a == nil {
		return
	}
	a.setRaw(raw)
}

// Error returns the underlying field's error message and subscribes t to it.
func (a *StringFieldAdapter[T, V]) Error(t *rx.Track) string {
	if a == nil || a.tf == nil {
		return ""
	}
	return a.tf.Error(t)
}

// IsTouched reports whether the underlying field was touched and subscribes t
// to it.
func (a *StringFieldAdapter[T, V]) IsTouched(t *rx.Track) bool {
	if a == nil || a.tf == nil {
		return false
	}
	return a.tf.IsTouched(t)
}

// MarkTouched delegates to the underlying typed field.
func (a *StringFieldAdapter[T, V]) MarkTouched() {
	if a == nil || a.tf == nil {
		return
	}
	a.tf.MarkTouched()
}

// ErrorID returns the underlying field's stable error element ID.
func (a *StringFieldAdapter[T, V]) ErrorID() string {
	if a == nil || a.tf == nil {
		return ""
	}
	return a.tf.ErrorID()
}

// IsNil reports whether the adapter or its underlying field is nil.
func (a *StringFieldAdapter[T, V]) IsNil() bool {
	return a == nil || a.tf == nil
}

var errInvalidInt = errors.New("must be a whole number")
var errInvalidFloat = errors.New("must be a valid number")

// IntFieldAdapter adapts a *TypedField[T, int] to satisfy h.BoundField.
func IntFieldAdapter[T any](tf *TypedField[T, int]) *StringFieldAdapter[T, int] {
	return tf.StringAdapter(
		func(s string) (int, error) {
			n, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil {
				return 0, errInvalidInt
			}
			return n, nil
		},
		strconv.Itoa,
	)
}

// FloatFieldAdapter adapts a *TypedField[T, float64] to satisfy h.BoundField.
func FloatFieldAdapter[T any](tf *TypedField[T, float64]) *StringFieldAdapter[T, float64] {
	return tf.StringAdapter(
		func(s string) (float64, error) {
			n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			// Why: ParseFloat accepts "NaN" and "Inf", which would be stored in the typed value and then fail JSON encoding of the RPC payload.
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return 0, errInvalidFloat
			}
			return n, nil
		},
		func(v float64) string {
			return strconv.FormatFloat(v, 'g', -1, 64)
		},
	)
}
