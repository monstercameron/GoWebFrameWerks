package rx

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func isAncestorOwner(ancestor, o *Owner) bool {
	if ancestor == nil || o == nil {
		return false
	}
	for cur := o.parent; cur != nil; cur = cur.parent {
		if cur == ancestor {
			return true
		}
	}
	return false
}

// timerScope returns a child of owner whose disposal stops a timer, or nil when ctx has no
// owner. A timer that fires or is cancelled disposes its scope, which unlinks the scope from
// owner, so a long-lived owner holds one cleanup entry per live timer instead of one per timer
// it ever ran. Every use of the nil scope is a no-op.
func timerScope(owner *Owner, hasOwner bool) *Owner {
	if !hasOwner {
		return nil
	}
	return owner.NewChild()
}

// watchContextCancel registers fn to run if ctx cancels independently of owner.
// When ctx is an *ownerContext backed by owner (or an ancestor of owner) whose
// parent cannot cancel, owner.OnCleanup already handles disposal synchronously —
// avoiding owner.doneChan() allocation and the extra watcher goroutine that
// context.AfterFunc spawns for custom contexts.
func watchContextCancel(ctx context.Context, owner *Owner, fn func()) func() bool {
	if ctx == nil || fn == nil {
		return nil
	}
	for {
		var oc *ownerContext
		switch v := ctx.(type) {
		case *ownerContext:
			oc = v
		case *cancelOwnerContext:
			oc = &v.ownerContext
		}
		if oc == nil {
			break
		}
		if oc.owner == owner || isAncestorOwner(oc.owner, owner) {
			ctx = oc.parent
			if ctx == nil {
				return nil
			}
			continue
		}
		break
	}
	if ctx.Done() == nil {
		return nil
	}
	return context.AfterFunc(ctx, fn)
}

// After schedules fn to run once after duration d using time.AfterFunc.
// The timer is automatically cancelled when the Owner attached to ctx is
// disposed or when ctx is done. It is safe to pass a nil fn, a ctx without
// an Owner, or to call the returned cancel function multiple times.
// Once cancelled or disposed, fn will not be invoked.
//
// Cancel prevents fn from starting after it returns, but it does not wait for
// a call of fn that has already started. At most one call of fn is in flight
// at a time, and the callback runs outside the timer lock.
func After(ctx context.Context, d time.Duration, fn func()) (cancel func()) {
	if fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		return func() {}
	}
	if d < 0 {
		d = 0
	}

	var (
		mu      mutex
		done    bool
		timer   *time.Timer
		stopCtx func() bool
		scope   = timerScope(owner, hasOwner)
	)

	cancel = func() {
		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		done = true
		t := timer
		timer = nil
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		scope.Dispose()
		if t != nil {
			t.Stop()
		}
		if sc != nil {
			sc()
		}
	}

	scope.OnCleanup(cancel)
	if sc := watchContextCancel(ctx, owner, cancel); sc != nil {
		mu.Lock()
		if done {
			mu.Unlock()
			sc()
			return cancel
		}
		stopCtx = sc
		mu.Unlock()
	}

	mu.Lock()
	if done || ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		done = true
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		scope.Dispose()
		if sc != nil {
			sc()
		}
		return cancel
	}
	fire := func() {
		mu.Lock()
		run := !done && ctx.Err() == nil && !(hasOwner && owner.Disposed())
		done = true
		timer = nil
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		scope.Dispose()
		if sc != nil {
			sc()
		}
		if run {
			fn()
		}
	}
	if devhook.Enabled && devhook.TasksEnabled() {
		timer = devhook.AfterFunc(d, "timer", "after", fire)
	} else {
		timer = time.AfterFunc(d, fire)
	}
	mu.Unlock()

	return cancel
}

