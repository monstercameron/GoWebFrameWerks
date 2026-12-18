package rx

import (
	"context"
	"time"
)

// Not returns a reactive Getter[bool] that negates g.
// If g is nil, the returned getter always yields true.
func Not(g Getter[bool]) Getter[bool] {
	if g == nil {
		return func(_ *Track) bool { return true }
	}
	return func(t *Track) bool {
		return !g(t)
	}
}

// And returns a reactive Getter[bool] that evaluates getters in order with
// short-circuit logical AND semantics. With no getters, it yields true.
// Nil getters are treated as false.
func And(getters ...Getter[bool]) Getter[bool] {
	if len(getters) == 0 {
		return func(_ *Track) bool { return true }
	}
	gs := make([]Getter[bool], len(getters))
	copy(gs, getters)
	return func(t *Track) bool {
		for _, g := range gs {
			if g == nil || !g(t) {
				return false
			}
		}
		return true
	}
}

// Or returns a reactive Getter[bool] that evaluates getters in order with
// short-circuit logical OR semantics. With no getters, it yields false.
// Nil getters are treated as false.
func Or(getters ...Getter[bool]) Getter[bool] {
	if len(getters) == 0 {
		return func(_ *Track) bool { return false }
	}
	gs := make([]Getter[bool], len(getters))
	copy(gs, getters)
	return func(t *Track) bool {
		for _, g := range gs {
			if g != nil && g(t) {
				return true
			}
		}
		return false
	}
}

// Previous tracks g in an Owner-scoped WatchSync and returns a Getter[T] that
// yields the prior value of g (the zero value of T before the first change).
// Safe if g is nil or ctx has no active Owner.
func Previous[T any](ctx context.Context, g Getter[T]) Getter[T] {
	return PreviousEqual(ctx, g, nil)
}

// PreviousEqual tracks g in an Owner-scoped WatchSync and returns a Getter[T]
// that yields the prior value of g whenever g changes according to eq.
// If eq is nil, every reactive re-evaluation of g advances the previous value.
// Safe if g is nil or ctx has no active Owner.
func PreviousEqual[T any](ctx context.Context, g Getter[T], eq func(T, T) bool) Getter[T] {
	var zero T
	if g == nil {
		return func(_ *Track) T { return zero }
	}
	owner, ok := OwnerFromContext(ctx)
	if !ok || owner == nil || owner.Disposed() {
		return func(_ *Track) T { return zero }
	}

	prevSig := NewEqual(zero, eq)
	var (
		hasCurrent bool
		current    T
	)
	watchWithOwner(owner, func(t *Track) {
		next := g(t)
		if !hasCurrent {
			current = next
			hasCurrent = true
			return
		}
		if eq != nil && eq(current, next) {
			return
		}
		prev := current
		current = next
		prevSig.Set(prev)
	})

	return prevSig.Get
}

type afterCommitItem struct {
	ctx       context.Context
	owner     *Owner
	fn        func()
	cancelled bool
}

type afterCommitQueue struct {
	rt         *Runtime
	items      []*afterCommitItem
	prevHook   func()
	hasTrigger bool
	cleanedSet map[*Owner]bool
}

var (
	afterCommitMu     mutex
	afterCommitQueues map[*Runtime]*afterCommitQueue
)

func (q *afterCommitQueue) run() {
	rt := q.rt
	rt.mu.Lock()
	afterCommitMu.Lock()
	if afterCommitQueues[rt] != q {
		afterCommitMu.Unlock()
		rt.mu.Unlock()
		return
	}
	prev := q.prevHook
	if rt.mounting > 0 || rt.deferEffects {
		// Mount / effect-deferral is still in progress: preserve queued
		// AfterCommit callbacks until EndMount completes.
		afterCommitMu.Unlock()
		rt.mu.Unlock()
		if prev != nil {
			prev()
		}
		return
	}
	delete(afterCommitQueues, rt)
	rt.afterFlush = q.prevHook
	items := q.items
	q.items = nil
	q.prevHook = nil
	afterCommitMu.Unlock()
	rt.mu.Unlock()

	if prev != nil {
		prev()
	}
	for _, it := range items {
		if it.cancelled {
			continue
		}
		if it.owner != nil && it.owner.Disposed() {
			continue
		}
		if it.ctx != nil && it.ctx.Err() != nil {
			continue
		}
		it.fn()
	}
}

