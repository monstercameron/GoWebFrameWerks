package validate

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type typedFieldEntry interface {
	fieldName() string
	validateField() bool
	markTouched()
	setError(msg string)
	getError() string
	resetField()
	isDirty() bool
	hasParseError() bool
}

// TypedForm wraps a reactive *rx.Store[T] with lens-based typed fields,
// validation rules, dirty/submitting/valid state, reset, RPC error mapping,
// and a Submit handler compatible with h.Submit.
type TypedForm[T any] struct {
	opMu        sync.Mutex
	mu          sync.Mutex
	ctx         context.Context
	store       *rx.Store[T]
	initial     T
	eq          func(a, b T) bool
	fields      []typedFieldEntry
	byName      map[string]typedFieldEntry
	dirty       *rx.Signal[bool]
	submitting  *rx.Signal[bool]
	valid       *rx.Signal[bool]
	submitError *rx.Signal[string]
	inFlight    atomic.Bool
	runCancel   context.CancelFunc // guarded by mu; cancels the in-flight submission
}

// NewTypedForm creates a TypedForm[T] backed by rx.NewStoreEqual(initial, nil)
// so structs containing slices or maps work without requiring a comparable T.
func NewTypedForm[T any](ctx context.Context, initial T) *TypedForm[T] {
	return NewTypedFormEqual(ctx, initial, nil)
}

// NewTypedFormEqual creates a TypedForm[T] with a custom whole-record equality
// predicate eq used by the backing store and dirty tracking.
func NewTypedFormEqual[T any](ctx context.Context, initial T, eq func(a, b T) bool) *TypedForm[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	f := &TypedForm[T]{
		ctx:         ctx,
		store:       rx.NewStoreEqual(initial, eq),
		initial:     initial,
		eq:          eq,
		byName:      make(map[string]typedFieldEntry),
		dirty:       rx.New(false),
		submitting:  rx.New(false),
		valid:       rx.New(true),
		submitError: rx.New(""),
	}
	if owner, hasOwner := rx.OwnerFromContext(ctx); hasOwner {
		owner.OnCleanup(f.cancelRun)
		rx.WatchSync(ctx, func(t *rx.Track) {
			cur := f.store.Get(t)
			f.updateDirtyFromStore(cur)
		})
	}
	return f
}

// Store returns the backing *rx.Store[T].
func (f *TypedForm[T]) Store() *rx.Store[T] {
	if f == nil {
		return nil
	}
	return f.store
}

// Value reads the current typed record and tracks whole-store updates on t.
func (f *TypedForm[T]) Value(t *rx.Track) T {
	if f == nil || f.store == nil {
		var zero T
		return zero
	}
	return f.store.Get(t)
}

// Peek reads the current typed record without tracking dependencies.
func (f *TypedForm[T]) Peek() T {
	if f == nil || f.store == nil {
		var zero T
		return zero
	}
	return f.store.Peek()
}

// dirtyRead reports whether the form differs from its initial value.
func (f *TypedForm[T]) dirtyRead() rx.Read[bool] {
	if f == nil {
		return nil
	}
	return f.dirty
}

// submittingRead reports whether a Submit callback is currently executing.
func (f *TypedForm[T]) submittingRead() rx.Read[bool] {
	if f == nil {
		return nil
	}
	return f.submitting
}

// validRead reports whether all registered fields currently have zero errors.
func (f *TypedForm[T]) validRead() rx.Read[bool] {
	if f == nil {
		return nil
	}
	return f.valid
}

// SubmitError reports the latest non-field error returned by Submit.
func (f *TypedForm[T]) SubmitError(t *rx.Track) string {
	if f == nil {
		return ""
	}
	return f.submitError.Get(t)
}

func (f *TypedForm[T]) hasAnyParseError() bool {
	f.mu.Lock()
	entries := make([]typedFieldEntry, len(f.fields))
	copy(entries, f.fields)
	f.mu.Unlock()

	for _, e := range entries {
		if e.hasParseError() {
			return true
		}
	}
	return false
}

func (f *TypedForm[T]) updateDirtyFromStore(cur T) {
	if f.eq != nil {
		f.dirty.Set(!f.eq(cur, f.initial) || f.hasAnyParseError())
		return
	}
	f.recomputeDirty()
}

func (f *TypedForm[T]) recomputeDirty() {
	if f.eq != nil {
		f.dirty.Set(!f.eq(f.store.Peek(), f.initial) || f.hasAnyParseError())
		return
	}
	f.mu.Lock()
	entries := make([]typedFieldEntry, len(f.fields))
	copy(entries, f.fields)
	f.mu.Unlock()

	dirty := false
	for _, e := range entries {
		if e.isDirty() {
			dirty = true
			break
		}
	}
	f.dirty.Set(dirty)
}

func (f *TypedForm[T]) recomputeValid() bool {
	f.mu.Lock()
	entries := make([]typedFieldEntry, len(f.fields))
	copy(entries, f.fields)
	f.mu.Unlock()

	allValid := true
	for _, e := range entries {
		if e.getError() != "" {
			allValid = false
			break
		}
	}
	f.valid.Set(allValid)
	return allValid
}

