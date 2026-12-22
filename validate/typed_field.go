package validate

import (
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TypedField is a reactive, lens-backed handle for a single field V on a
// TypedForm[T]. When V is string, *TypedField[T, string] directly satisfies
// h.BoundField with no adapter needed.
type TypedField[T any, V any] struct {
	form     *TypedForm[T]
	name     string
	errorID  string
	lens     rx.Lens[T, V]
	eq       func(a, b V) bool
	initial  V
	field    *rx.FieldSignal[V]
	err      *rx.Signal[string]
	touched  *rx.Signal[bool]
	rules    []FieldRule[V]
	mu       sync.Mutex
	parseErr string
	modified bool
	// manualErr marks an error set with SetError. manualVal is the value it was
	// set against; validation keeps the error until the value changes.
	manualErr  bool
	manualVal  V
	resetHooks []func()
}

// RegisterField registers a lens-backed typed field on f with optional
// FieldRule[V] validators. For string fields, the returned *TypedField[T, string]
// directly satisfies h.BoundField.
func RegisterField[T any, V any](f *TypedForm[T], name string, lens rx.Lens[T, V], rules ...FieldRule[V]) *TypedField[T, V] {
	return RegisterFieldEqual(f, name, lens, defaultFieldEq[V](), rules...)
}

// RegisterFieldEqual registers a lens-backed typed field on f using a custom
// equality predicate eq for change detection and dirty tracking.
func RegisterFieldEqual[T any, V any](f *TypedForm[T], name string, lens rx.Lens[T, V], eq func(V, V) bool, rules ...FieldRule[V]) *TypedField[T, V] {
	if f == nil {
		return nil
	}
	var rulesCopy []FieldRule[V]
	if len(rules) > 0 {
		rulesCopy = make([]FieldRule[V], len(rules))
		copy(rulesCopy, rules)
	}
	tf := &TypedField[T, V]{
		form:    f,
		name:    name,
		errorID: "fw-err-" + name,
		lens:    lens,
		eq:      eq,
		initial: lens.Get(f.initial),
		field:   rx.FieldEqualScoped(f.ctx, f.store, lens, eq),
		err:     rx.New(""),
		touched: rx.New(false),
		rules:   rulesCopy,
	}

	f.mu.Lock()
	f.fields = append(f.fields, tf)
	if name != "" {
		f.byName[name] = tf
	}
	f.mu.Unlock()

	return tf
}

func defaultFieldEq[V any]() func(V, V) bool {
	var zero V
	switch any(zero).(type) {
	case string:
		return func(a, b V) bool { return any(a).(string) == any(b).(string) }
	case int:
		return func(a, b V) bool { return any(a).(int) == any(b).(int) }
	case int8:
		return func(a, b V) bool { return any(a).(int8) == any(b).(int8) }
	case int16:
		return func(a, b V) bool { return any(a).(int16) == any(b).(int16) }
	case int32:
		return func(a, b V) bool { return any(a).(int32) == any(b).(int32) }
	case int64:
		return func(a, b V) bool { return any(a).(int64) == any(b).(int64) }
	case uint:
		return func(a, b V) bool { return any(a).(uint) == any(b).(uint) }
	case uint8:
		return func(a, b V) bool { return any(a).(uint8) == any(b).(uint8) }
	case uint16:
		return func(a, b V) bool { return any(a).(uint16) == any(b).(uint16) }
	case uint32:
		return func(a, b V) bool { return any(a).(uint32) == any(b).(uint32) }
	case uint64:
		return func(a, b V) bool { return any(a).(uint64) == any(b).(uint64) }
	case uintptr:
		return func(a, b V) bool { return any(a).(uintptr) == any(b).(uintptr) }
	case float32:
		return func(a, b V) bool { return any(a).(float32) == any(b).(float32) }
	case float64:
		return func(a, b V) bool { return any(a).(float64) == any(b).(float64) }
	case bool:
		return func(a, b V) bool { return any(a).(bool) == any(b).(bool) }
	default:
		return nil
	}
}

// Name returns the registered field name.
func (tf *TypedField[T, V]) Name() string {
	if tf == nil {
		return ""
	}
	return tf.name
}

// ErrorID returns the stable DOM id ("fw-err-" + name) for aria-describedby.
func (tf *TypedField[T, V]) ErrorID() string {
	if tf == nil {
		return ""
	}
	return tf.errorID
}

// IsNil reports whether tf is nil or not registered on a form. It lets
// binders that accept an rx.Writable treat a nil field as "no binding".
func (tf *TypedField[T, V]) IsNil() bool {
	return tf == nil || tf.field == nil
}

// Get reads the current field value and subscribes t only to this field.
func (tf *TypedField[T, V]) Get(t *rx.Track) V {
	if tf == nil || tf.field == nil {
		var zero V
		return zero
	}
	return tf.field.Get(t)
}

// Peek reads the current field value without tracking dependencies.
func (tf *TypedField[T, V]) Peek() V {
	if tf == nil || tf.field == nil {
		var zero V
		return zero
	}
	return tf.field.Peek()
}

// Set updates the field value in the backing store, refreshes Dirty(), and
// re-validates automatically if the field has already been touched.
func (tf *TypedField[T, V]) Set(v V) {
	if tf == nil || tf.field == nil {
		return
	}
	tf.mu.Lock()
	tf.modified = true
	tf.parseErr = ""
	dropManual := tf.manualErr
	tf.manualErr = false
	tf.mu.Unlock()
	if dropManual {
		// The value is changing, so the hand-set error no longer describes it.
		tf.err.Set("")
	}

	tf.field.Set(v)
	tf.form.recomputeDirty()
	if tf.touched.Peek() {
		tf.Validate()
	}
}

// Error returns the reactive validation error message for this field.
func (tf *TypedField[T, V]) Error(t *rx.Track) string {
	if tf == nil {
		return ""
	}
	return tf.err.Get(t)
}

// IsTouched returns the reactive touched state for this field.
func (tf *TypedField[T, V]) IsTouched(t *rx.Track) bool {
	if tf == nil {
		return false
	}
	return tf.touched.Get(t)
}

// MarkTouched marks the field as touched. On the first touch, if no error is
// currently displayed, it runs validation so blur feedback appears immediately.
func (tf *TypedField[T, V]) MarkTouched() {
	if tf == nil {
		return
	}
	wasTouched := tf.touched.Peek()
	tf.touched.Set(true)
	if !wasTouched && tf.err.Peek() == "" {
		tf.Validate()
	}
}

// SetError explicitly sets the field's error message and updates form.Valid().
func (tf *TypedField[T, V]) SetError(msg string) {
	if tf == nil {
		return
	}
	tf.mu.Lock()
	tf.manualErr = msg != ""
	if tf.field != nil {
		tf.manualVal = tf.field.Peek()
	}
	tf.mu.Unlock()
	tf.err.Set(msg)
	tf.form.recomputeValid()
}

// Validate runs this field's validation rules (or surfaces an active adapter
// parse error), updates Error() and form.Valid(), and returns true if valid.
func (tf *TypedField[T, V]) Validate() bool {
	if tf == nil {
		return true
	}
	ok := tf.validateField()
	tf.form.recomputeValid()
	return ok
}

func (tf *TypedField[T, V]) fieldName() string { return tf.name }

func (tf *TypedField[T, V]) validateField() bool {
	tf.mu.Lock()
	pe := tf.parseErr
	manual := tf.manualErr
	manualVal := tf.manualVal
	tf.mu.Unlock()
	if pe != "" {
		tf.err.Set(pe)
		return false
	}
	if manual && tf.field != nil {
		// Why: a server or application error set by hand is not re-derived from
		// the rules, so a Validate call cannot silently clear it.
		if tf.eq != nil && tf.eq(tf.field.Peek(), manualVal) {
			return false
		}
		tf.mu.Lock()
		tf.manualErr = false
		tf.mu.Unlock()
	}
	val := tf.field.Peek()
	for _, r := range tf.rules {
		if r == nil {
			continue
		}
		if msg := r(val); msg != "" {
			tf.err.Set(msg)
			return false
		}
	}
	tf.err.Set("")
	return true
}

func (tf *TypedField[T, V]) markTouched() {
	tf.touched.Set(true)
}

func (tf *TypedField[T, V]) setError(msg string) {
	tf.err.Set(msg)
}

func (tf *TypedField[T, V]) getError() string {
	return tf.err.Peek()
}

func (tf *TypedField[T, V]) hasParseError() bool {
	tf.mu.Lock()
	pe := tf.parseErr
	tf.mu.Unlock()
	return pe != ""
}

func (tf *TypedField[T, V]) isDirty() bool {
	tf.mu.Lock()
	pe := tf.parseErr
	m := tf.modified
	tf.mu.Unlock()
	if pe != "" {
		return true
	}
	if tf.eq != nil {
		return !tf.eq(tf.field.Peek(), tf.initial)
	}
	return m
}

func (tf *TypedField[T, V]) setParseError(msg string) {
	tf.mu.Lock()
	tf.parseErr = msg
	tf.mu.Unlock()
	tf.err.Set(msg)
	tf.form.recomputeValid()
}

func (tf *TypedField[T, V]) addResetHook(fn func()) {
	tf.mu.Lock()
	tf.resetHooks = append(tf.resetHooks, fn)
	tf.mu.Unlock()
}

func (tf *TypedField[T, V]) resetField() {
	tf.mu.Lock()
	tf.parseErr = ""
	tf.modified = false
	tf.manualErr = false
	hooks := make([]func(), len(tf.resetHooks))
	copy(hooks, tf.resetHooks)
	tf.mu.Unlock()

	tf.err.Set("")
	tf.touched.Set(false)
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
}