func cancelAfterCommitOwner(rt *Runtime, q *afterCommitQueue, o *Owner) {
	rt.mu.Lock()
	afterCommitMu.Lock()
	if afterCommitQueues[rt] != q {
		afterCommitMu.Unlock()
		rt.mu.Unlock()
		return
	}
	alive := 0
	for _, it := range q.items {
		if it.owner == o {
			it.cancelled = true
		}
		if !it.cancelled {
			alive++
		}
	}
	if alive == 0 {
		delete(afterCommitQueues, rt)
		rt.afterFlush = q.prevHook
		q.items = nil
		q.prevHook = nil
	}
	afterCommitMu.Unlock()
	rt.mu.Unlock()
}

// AfterCommit schedules fn to run once after the current reactive flush and
// post-flush DOM commit complete. If called while mounting or with deferred
// effects enabled, fn runs after EndMount finishes flushing. If called while
// the Runtime is already mounted and idle, fn runs immediately.
// AfterCommit never invokes fn if the owning Owner has been disposed or ctx
// has been cancelled.
func AfterCommit(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if hasOwner {
		if owner.Disposed() {
			return
		}
		if ctx != nil && ctx.Err() != nil {
			return
		}
	} else {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		fn()
		return
	}

	rt := owner.rt
	if rt == nil {
		if !owner.Disposed() {
			fn()
		}
		return
	}

	rt.mu.Lock()
	if owner.disposed.Load() {
		rt.mu.Unlock()
		return
	}
	deferMode := rt.mounting > 0 || rt.deferEffects
	inProgress := deferMode || rt.flushing || rt.evaluating > 0 || rt.batchDepth > 0
	hasWork := rt.queue.len() > 0 || len(rt.inbox) > 0
	if !inProgress && !hasWork {
		rt.mu.Unlock()
		if !owner.Disposed() && (ctx == nil || ctx.Err() == nil) {
			fn()
		}
		return
	}

	afterCommitMu.Lock()
	if afterCommitQueues == nil {
		afterCommitQueues = make(map[*Runtime]*afterCommitQueue)
	}
	q := afterCommitQueues[rt]
	if q == nil {
		q = &afterCommitQueue{
			rt:       rt,
			prevHook: rt.afterFlush,
		}
		afterCommitQueues[rt] = q
		rt.afterFlush = q.run
	}
	q.items = append(q.items, &afterCommitItem{
		ctx:   ctx,
		owner: owner,
		fn:    fn,
	})
	if deferMode {
		if q.cleanedSet == nil {
			q.cleanedSet = make(map[*Owner]bool)
		}
		if !q.cleanedSet[owner] {
			q.cleanedSet[owner] = true
			o := owner
			thisQ := q
			owner.cleanups = append(owner.cleanups, func() {
				cancelAfterCommitOwner(rt, thisQ, o)
			})
		}
	}
	if !q.hasTrigger && !rt.flushing {
		q.hasTrigger = true
		c := rt.allocCompLocked()
		c.rt = rt
		c.owner = owner
		c.ownerDepth = ^uint16(0)
		c.creationID = rt.nextCreationID()
		c.state = stateDirty
		c.runFn = func(_ *Track) {}
		if rt.deferEffects {
			rt.deferred = append(rt.deferred, c)
		} else {
			c.inQueue = true
			rt.queue.push(c)
		}
	}
	afterCommitMu.Unlock()

	if !inProgress && hasWork {
		defer rt.unlockAndNotify()
		rt.flushLocked()
		return
	}
	rt.mu.Unlock()
}

