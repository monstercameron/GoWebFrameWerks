package validate

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Form manages reactive per-field value, touched, and error signals for T.
type Form[T any] struct {
	opMu       sync.Mutex // serializes SetField, TouchField, Validate, Reset, ApplyRPCError
	mu         sync.Mutex // protects fields, order, crossRules, async, and fieldState.dirty (never held across signal writes)
	ctx        context.Context
	initial    T
	schema     *Schema[T]
	fields     map[string]*fieldState
	order      []string
	crossRules []crossRule
	async      *AsyncValidator
	valid      *rx.Signal[bool]
	// unmapped holds ApplyRPCError messages for names that are not fields of
	// the form. They live here, not in fields, so a server response cannot add
	// fields to the form, and they are still readable through FieldError.
	unmapped map[string]*rx.Signal[string]
}

// NewForm creates a reactive Form[T] seeded from initial and validated by schema.
func NewForm[T any](ctx context.Context, initial T, schema *Schema[T]) *Form[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	f := &Form[T]{
		ctx:     ctx,
		initial: initial,
		schema:  schema,
		fields:  make(map[string]*fieldState),
		valid:   rx.New(true),
	}
	if schema != nil {
		for _, r := range schema.rules {
			if r.name == "" {
				continue
			}
			if _, exists := f.fields[r.name]; exists {
				continue
			}
			initVal := ""
			if r.initialString != nil {
				initVal = r.initialString(initial)
			}
			f.fields[r.name] = &fieldState{
				value:   rx.New(initVal),
				err:     rx.New(""),
				touched: rx.New(false),
				initial: initVal,
			}
			f.order = append(f.order, r.name)
		}
	}
	return f
}

func (f *Form[T]) ensureAsyncLocked() *AsyncValidator {
	if f.async == nil {
		av := NewAsyncValidator(f.ctx, 0)
		av.onResult = f.applyAsyncResult
		f.async = av
	}
	return f.async
}

func (f *Form[T]) applyAsyncResult(field, msg string) {
	batchOp(f.ctx, &f.opMu, func() { f.applyAsyncResultLocked(field, msg) })
}

func (f *Form[T]) applyAsyncResultLocked(field, msg string) {
	f.mu.Lock()
	fs := f.ensureFieldLocked(field)
	fs.asyncErr = msg
	shown := shownErrorLocked(fs)
	allValid := !f.anyErrorLocked()
	f.mu.Unlock()

	fs.err.Set(shown)
	f.valid.Set(allValid)
}

// anyErrorLocked reports whether any field or unmapped server name currently
// holds an error. Callers hold Form.mu.
func (f *Form[T]) anyErrorLocked() bool {
	for _, fs := range f.fields {
		if fs.syncErr != "" || fs.serverErr != "" || fs.asyncErr != "" {
			return true
		}
	}
	for _, sig := range f.unmapped {
		if sig.Peek() != "" {
			return true
		}
	}
	return false
}

// AddCrossRule attaches a cross-field validator function to field. During
// Form.Validate, fn receives field's current string value and a lookup function
// returning any other field's current string value.
func (f *Form[T]) AddCrossRule(field string, fn func(value string, get func(other string) string) string) {
	if f == nil || field == "" || fn == nil {
		return
	}
	f.mu.Lock()
	f.ensureFieldLocked(field)
	f.crossRules = append(f.crossRules, crossRule{field: field, fn: fn})
	f.mu.Unlock()
}

// EqualsField attaches a cross-field validation rule ensuring field equals
// otherField (for example, password confirmation).
func (f *Form[T]) EqualsField(field, otherField, msg string) {
	f.AddCrossRule(field, func(value string, get func(other string) string) string {
		if value != get(otherField) {
			return msg
		}
		return ""
	})
}

// AddAsyncRule registers a debounced asynchronous validator for field.
// Subsequent calls to SetField for field automatically schedule debounced
// checks, cancelling any stale in-flight check.
func (f *Form[T]) AddAsyncRule(field string, debounce time.Duration, rule AsyncRule) {
	if f == nil || field == "" || rule == nil {
		return
	}
	f.mu.Lock()
	f.ensureFieldLocked(field)
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	av.RegisterWithDebounce(field, debounce, rule)
}

