package validate

import (
	"context"
	"errors"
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
// and a Submit handler compatible with h.Submit. Its methods can be called from
// an effect that watches the form.
type TypedForm[T any] struct {
	opMu        sync.Mutex // serializes Validate, Reset and ApplyRPCError; taken by batchOp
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

// batchOp runs fn with mu held inside a batch of ctx's runtime. Effects woken
// by the signals fn writes run when the batch ends, after mu is released, so
// they can call methods that take mu again.
func batchOp(ctx context.Context, mu *sync.Mutex, fn func()) {
	rx.Batch(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		fn()
	})
}

// Validate runs all rules on all registered fields, updates error signals and
// Valid(), and returns true if every field is valid.
func (f *TypedForm[T]) Validate() bool {
	if f == nil {
		return true
	}
	var ok bool
	batchOp(f.ctx, &f.opMu, func() { ok = f.validateLocked() })
	return ok
}

func (f *TypedForm[T]) validateLocked() bool {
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
	batchOp(f.ctx, &f.opMu, f.resetLocked)
}

func (f *TypedForm[T]) resetLocked() {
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

	var applied bool
	batchOp(f.ctx, &f.opMu, func() { applied = f.applyFieldErrorsLocked(fieldErrs) })
	return applied
}

func (f *TypedForm[T]) applyFieldErrorsLocked(fieldErrs map[string]string) bool {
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