// Validate runs all rules on all registered fields, updates error signals and
// Valid(), and returns true if every field is valid.
func (f *TypedForm[T]) Validate() bool {
	if f == nil {
		return true
	}
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	entries := make([]typedFieldEntry, len(f.fields))
	copy(entries, f.fields)
	f.mu.Unlock()

	allValid := true
	for _, e := range entries {
		if !e.validateField() {
			allValid = false
		}
	}
	f.valid.Set(allValid)
	return allValid
}

// Reset restores the store to initial, clears all field errors, parse errors,
// touched states, dirty state, and submit error, and resets Valid() to true.
func (f *TypedForm[T]) Reset() {
	if f == nil {
		return
	}
	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	entries := make([]typedFieldEntry, len(f.fields))
	copy(entries, f.fields)
	f.mu.Unlock()

	f.store.Set(f.initial)
	for _, e := range entries {
		e.resetField()
	}
	f.dirty.Set(false)
	f.submitError.Set("")
	f.valid.Set(true)
}

// ApplyRPCError inspects err for a structural FieldErrors() map[string]string
// method (without importing rpc) and maps matching field errors onto registered
// typed fields.
func (f *TypedForm[T]) ApplyRPCError(err error) {
	f.applyRPCError(err)
}

func (f *TypedForm[T]) applyRPCError(err error) bool {
	if f == nil || err == nil {
		return false
	}
	var provider interface{ FieldErrors() map[string]string }
	if !errors.As(err, &provider) {
		return false
	}
	fieldErrs := provider.FieldErrors()
	if len(fieldErrs) == 0 {
		return false
	}

	f.opMu.Lock()
	defer f.opMu.Unlock()

	f.mu.Lock()
	var targets []struct {
		entry typedFieldEntry
		msg   string
	}
	for name, msg := range fieldErrs {
		if msg == "" {
			continue
		}
		if e, ok := f.byName[name]; ok {
			targets = append(targets, struct {
				entry typedFieldEntry
				msg   string
			}{entry: e, msg: msg})
		}
	}
	f.mu.Unlock()

	if len(targets) == 0 {
		return false
	}
	for _, t := range targets {
		t.entry.setError(t.msg)
	}
	f.valid.Set(false)
	return true
}

// Submit returns a zero-argument handler ready for h.Submit(...). The handler
// synchronously ignores a call while a submission is in flight, clears
// SubmitError, marks all fields touched, and runs Validate(); an invalid form
// returns there. A valid form sets Submitting() to true and runs fn on its own
// goroutine, off the DOM event handler, with the current typed value. fn's
// context is not marked as inside an event handler. Submitting() stays true
// until fn returns. Returned field errors are mapped via ApplyRPCError, other
// errors land in SubmitError, and a panic is reported as FW-CONC-PANIC. The
// context fn receives is cancelled when the form's owner is disposed or when
// the context passed to Submit is cancelled.
func (f *TypedForm[T]) Submit(ctx context.Context, fn func(context.Context, T) error) func() {
	return func() {
		if f == nil || fn == nil {
			return
		}
		if !f.inFlight.CompareAndSwap(false, true) {
			return
		}

		submitCtx := ctx
		if submitCtx == nil {
			submitCtx = f.ctx
		}
		if submitCtx == nil {
			submitCtx = context.Background()
		}

		f.submitError.Set("")

		f.mu.Lock()
		entries := make([]typedFieldEntry, len(f.fields))
		copy(entries, f.fields)
		f.mu.Unlock()

		for _, e := range entries {
			e.markTouched()
		}
		if !f.Validate() {
			f.inFlight.Store(false)
			return
		}

		f.submitting.Set(true)
		workCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(submitCtx))
		f.setRunCancel(cancel)
		go f.runSubmit(workCtx, cancel, fn)
	}
}

// setRunCancel records the cancel function of the in-flight submission so the
// form's owner can cancel it on disposal. At most one submission runs at a time
// (guarded by inFlight), so a single slot is enough.
func (f *TypedForm[T]) setRunCancel(cancel context.CancelFunc) {
	f.mu.Lock()
	f.runCancel = cancel
	f.mu.Unlock()
}

// cancelRun cancels the in-flight submission, if any. It is registered as an
// owner cleanup once, in NewTypedFormEqual, and holds no lock while cancelling.
func (f *TypedForm[T]) cancelRun() {
	f.mu.Lock()
	cancel := f.runCancel
	f.runCancel = nil
	f.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runSubmit runs fn on its own goroutine, maps its error, and then releases
// submitting and the in-flight guard. A panic is recovered, reported as a
// FW-CONC-PANIC error on the form's owner and in SubmitError, and still resets
// the form. No lock is held while fn runs.
func (f *TypedForm[T]) runSubmit(ctx context.Context, cancel context.CancelFunc, fn func(context.Context, T) error) {
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			panicErr := errcode.FromPanic("panic in validate.TypedForm.Submit", rec)
			f.submitError.Set(panicErr.Error())
			if owner, ok := rx.OwnerFromContext(f.ctx); ok {
				owner.ReportError(panicErr)
			}
		}
		f.submitting.Set(false)
		f.inFlight.Store(false)
	}()
	if err := fn(ctx, f.store.Peek()); err != nil {
		if !f.applyRPCError(err) {
			f.submitError.Set(err.Error())
		}
	}
}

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