// validatingGetter returns a reactive Getter[bool] reporting whether field currently
// has a pending or in-flight async validation check.
func (f *Form[T]) validatingGetter(field string) rx.Getter[bool] {
	if f == nil {
		return func(*rx.Track) bool { return false }
	}
	f.mu.Lock()
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	return rx.At(av.IsValidating, field)
}

// anyValidatingGetter returns a reactive Getter[bool] reporting whether any field in
// the form currently has a pending or in-flight async validation check.
func (f *Form[T]) anyValidatingGetter() rx.Getter[bool] {
	if f == nil {
		return func(*rx.Track) bool { return false }
	}
	f.mu.Lock()
	av := f.ensureAsyncLocked()
	f.mu.Unlock()
	return av.IsAnyValidating
}

// ValidateFieldAsync manually triggers async validation for field using its
// current value.
func (f *Form[T]) ValidateFieldAsync(field string) {
	if f == nil || field == "" {
		return
	}
	f.mu.Lock()
	fs := f.fields[field]
	av := f.async
	f.mu.Unlock()
	if av == nil || !av.HasRule(field) {
		return
	}
	var val string
	if fs != nil {
		val = fs.value.Peek()
	}
	av.Check(field, val)
}

func (f *Form[T]) ensureFieldLocked(name string) *fieldState {
	if fs, ok := f.fields[name]; ok {
		return fs
	}
	fs := &fieldState{
		value:   rx.New(""),
		err:     rx.New(""),
		touched: rx.New(false),
	}
	// A name read through FieldError before it became a field already has an
	// error signal; reuse it so the earlier reader keeps receiving updates.
	if sig, ok := f.unmapped[name]; ok {
		fs.err = sig
		fs.serverErr = sig.Peek()
		delete(f.unmapped, name)
	}
	f.fields[name] = fs
	f.order = append(f.order, name)
	return fs
}

// unmappedLocked returns the error signal for a server-reported name that is
// not a field, creating it on first use. Callers hold Form.mu.
func (f *Form[T]) unmappedLocked(name string) *rx.Signal[string] {
	if sig, ok := f.unmapped[name]; ok {
		return sig
	}
	if f.unmapped == nil {
		f.unmapped = make(map[string]*rx.Signal[string])
	}
	sig := rx.New("")
	f.unmapped[name] = sig
	return sig
}

// fieldValueRead returns the reactive string value signal for name.
func (f *Form[T]) fieldValueRead(name string) rx.Read[string] {
	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	f.mu.Unlock()
	return fs.value
}

// FieldValue returns the reactive string value signal for name.
func (f *Form[T]) FieldValue(t *rx.Track, name string) string {
	return f.fieldValueRead(name).Get(t)
}

// fieldErrorRead returns the reactive error message signal for name.
//
// For a name that is not a field, it returns the signal that ApplyRPCError
// writes, without adding a field to the form.
func (f *Form[T]) fieldErrorRead(name string) rx.Read[string] {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fs, ok := f.fields[name]; ok {
		return fs.err
	}
	return f.unmappedLocked(name)
}

// FieldError returns the reactive error message signal for name.
//
// For a name that is not a field, it returns the signal that ApplyRPCError
// writes, without adding a field to the form.
func (f *Form[T]) FieldError(t *rx.Track, name string) string {
	return f.fieldErrorRead(name).Get(t)
}

// FieldErrorWith returns a field's stored validation message resolved at
// display time. Rules store message keys (for example Required("form.required")),
// and resolve maps each key to text for the current locale. resolve receives
// the same tracked read t, so a locale signal it reads (for example through
// i18n.BindT or i18n.Locale) updates the message in place after a language
// switch, without validating the field again. A nil resolve returns the stored
// message unchanged.
func (f *Form[T]) FieldErrorWith(t *rx.Track, name string, resolve func(t *rx.Track, msg string) string) string {
	msg := f.FieldError(t, name)
	if msg == "" || resolve == nil {
		return msg
	}
	return resolve(t, msg)
}