// Every invokes fn repeatedly, waiting d (d > 0) after each call of fn returns before the next
// call, until the returned cancel function is called, the Owner attached to ctx is disposed, or ctx is done.
// Disposing the Owner or cancelling ctx stops the ticker and exits the worker
// goroutine cleanly with zero leaks.
//
// The delay is measured from the end of fn, so calls never overlap or run back to back: a slow fn
// stretches the period instead of making the next call due immediately. Between calls the
// goroutine sleeps on a timer, which on js/wasm returns control to the browser's event loop, so
// chunked work driven by Every lets the page paint and handle input between chunks. A callback
// that needs wall-clock time must read it itself rather than count calls.
func Every(ctx context.Context, d time.Duration, fn func()) (cancel func()) {
	if fn == nil || d <= 0 {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		return func() {}
	}

	var (
		mu      mutex
		stopped bool
		stopCh  = make(chan struct{})
		stopCtx func() bool
		scope   = timerScope(owner, hasOwner)
	)

	cancel = func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		stopped = true
		close(stopCh)
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		scope.Dispose()
		if sc != nil {
			sc()
		}
	}

	scope.OnCleanup(cancel)
	if sc := watchContextCancel(ctx, owner, cancel); sc != nil {
		mu.Lock()
		if stopped {
			mu.Unlock()
			sc()
			return cancel
		}
		stopCtx = sc
		mu.Unlock()
	}

	mu.Lock()
	if stopped || ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		if !stopped {
			stopped = true
			close(stopCh)
		}
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		scope.Dispose()
		if sc != nil {
			sc()
		}
		return cancel
	}
	mu.Unlock()

	// A timer re-armed after fn returns, not a Ticker: a Ticker whose period is shorter than fn's
	// run time is already due when fn returns, so on js/wasm the scheduler would run the next call
	// at once and never hand control back to the browser's event loop.
	timer := time.NewTimer(d)
	go func() {
		defer timer.Stop()
		defer cancel()
		for {
			select {
			case <-stopCh:
				return
			case <-timer.C:
				mu.Lock()
				isStopped := stopped || ctx.Err() != nil || (hasOwner && owner.Disposed())
				mu.Unlock()
				if isStopped {
					return
				}
				fn()
				timer.Reset(d)
			}
		}
	}()

	return cancel
}

// Debouncer coalesces rapid Trigger calls into a single invocation of fn after
// a quiet period of d, automatically cancelling any pending timer when its
// Owner disposes or its context is cancelled. Cancel and Flush never wait for a
// call of fn that has already started; at most one call of fn is in flight.
type Debouncer struct {
	ctx   context.Context
	owner *Owner
	delay time.Duration
	fn    func()

	mu       mutex
	timer    *time.Timer
	stopCtx  func() bool
	gen      uint64
	pending  bool
	disposed bool
	// scope is a child of owner that exists only while timer is armed, so an idle Debouncer
	// holds nothing on its owner. It is guarded by mu.
	scope *Owner
}

// NewDebouncer creates an Owner- and context-scoped Debouncer that invokes fn
// after d has elapsed since the most recent Trigger call.
func NewDebouncer(ctx context.Context, d time.Duration, fn func()) *Debouncer {
	if ctx == nil {
		ctx = context.Background()
	}
	if d < 0 {
		d = 0
	}
	owner, hasOwner := OwnerFromContext(ctx)
	deb := &Debouncer{
		ctx:   ctx,
		owner: owner,
		delay: d,
		fn:    fn,
	}
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		deb.disposed = true
		return deb
	}
	if sc := watchContextCancel(ctx, owner, deb.dispose); sc != nil {
		deb.mu.Lock()
		if deb.disposed {
			deb.mu.Unlock()
			sc()
			return deb
		}
		deb.stopCtx = sc
		deb.mu.Unlock()
	}
	return deb
}

func (d *Debouncer) dispose() {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.disposed {
		d.mu.Unlock()
		return
	}
	d.disposed = true
	d.pending = false
	d.gen++
	t := d.timer
	d.timer = nil
	sc := d.stopCtx
	d.stopCtx = nil
	scope := d.scope
	d.scope = nil
	d.mu.Unlock()
	scope.Dispose()
	if t != nil {
		t.Stop()
	}
	if sc != nil {
		sc()
	}
}

// ownerGone runs when an armed timer's scope is disposed. The scope is also disposed by the
// timer itself when it fires or is cancelled, and that must not dispose the Debouncer.
func (d *Debouncer) ownerGone() {
	if d.owner.Disposed() {
		d.dispose()
	}
}

