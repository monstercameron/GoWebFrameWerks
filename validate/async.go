package validate

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// AsyncRule validates a field value asynchronously (for example, checking
// username uniqueness over RPC). It returns "" when valid or an error message
// when invalid, and should respect ctx cancellation when superseded by a newer
// check.
type AsyncRule func(ctx context.Context, value string) string

type asyncFieldState struct {
	rule       AsyncRule
	debounce   time.Duration
	hasDeb     bool
	gen        uint64
	timer      *time.Timer
	cancel     context.CancelFunc
	active     bool
	validating *rx.Signal[bool]
	err        *rx.Signal[string]
}

// AsyncValidator runs debounced asynchronous field validators, cancelling stale
// in-flight checks and exposing reactive per-field validating and error signals.
type AsyncValidator struct {
	mu            sync.Mutex // never held across signal writes or rule calls
	ctx           context.Context
	debounce      time.Duration
	fields        map[string]*asyncFieldState
	anyValidating *rx.Signal[bool]
	onResult      func(field, msg string)
	closed        bool
	stopCtx       func() bool
	// version is bumped under mu on every change to a field's active state, so
	// publish can detect a change that raced with its signal writes.
	version uint64
}

// NewAsyncValidator creates an AsyncValidator bound to ctx's lifetime with the
// given default debounce duration. When ctx is cancelled or its rx.Owner is
// disposed, all pending timers and in-flight checks are cancelled.
func NewAsyncValidator(ctx context.Context, debounce time.Duration) *AsyncValidator {
	if ctx == nil {
		ctx = context.Background()
	}
	if debounce < 0 {
		debounce = 0
	}
	v := &AsyncValidator{
		ctx:           ctx,
		debounce:      debounce,
		fields:        make(map[string]*asyncFieldState),
		anyValidating: rx.New(false),
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(v.Close)
	}
	if ctx.Done() != nil {
		v.stopCtx = context.AfterFunc(ctx, v.Close)
	}
	return v
}

func (v *AsyncValidator) ensureFieldLocked(field string) *asyncFieldState {
	if st, ok := v.fields[field]; ok {
		return st
	}
	st := &asyncFieldState{
		validating: rx.New(false),
		err:        rx.New(""),
	}
	v.fields[field] = st
	return st
}

func (v *AsyncValidator) hasActiveLocked() bool {
	for _, st := range v.fields {
		if st.active {
			return true
		}
	}
	return false
}

// Register binds rule to field using the validator's default debounce duration.
func (v *AsyncValidator) Register(field string, rule AsyncRule) {
	if v == nil || field == "" {
		return
	}
	v.mu.Lock()
	st := v.ensureFieldLocked(field)
	st.rule = rule
	st.hasDeb = false
	v.mu.Unlock()
}

// RegisterWithDebounce binds rule to field with a field-specific debounce duration.
func (v *AsyncValidator) RegisterWithDebounce(field string, debounce time.Duration, rule AsyncRule) {
	if v == nil || field == "" {
		return
	}
	if debounce < 0 {
		debounce = 0
	}
	v.mu.Lock()
	st := v.ensureFieldLocked(field)
	st.rule = rule
	st.debounce = debounce
	st.hasDeb = true
	v.mu.Unlock()
}

// HasRule reports whether field has a registered AsyncRule.
func (v *AsyncValidator) HasRule(field string) bool {
	if v == nil || field == "" {
		return false
	}
	v.mu.Lock()
	st := v.fields[field]
	has := st != nil && st.rule != nil
	v.mu.Unlock()
	return has
}

// validatingGetter returns a reactive Getter[bool] reporting whether field currently
// has a pending or in-flight async validation check.
func (v *AsyncValidator) validatingGetter(field string) rx.Getter[bool] {
	if v == nil {
		return func(*rx.Track) bool { return false }
	}
	v.mu.Lock()
	st := v.ensureFieldLocked(field)
	sig := st.validating
	v.mu.Unlock()
	return sig.Get
}

// anyValidatingGetter returns a reactive Getter[bool] reporting whether any field
// currently has a pending or in-flight async validation check.
func (v *AsyncValidator) anyValidatingGetter() rx.Getter[bool] {
	if v == nil {
		return func(*rx.Track) bool { return false }
	}
	return v.anyValidating.Get
}

// fieldErrorRead returns the reactive error signal populated by async validation for field.
func (v *AsyncValidator) fieldErrorRead(field string) rx.Read[string] {
	v.mu.Lock()
	st := v.ensureFieldLocked(field)
	sig := st.err
	v.mu.Unlock()
	return sig
}

// FieldError returns the error set by async validation for field and subscribes t.
func (v *AsyncValidator) FieldError(t *rx.Track, field string) string {
	if v == nil {
		return ""
	}
	return v.fieldErrorRead(field).Get(t)
}