// fieldTouchedRead returns the reactive touched-state signal for name.
func (f *Form[T]) fieldTouchedRead(name string) rx.Read[bool] {
	f.mu.Lock()
	fs := f.ensureFieldLocked(name)
	f.mu.Unlock()
	return fs.touched
}

// IsFieldTouched returns the reactive touched-state signal for name.
func (f *Form[T]) IsFieldTouched(t *rx.Track, name string) bool {
	return f.fieldTouchedRead(name).Get(t)
}

// SetField updates the field's value signal and marks it as modified. If an
// AsyncRule is registered for name, a debounced async validation check is
// scheduled automatically.
func (f *Form[T]) SetField(name, value string) {
	var av *AsyncValidator
	batchOp(f.ctx, &f.opMu, func() {
		f.mu.Lock()
		fs := f.ensureFieldLocked(name)
		fs.dirty = true
		av = f.async
		f.mu.Unlock()
		fs.value.Set(value)
	})

	if av != nil && av.HasRule(name) {
		av.Check(name, value)
	}
}

// TouchField marks the named field as touched.
func (f *Form[T]) TouchField(name string) {
	batchOp(f.ctx, &f.opMu, func() {
		f.mu.Lock()
		fs := f.ensureFieldLocked(name)
		f.mu.Unlock()
		fs.touched.Set(true)
	})
}

// IsValid returns whether the form currently has zero validation errors.
func (f *Form[T]) IsValid(t *rx.Track) bool {
	return f.valid.Get(t)
}

type fieldSnapshot struct {
	fs    *fieldState
	dirty bool
}

// Validate runs all schema and cross-field rules against current field values,
// updates all field error signals, and returns true if the form is valid.
//
// Async-rule results are kept: a field whose last async check failed stays
// invalid until its value is rechecked and passes. Validate returns false while
// any async check is still pending, because a pending check has not yet
// vouched for the current value; the field error signals still update.
func (f *Form[T]) Validate() bool {
	var ok bool
	batchOp(f.ctx, &f.opMu, func() { ok = f.validateLocked() })
	return ok
}

func (f *Form[T]) validateLocked() bool {
	f.mu.Lock()
	schema := f.schema
	initial := f.initial
	snapshot := make(map[string]fieldSnapshot, len(f.fields))
	for k, v := range f.fields {
		snapshot[k] = fieldSnapshot{fs: v, dirty: v.dirty}
	}
	crossRules := make([]crossRule, len(f.crossRules))
	copy(crossRules, f.crossRules)
	av := f.async
	unmappedSigs := make([]*rx.Signal[string], 0, len(f.unmapped))
	for _, sig := range f.unmapped {
		unmappedSigs = append(unmappedSigs, sig)
	}
	f.mu.Unlock()

	lookup := func(field string) string {
		if snap, ok := snapshot[field]; ok {
			return snap.fs.value.Peek()
		}
		return ""
	}

	errs := make(map[string]string, len(snapshot))
	if schema != nil {
		for _, r := range schema.rules {
			if r.name == "" {
				continue
			}
			if _, already := errs[r.name]; already {
				continue
			}
			snap, exists := snapshot[r.name]
			var msg string
			if r.validateCross != nil {
				msg = r.validateCross(lookup(r.name), lookup)
			} else if exists && snap.dirty && r.validateString != nil {
				msg = r.validateString(snap.fs.value.Peek())
			} else if r.validateTyped != nil {
				msg = r.validateTyped(initial)
			}
			if msg != "" {
				errs[r.name] = msg
			}
		}
	}

	for _, cr := range crossRules {
		if _, already := errs[cr.field]; already {
			continue
		}
		if msg := cr.fn(lookup(cr.field), lookup); msg != "" {
			errs[cr.field] = msg
		}
	}

	// opMu is held, so no async result can change asyncErr while this runs.
	// A local validation pass replaces the last server response, so server
	// errors for fields and unmapped names are cleared here.
	allValid := len(errs) == 0 && !(av != nil && av.hasPending())
	for name, snap := range snapshot {
		fs := snap.fs
		fs.syncErr = errs[name]
		fs.serverErr = ""
		if fs.asyncErr != "" {
			allValid = false
		}
		fs.err.Set(shownErrorLocked(fs))
	}
	for _, sig := range unmappedSigs {
		sig.Set("")
	}
	f.valid.Set(allValid)
	return allValid
}