// Throttler rate-limits invocations of fn with leading-edge and trailing-edge
// semantics, automatically cancelling pending timers when its Owner disposes
// or its context is cancelled.
type Throttler struct {
	ctx      context.Context
	owner    *Owner
	interval time.Duration
	fn       func()

	mu       mutex
	timer    *time.Timer
	stopCtx  func() bool
	gen      uint64
	cooling  bool
	trailing bool
	disposed bool
}

// NewThrottler creates an Owner- and context-scoped leading+trailing Throttler
// that invokes fn at most once per interval d.
func NewThrottler(ctx context.Context, d time.Duration, fn func()) *Throttler {
	if ctx == nil {
		ctx = context.Background()
	}
	owner, hasOwner := OwnerFromContext(ctx)
	th := &Throttler{
		ctx:      ctx,
		owner:    owner,
		interval: d,
		fn:       fn,
	}
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		th.disposed = true
		return th
	}
	if hasOwner {
		owner.OnCleanup(th.dispose)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, th.dispose)
		th.mu.Lock()
		if th.disposed {
			th.mu.Unlock()
			sc()
			return th
		}
		th.stopCtx = sc
		th.mu.Unlock()
	}
	return th
}

func (th *Throttler) dispose() {
	if th == nil {
		return
	}
	th.mu.Lock()
	if th.disposed {
		th.mu.Unlock()
		return
	}
	th.disposed = true
	th.cooling = false
	th.trailing = false
	th.gen++
	t := th.timer
	th.timer = nil
	sc := th.stopCtx
	th.stopCtx = nil
	th.mu.Unlock()
	if t != nil {
		t.Stop()
	}
	if sc != nil {
		sc()
	}
}

func (th *Throttler) onCooldownEnd(gen uint64) {
	th.mu.Lock()
	if th.disposed || th.gen != gen {
		th.mu.Unlock()
		return
	}
	if (th.ctx != nil && th.ctx.Err() != nil) || (th.owner != nil && th.owner.Disposed()) {
		th.disposed = true
		th.cooling = false
		th.trailing = false
		th.gen++
		t := th.timer
		th.timer = nil
		sc := th.stopCtx
		th.stopCtx = nil
		th.mu.Unlock()
		if t != nil {
			t.Stop()
		}
		if sc != nil {
			sc()
		}
		return
	}
	if !th.trailing {
		th.cooling = false
		th.timer = nil
		th.mu.Unlock()
		return
	}
	th.trailing = false
	th.gen++
	nextGen := th.gen
	th.timer = time.AfterFunc(th.interval, func() {
		th.onCooldownEnd(nextGen)
	})
	fn := th.fn
	th.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Trigger invokes fn immediately on the leading edge if idle, or schedules a
// single trailing-edge invocation when the current interval expires.
func (th *Throttler) Trigger() {
	if th == nil || th.fn == nil {
		return
	}
	th.mu.Lock()
	if th.disposed {
		th.mu.Unlock()
		return
	}
	if (th.ctx != nil && th.ctx.Err() != nil) || (th.owner != nil && th.owner.Disposed()) {
		th.disposed = true
		th.cooling = false
		th.trailing = false
		th.gen++
		old := th.timer
		th.timer = nil
		sc := th.stopCtx
		th.stopCtx = nil
		th.mu.Unlock()
		if old != nil {
			old.Stop()
		}
		if sc != nil {
			sc()
		}
		return
	}
	if th.interval <= 0 {
		fn := th.fn
		th.mu.Unlock()
		fn()
		return
	}
	if th.cooling {
		th.trailing = true
		th.mu.Unlock()
		return
	}
	th.cooling = true
	th.trailing = false
	th.gen++
	myGen := th.gen
	th.timer = time.AfterFunc(th.interval, func() {
		th.onCooldownEnd(myGen)
	})
	fn := th.fn
	th.mu.Unlock()
	fn()
}

// Cancel cancels any pending trailing-edge invocation and resets the cooldown
// window without permanently disposing the Throttler.
func (th *Throttler) Cancel() {
	if th == nil {
		return
	}
	th.mu.Lock()
	th.gen++
	th.cooling = false
	th.trailing = false
	old := th.timer
	th.timer = nil
	th.mu.Unlock()
	if old != nil {
		old.Stop()
	}
}

// Timeout schedules fn to run once after duration d and returns a cancel
// function. The timer is automatically cancelled when ctx's Owner disposes
// or ctx is done.
func Timeout(ctx context.Context, d time.Duration, fn func()) func() {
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
	)

	cancel := func() {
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
		if t != nil {
			t.Stop()
		}
		if sc != nil {
			sc()
		}
	}

	if hasOwner {
		owner.OnCleanup(cancel)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, cancel)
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
		if sc != nil {
			sc()
		}
		return cancel
	}
	timer = time.AfterFunc(d, func() {
		mu.Lock()
		if done || ctx.Err() != nil || (hasOwner && owner.Disposed()) {
			done = true
			timer = nil
			sc := stopCtx
			stopCtx = nil
			mu.Unlock()
			if sc != nil {
				sc()
			}
			return
		}
		done = true
		timer = nil
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		if sc != nil {
			sc()
		}
		fn()
	})
	mu.Unlock()

	return cancel
}