// Check schedules an async validation for field with value, debouncing by the
// configured duration and cancelling any previous pending or in-flight check
// for field.
func (v *AsyncValidator) Check(field, value string) {
	if v == nil || field == "" {
		return
	}

	v.mu.Lock()
	if v.closed || v.ctx.Err() != nil {
		v.mu.Unlock()
		return
	}
	st := v.fields[field]
	if st == nil || st.rule == nil {
		v.mu.Unlock()
		return
	}

	st.gen++
	myGen := st.gen
	oldTimer := st.timer
	oldCancel := st.cancel
	st.timer = nil
	st.cancel = nil
	st.active = true
	v.version++

	rule := st.rule
	deb := v.debounce
	if st.hasDeb {
		deb = st.debounce
	}

	var (
		immediateCtx    context.Context
		immediateCancel context.CancelFunc
	)
	if deb > 0 {
		st.timer = time.AfterFunc(deb, func() {
			v.runCheck(field, st, myGen, rule, value, nil, nil)
		})
	} else {
		immediateCtx, immediateCancel = context.WithCancel(v.ctx)
		st.cancel = immediateCancel
	}
	v.mu.Unlock()

	if oldTimer != nil {
		oldTimer.Stop()
	}
	if oldCancel != nil {
		oldCancel()
	}

	v.publish(st)

	if deb == 0 {
		go v.runCheck(field, st, myGen, rule, value, immediateCtx, immediateCancel)
	}
}

func (v *AsyncValidator) runCheck(
	field string,
	st *asyncFieldState,
	myGen uint64,
	rule AsyncRule,
	value string,
	checkCtx context.Context,
	cancel context.CancelFunc,
) {
	if checkCtx == nil {
		v.mu.Lock()
		if v.closed || st.gen != myGen || v.ctx.Err() != nil {
			v.mu.Unlock()
			return
		}
		st.timer = nil
		checkCtx, cancel = context.WithCancel(v.ctx)
		st.cancel = cancel
		v.mu.Unlock()
	}

	msg := callAsyncRule(rule, checkCtx, value)
	ctxCancelled := checkCtx.Err() != nil
	if cancel != nil {
		cancel()
	}

	v.mu.Lock()
	if st.gen != myGen {
		// Superseded by a newer Check or Cancel; ignore stale result.
		v.mu.Unlock()
		return
	}
	cancelled := v.closed || ctxCancelled
	errSig := st.err
	onResult := v.onResult
	v.mu.Unlock()

	// Publish the result while the check still counts as active, so a
	// Form.Validate running in between sees the field as pending, not valid.
	if !cancelled {
		errSig.Set(msg)
		if onResult != nil {
			onResult(field, msg)
		}
	}

	v.mu.Lock()
	if st.gen != myGen {
		// A newer Check or Cancel ran while the result was published and now
		// owns the field's active and validating state.
		v.mu.Unlock()
		return
	}
	st.active = false
	st.cancel = nil
	v.version++
	v.mu.Unlock()
	v.publish(st)
}

// callAsyncRule runs rule and turns a panic into a failed check. Without this a
// bug in one rule would crash the process from the goroutine or timer that runs
// the check. The field then fails closed with a coded message.
func callAsyncRule(rule AsyncRule, ctx context.Context, value string) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = errcode.New(errcode.ConcPanic, "validate: async rule panicked", nil).Error()
		}
	}()
	return rule(ctx, value)
}

// publish writes st's validating flag and the validator-wide flag from the
// state it reads under mu. Signal writes run reactive effects, so they happen
// without the lock. A state change during the writes bumps version, and publish
// writes again until the state it read is still current, so a stale write can
// never leave Validating false while a newer check is in flight.
func (v *AsyncValidator) publish(st *asyncFieldState) {
	for {
		v.mu.Lock()
		ver := v.version
		active := st.active
		anyActive := v.hasActiveLocked()
		v.mu.Unlock()

		st.validating.Set(active)
		v.anyValidating.Set(anyActive)

		v.mu.Lock()
		current := v.version == ver
		v.mu.Unlock()
		if current {
			return
		}
	}
}

// hasPending reports whether any field still has a check that has not finished
// publishing its result.
func (v *AsyncValidator) hasPending() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.hasActiveLocked()
}

// Cancel cancels any pending or in-flight async check for field.
func (v *AsyncValidator) Cancel(field string) {
	if v == nil || field == "" {
		return
	}
	v.mu.Lock()
	st := v.fields[field]
	if st == nil {
		v.mu.Unlock()
		return
	}
	st.gen++
	oldTimer := st.timer
	oldCancel := st.cancel
	st.timer = nil
	st.cancel = nil
	st.active = false
	v.version++
	v.mu.Unlock()

	if oldTimer != nil {
		oldTimer.Stop()
	}
	if oldCancel != nil {
		oldCancel()
	}
	v.publish(st)
}

// CancelAll cancels all pending and in-flight async checks across all fields.
func (v *AsyncValidator) CancelAll() {
	if v == nil {
		return
	}
	type cleanupItem struct {
		timer  *time.Timer
		cancel context.CancelFunc
		st     *asyncFieldState
	}

	v.mu.Lock()
	items := make([]cleanupItem, 0, len(v.fields))
	for _, st := range v.fields {
		st.gen++
		items = append(items, cleanupItem{
			timer:  st.timer,
			cancel: st.cancel,
			st:     st,
		})
		st.timer = nil
		st.cancel = nil
		st.active = false
	}
	v.version++
	v.mu.Unlock()

	for _, it := range items {
		if it.timer != nil {
			it.timer.Stop()
		}
		if it.cancel != nil {
			it.cancel()
		}
	}
	for _, it := range items {
		v.publish(it.st)
	}
}

// Close permanently stops the AsyncValidator and cancels all pending and
// in-flight checks.
func (v *AsyncValidator) Close() {
	if v == nil {
		return
	}
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
	v.closed = true
	sc := v.stopCtx
	v.stopCtx = nil
	v.mu.Unlock()

	if sc != nil {
		sc()
	}
	v.CancelAll()
}