// Reset restores all fields to their initial values, cancels any in-flight
// async checks, and clears touched and error states.
func (f *Form[T]) Reset() {
	batchOp(f.ctx, &f.opMu, f.resetLocked)
}

func (f *Form[T]) resetLocked() {
	f.mu.Lock()
	snapshot := make([]*fieldState, 0, len(f.fields))
	for _, fs := range f.fields {
		fs.dirty = false
		fs.syncErr = ""
		fs.serverErr = ""
		fs.asyncErr = ""
		snapshot = append(snapshot, fs)
	}
	unmappedSigs := make([]*rx.Signal[string], 0, len(f.unmapped))
	for _, sig := range f.unmapped {
		unmappedSigs = append(unmappedSigs, sig)
	}
	av := f.async
	f.mu.Unlock()

	if av != nil {
		av.CancelAll()
	}

	for _, fs := range snapshot {
		fs.value.Set(fs.initial)
		fs.err.Set("")
		fs.touched.Set(false)
	}
	for _, sig := range unmappedSigs {
		sig.Set("")
	}
	f.valid.Set(true)
}

// applyErrWrite is one error-signal update that ApplyRPCError performs after
// releasing Form.mu, because signal writes can run reactive effects.
type applyErrWrite struct {
	sig *rx.Signal[string]
	msg string
}

// ApplyRPCError inspects err for a structural FieldErrors() map[string]string
// method (without importing rpc) and applies the returned field errors to the
// form. Each structured response replaces the previous server errors, so fields
// and names the new response no longer reports are cleared. Empty messages are
// ignored. A name that is not a field is not added to the form; its message is
// readable through FieldError. Valid is false while any error is set.
func (f *Form[T]) ApplyRPCError(err error) {
	if err == nil {
		return
	}
	var provider interface{ FieldErrors() map[string]string }
	if !errors.As(err, &provider) {
		return
	}
	fieldErrs := provider.FieldErrors()
	batchOp(f.ctx, &f.opMu, func() { f.applyFieldErrorsLocked(fieldErrs) })
}

func (f *Form[T]) applyFieldErrorsLocked(fieldErrs map[string]string) {
	f.mu.Lock()
	for _, fs := range f.fields {
		fs.serverErr = ""
	}
	for name, msg := range fieldErrs {
		if fs, ok := f.fields[name]; ok && msg != "" {
			fs.serverErr = msg
		}
	}
	// allValid is computed from the messages being written, not from the
	// signals, which still hold the previous response until the writes below.
	allValid := true
	writes := make([]applyErrWrite, 0, len(f.fields)+len(f.unmapped)+len(fieldErrs))
	for _, fs := range f.fields {
		msg := shownErrorLocked(fs)
		if fs.syncErr != "" || fs.asyncErr != "" || msg != "" {
			allValid = false
		}
		writes = append(writes, applyErrWrite{sig: fs.err, msg: msg})
	}
	for _, sig := range f.unmapped {
		writes = append(writes, applyErrWrite{sig: sig, msg: ""})
	}
	for name, msg := range fieldErrs {
		if _, isField := f.fields[name]; isField || msg == "" {
			continue
		}
		sig := f.unmappedLocked(name)
		writes = append(writes, applyErrWrite{sig: sig, msg: msg})
		allValid = false
	}
	f.mu.Unlock()

	for _, w := range writes {
		w.sig.Set(w.msg)
	}
	f.valid.Set(allValid)
}