// Interval invokes fn periodically every d (d > 0) and returns a cancel
// function. The ticker and goroutine exit cleanly when cancel is called,
// ctx's Owner disposes, or ctx is done.
func Interval(ctx context.Context, d time.Duration, fn func()) func() {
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
	)

	cancel := func() {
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
		if sc != nil {
			sc()
		}
	}

	if hasOwner {
		owner.OnCleanup(cancel)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, cancel)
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
		if sc != nil {
			sc()
		}
		return cancel
	}
	mu.Unlock()

	ticker := time.NewTicker(d)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				mu.Lock()
				isStopped := stopped || ctx.Err() != nil || (hasOwner && owner.Disposed())
				mu.Unlock()
				if isStopped {
					return
				}
				fn()
			}
		}
	}()

	return cancel
}

// Throttle returns an Owner- and context-scoped throttled trigger function
// with leading-edge and trailing-edge semantics.
func Throttle(ctx context.Context, d time.Duration, fn func()) func() {
	if fn == nil {
		return func() {}
	}
	th := NewThrottler(ctx, d, fn)
	return th.Trigger
}

// Debounce returns an Owner- and context-scoped debounced trigger function
// that coalesces rapid calls into a single invocation of fn after a quiet
// period of d. Pending timers are cancelled when ctx's Owner disposes or ctx
// is done.
func Debounce(ctx context.Context, d time.Duration, fn func()) func() {
	if fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if d < 0 {
		d = 0
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		return func() {}
	}

	var (
		mu       mutex
		timer    *time.Timer
		stopCtx  func() bool
		gen      uint64
		pending  bool
		disposed bool
	)

	dispose := func() {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return
		}
		disposed = true
		pending = false
		gen++
		t := timer
		timer = nil
		sc := stopCtx
		stopCtx = nil
		mu.Unlock()
		if t != nil {
			t.Stop()
		}
		if sc != nil {
			sc()
		}
	}

	if hasOwner {
		owner.OnCleanup(dispose)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, dispose)
		mu.Lock()
		if disposed {
			mu.Unlock()
			sc()
			return func() {}
		}
		stopCtx = sc
		mu.Unlock()
	}

	return func() {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return
		}
		if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
			disposed = true
			pending = false
			gen++
			old := timer
			timer = nil
			sc := stopCtx
			stopCtx = nil
			mu.Unlock()
			if old != nil {
				old.Stop()
			}
			if sc != nil {
				sc()
			}
			return
		}
		old := timer
		gen++
		myGen := gen
		pending = true
		timer = time.AfterFunc(d, func() {
			mu.Lock()
			if disposed || !pending || gen != myGen {
				mu.Unlock()
				return
			}
			if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
				disposed = true
				pending = false
				timer = nil
				sc := stopCtx
				stopCtx = nil
				mu.Unlock()
				if sc != nil {
					sc()
				}
				return
			}
			pending = false
			timer = nil
			mu.Unlock()
			fn()
		})
		mu.Unlock()
		if old != nil {
			old.Stop()
		}
	}
}