func (d *Debouncer) fire(gen uint64) {
	d.mu.Lock()
	if d.disposed || !d.pending || d.gen != gen {
		d.mu.Unlock()
		return
	}
	if (d.ctx != nil && d.ctx.Err() != nil) || (d.owner != nil && d.owner.Disposed()) {
		d.disposed = true
		d.pending = false
		t := d.timer
		d.timer = nil
		sc := d.stopCtx
		d.stopCtx = nil
		scope := d.scope
		d.scope = nil
		d.mu.Unlock()
		scope.Dispose()
		if t != nil {
			t.Stop()
		}
		if sc != nil {
			sc()
		}
		return
	}
	d.pending = false
	d.timer = nil
	fn := d.fn
	scope := d.scope
	d.scope = nil
	d.mu.Unlock()
	scope.Dispose()
	if fn != nil {
		fn()
	}
}

// Trigger resets the debounce timer to invoke fn after d. It is a no-op if
// the Debouncer's Owner has disposed, its context is done, or fn is nil.
func (d *Debouncer) Trigger() {
	if d == nil || d.fn == nil {
		return
	}
	d.mu.Lock()
	if d.disposed {
		d.mu.Unlock()
		return
	}
	if (d.ctx != nil && d.ctx.Err() != nil) || (d.owner != nil && d.owner.Disposed()) {
		d.disposed = true
		d.pending = false
		d.gen++
		old := d.timer
		d.timer = nil
		sc := d.stopCtx
		d.stopCtx = nil
		scope := d.scope
		d.scope = nil
		d.mu.Unlock()
		scope.Dispose()
		if old != nil {
			old.Stop()
		}
		if sc != nil {
			sc()
		}
		return
	}
	old := d.timer
	d.gen++
	myGen := d.gen
	d.pending = true
	fire := func() {
		d.fire(myGen)
	}
	if devhook.Enabled && devhook.TasksEnabled() {
		d.timer = devhook.AfterFunc(d.delay, "timer", "debounce", fire)
	} else {
		d.timer = time.AfterFunc(d.delay, fire)
	}
	var armed *Owner
	if old == nil {
		armed = timerScope(d.owner, d.owner != nil)
		d.scope = armed
	}
	d.mu.Unlock()
	// Registered outside mu: a scope whose owner already disposed runs ownerGone at once.
	if armed != nil {
		armed.OnCleanup(d.ownerGone)
	}
	if old != nil {
		old.Stop()
	}
}

// Flush cancels any pending debounce timer and invokes fn synchronously if a
// trigger was pending. It returns true if fn was invoked, or false otherwise.
func (d *Debouncer) Flush() bool {
	if d == nil || d.fn == nil {
		return false
	}
	d.mu.Lock()
	if d.disposed || !d.pending {
		d.mu.Unlock()
		return false
	}
	if (d.ctx != nil && d.ctx.Err() != nil) || (d.owner != nil && d.owner.Disposed()) {
		d.disposed = true
		d.pending = false
		d.gen++
		old := d.timer
		d.timer = nil
		sc := d.stopCtx
		d.stopCtx = nil
		scope := d.scope
		d.scope = nil
		d.mu.Unlock()
		scope.Dispose()
		if old != nil {
			old.Stop()
		}
		if sc != nil {
			sc()
		}
		return false
	}
	d.gen++
	d.pending = false
	old := d.timer
	d.timer = nil
	fn := d.fn
	scope := d.scope
	d.scope = nil
	d.mu.Unlock()
	scope.Dispose()
	if old != nil {
		old.Stop()
	}
	fn()
	return true
}

// Cancel cancels any pending debounce timer without invoking fn. A call of fn
// that has already started keeps running; Cancel does not wait for it.
// Subsequent Trigger calls remain active until the Owner disposes or ctx is done.
func (d *Debouncer) Cancel() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.gen++
	d.pending = false
	old := d.timer
	d.timer = nil
	scope := d.scope
	d.scope = nil
	d.mu.Unlock()
	scope.Dispose()
	if old != nil {
		old.Stop()
	}
}

// Pending reports whether a debounced invocation is currently scheduled.
func (d *Debouncer) Pending() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	p := d.pending && !d.disposed
	d.mu.Unlock()
	return p
}
