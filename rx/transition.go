package rx

import (
	"context"
	"time"
)

type transitionContextKey struct{}

var (
	rootTransitionsMu mutex
	rootTransitions   map[*Owner]*TransitionController
)

type transitionItem struct {
	callCtx   context.Context
	callOwner *Owner
	fn        func()
	cancelFn  func(stale func() bool)
	cancelGen uint64
}

// TransitionController coordinates low-priority batched transitions and
// deferred value updates within an Owner or context scope.
type TransitionController struct {
	ctx        context.Context
	owner      *Owner
	pendingSig *Signal[bool]

	cancelGen      atomicUint64
	disposedAtomic atomicBool

	mu                   mutex
	queue                []transitionItem
	runBuf               []transitionItem
	hasMainPending       bool
	flushing             bool
	activeWork           int
	timer                *time.Timer
	flushFn              func()
	stopCtx              func() bool
	disposed             bool
	publishing           bool
	lastPublishedPending bool
}

func rootOwner(o *Owner) *Owner {
	if o == nil {
		return nil
	}
	cur := o
	for cur.parent != nil {
		cur = cur.parent
	}
	return cur
}

func newTransitionController(ctx context.Context, owner *Owner) *TransitionController {
	tc := &TransitionController{
		ctx:        ctx,
		owner:      owner,
		pendingSig: New(false),
	}
	if ctx != nil && ctx.Err() != nil {
		tc.disposed = true
		tc.disposedAtomic.Store(true)
		return tc
	}
	if owner != nil {
		if owner.Disposed() {
			tc.disposed = true
			tc.disposedAtomic.Store(true)
			return tc
		}
		owner.OnCleanup(tc.dispose)
	}
	if sc := watchContextCancel(ctx, owner, tc.dispose); sc != nil {
		tc.mu.Lock()
		if tc.disposed {
			tc.mu.Unlock()
			sc()
			return tc
		}
		tc.stopCtx = sc
		tc.mu.Unlock()
	}
	return tc
}

// WithTransitions attaches a dedicated TransitionController to ctx scoped to
// ctx's Owner (or context cancellation if no Owner is attached). Nested
// components can call WithTransitions to isolate IsPending indicators.
func WithTransitions(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	owner, _ := OwnerFromContext(ctx)
	tc := newTransitionController(ctx, owner)
	return context.WithValue(ctx, transitionContextKey{}, tc)
}

func getOrCreateTransitionController(ctx context.Context) *TransitionController {
	if ctx == nil {
		return nil
	}
	if tc, ok := ctx.Value(transitionContextKey{}).(*TransitionController); ok && tc != nil {
		return tc
	}
	owner, ok := OwnerFromContext(ctx)
	if !ok || owner == nil {
		return nil
	}
	root := rootOwner(owner)
	if root.Disposed() {
		return nil
	}

	rootTransitionsMu.Lock()
	if existing, ok := rootTransitions[root]; ok {
		rootTransitionsMu.Unlock()
		return existing
	}
	if rootTransitions == nil {
		rootTransitions = make(map[*Owner]*TransitionController)
	}
	tc := &TransitionController{
		ctx:        nil,
		owner:      root,
		pendingSig: New(false),
	}
	rootTransitions[root] = tc
	rootTransitionsMu.Unlock()

	root.OnCleanup(func() {
		rootTransitionsMu.Lock()
		delete(rootTransitions, root)
		rootTransitionsMu.Unlock()
		tc.dispose()
	})
	return tc
}

func (tc *TransitionController) isDisposed() bool {
	if tc == nil {
		return true
	}
	return tc.disposedAtomic.Load() ||
		(tc.owner != nil && tc.owner.Disposed()) ||
		(tc.ctx != nil && tc.ctx.Err() != nil)
}

func (tc *TransitionController) dispose() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	if tc.disposed {
		tc.mu.Unlock()
		return
	}
	tc.disposed = true
	tc.disposedAtomic.Store(true)
	tc.cancelGen.Add(1)
	clear(tc.queue)
	tc.queue = nil
	tc.hasMainPending = false
	tc.activeWork = 0
	t := tc.timer
	tc.timer = nil
	sc := tc.stopCtx
	tc.stopCtx = nil
	tc.mu.Unlock()

	if t != nil {
		t.Stop()
	}
	if sc != nil {
		sc()
	}
	tc.flushPending()
}

func (tc *TransitionController) adjustWork(delta int) bool {
	if tc == nil || delta == 0 {
		return false
	}
	tc.mu.Lock()
	if tc.disposed {
		tc.mu.Unlock()
		return false
	}
	tc.activeWork += delta
	if tc.activeWork < 0 {
		tc.activeWork = 0
	}
	tc.mu.Unlock()
	return true
}

func (tc *TransitionController) armTimerLocked() {
	if tc.disposed || tc.flushing || tc.publishing || tc.timer != nil || len(tc.queue) == 0 {
		return
	}
	if tc.flushFn == nil {
		tc.flushFn = tc.flush
	}
	tc.timer = time.AfterFunc(0, tc.flushFn)
}

func (tc *TransitionController) flushPending() {
	for {
		tc.mu.Lock()
		if tc.publishing {
			tc.mu.Unlock()
			return
		}
		want := !tc.disposed && tc.activeWork > 0
		if want == tc.lastPublishedPending {
			tc.armTimerLocked()
			tc.mu.Unlock()
			return
		}
		tc.publishing = true
		tc.lastPublishedPending = want
		tc.mu.Unlock()

		tc.publishPending(want)
	}
}

// publishPending sets the pending signal for the flush loop. The publishing flag is
// cleared on the way out even when a subscriber panics; otherwise the controller would
// never arm its timer or publish again.
func (tc *TransitionController) publishPending(want bool) {
	defer tc.clearPublishing()
	if tc.pendingSig != nil {
		tc.pendingSig.Set(want)
	}
}

func (tc *TransitionController) clearPublishing() {
	tc.mu.Lock()
	tc.publishing = false
	tc.mu.Unlock()
}

// IsPending returns a reactive Read[bool] indicating whether any transition or
// deferred update is currently queued or running on this controller.
func (tc *TransitionController) IsPending() Read[bool] {
	if tc == nil || tc.pendingSig == nil {
		return Const(false)
	}
	return tc.pendingSig
}

// Transition queues fn to run as a low-priority batched update on this
// controller. Every non-nil callback runs exactly once unless this controller's
// owning scope is disposed before it runs. Callbacks queued before a flush
// execute in call order inside a single reactive Batch, and IsPending stays
// true until the last queued callback has finished.
func (tc *TransitionController) Transition(fn func()) {
	if tc == nil || fn == nil {
		return
	}
	tc.enqueue(tc.ctx, tc.owner, fn, nil)
}

// TransitionCancellable queues fn as a low-priority batched update on this
// controller and passes a stale predicate that returns true once a newer
// TransitionCancellable on the same controller supersedes it or the owning
// scope is disposed. A superseded queued TransitionCancellable is skipped;
// non-cancellable Transition callbacks queued on the same controller are never
// cancelled by TransitionCancellable.
func (tc *TransitionController) TransitionCancellable(fn func(stale func() bool)) {
	if tc == nil || fn == nil {
		return
	}
	tc.enqueue(tc.ctx, tc.owner, nil, fn)
}

func (tc *TransitionController) enqueue(callCtx context.Context, callOwner *Owner, fn func(), cancelFn func(stale func() bool)) {
	if tc == nil || (fn == nil && cancelFn == nil) || tc.isDisposed() {
		return
	}
	if (callOwner != nil && callOwner.Disposed()) || (callCtx != nil && callCtx.Err() != nil) {
		return
	}

	tc.mu.Lock()
	if tc.disposed {
		tc.mu.Unlock()
		return
	}
	var myCancelGen uint64
	if cancelFn != nil {
		myCancelGen = tc.cancelGen.Add(1)
	}
	tc.queue = append(tc.queue, transitionItem{
		callCtx:   callCtx,
		callOwner: callOwner,
		fn:        fn,
		cancelFn:  cancelFn,
		cancelGen: myCancelGen,
	})
	if !tc.hasMainPending {
		tc.hasMainPending = true
		tc.activeWork++
	}
	if tc.lastPublishedPending && !tc.publishing && (tc.flushing || tc.timer != nil) {
		tc.mu.Unlock()
		return
	}
	tc.mu.Unlock()

	tc.flushPending()
}

func (tc *TransitionController) batchRuntime(batch []transitionItem) *Runtime {
	if tc.owner != nil {
		return tc.owner.Runtime()
	}
	for i := range batch {
		if batch[i].callOwner != nil {
			if rt := batch[i].callOwner.Runtime(); rt != nil {
				return rt
			}
		}
		if batch[i].callCtx != nil {
			if rt, ok := RuntimeFromContext(batch[i].callCtx); ok && rt != nil {
				return rt
			}
		}
	}
	return nil
}

func (tc *TransitionController) flush() {
	tc.mu.Lock()
	tc.timer = nil
	if tc.disposed || tc.flushing || len(tc.queue) == 0 {
		needPublish := false
		if !tc.disposed && !tc.flushing && len(tc.queue) == 0 && tc.hasMainPending {
			tc.hasMainPending = false
			tc.activeWork--
			if tc.activeWork < 0 {
				tc.activeWork = 0
			}
			needPublish = true
		}
		tc.mu.Unlock()
		if needPublish {
			tc.flushPending()
		}
		return
	}
	tc.flushing = true
	batch := tc.queue
	tc.queue = tc.runBuf[:0]
	tc.runBuf = batch
	tc.mu.Unlock()

	defer tc.finishFlush(batch)

	rt := tc.batchRuntime(batch)
	rt.Batch(func() {
		tc.runItems(batch)
	})
}

func (tc *TransitionController) runItems(batch []transitionItem) {
	for i := range batch {
		if tc.isDisposed() {
			return
		}
		it := &batch[i]
		if (it.callOwner != nil && it.callOwner.Disposed()) || (it.callCtx != nil && it.callCtx.Err() != nil) {
			continue
		}
		if it.cancelFn != nil {
			myGen := it.cancelGen
			if tc.cancelGen.Load() != myGen {
				continue
			}
			callOwner := it.callOwner
			callCtx := it.callCtx
			stale := func() bool {
				return tc.cancelGen.Load() != myGen ||
					tc.disposedAtomic.Load() ||
					(callOwner != nil && callOwner.Disposed()) ||
					(callCtx != nil && callCtx.Err() != nil)
			}
			if !stale() {
				it.cancelFn(stale)
			}
			continue
		}
		if it.fn != nil {
			it.fn()
		}
	}
}

func (tc *TransitionController) finishFlush(batch []transitionItem) {
	clear(batch)

	tc.mu.Lock()
	tc.runBuf = batch[:0]
	tc.flushing = false
	if !tc.disposed && len(tc.queue) > 0 {
		tc.armTimerLocked()
		tc.mu.Unlock()
		return
	}
	if tc.hasMainPending {
		tc.hasMainPending = false
		tc.activeWork--
		if tc.activeWork < 0 {
			tc.activeWork = 0
		}
	}
	tc.mu.Unlock()
	tc.flushPending()
}

// Transition queues fn to run as a low-priority batched update in ctx's
// transition scope so urgent input updates commit immediately. Every non-nil
// callback runs exactly once unless its owning scope (the transition scope or
// ctx's Owner/context) is disposed before it runs. Callbacks queued before a
// flush execute in call order inside a single reactive Batch, and IsPending
// stays true until the last queued callback has finished.
func Transition(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	tc := getOrCreateTransitionController(ctx)
	if tc == nil {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		After(ctx, 0, func() {
			if ctx != nil && ctx.Err() != nil {
				return
			}
			Batch(ctx, fn)
		})
		return
	}
	owner, _ := OwnerFromContext(ctx)
	tc.enqueue(ctx, owner, fn, nil)
}

// TransitionCancellable queues fn as a low-priority batched update in ctx's
// transition scope and passes a stale() predicate that returns true as soon as
// a newer TransitionCancellable in the same scope supersedes it or the owning
// scope is disposed. A superseded queued TransitionCancellable is skipped;
// non-cancellable Transition callbacks in the same scope are never cancelled
// by TransitionCancellable.
func TransitionCancellable(ctx context.Context, fn func(stale func() bool)) {
	if fn == nil {
		return
	}
	tc := getOrCreateTransitionController(ctx)
	if tc == nil {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		stale := func() bool {
			return ctx != nil && ctx.Err() != nil
		}
		After(ctx, 0, func() {
			if stale() {
				return
			}
			Batch(ctx, func() {
				if !stale() {
					fn(stale)
				}
			})
		})
		return
	}
	owner, _ := OwnerFromContext(ctx)
	tc.enqueue(ctx, owner, nil, fn)
}

// IsPending returns a reactive Read[bool] reporting whether a transition or
// deferred update is currently queued or running in ctx's transition scope.
func IsPending(ctx context.Context) Read[bool] {
	tc := getOrCreateTransitionController(ctx)
	if tc == nil {
		return Const(false)
	}
	return tc.IsPending()
}

// DeferredOptions configures how Deferred and DeferredEqual coalesce rapid updates.
type DeferredOptions struct {
	// MaxDelay optionally sets the coalescing window before propagating the
	// latest source value. A value <= 0 schedules propagation on the next async
	// tick (0-delay yield).
	MaxDelay time.Duration
}

type deferredState[T any] struct {
	ctx      context.Context
	owner    *Owner
	tc       *TransitionController
	out      *Signal[T]
	maxDelay time.Duration

	disposedAtomic atomicBool

	mu         mutex
	latest     T
	timer      *time.Timer
	commitFn   func()
	stopCtx    func() bool
	scheduled  bool
	committing bool
	workHeld   bool
	disposed   bool
}

func (d *deferredState[T]) isDisposed() bool {
	return d.disposedAtomic.Load() ||
		(d.owner != nil && d.owner.Disposed()) ||
		(d.ctx != nil && d.ctx.Err() != nil)
}

func (d *deferredState[T]) dispose() {
	d.mu.Lock()
	if d.disposed {
		d.mu.Unlock()
		return
	}
	d.disposed = true
	d.disposedAtomic.Store(true)
	d.scheduled = false
	t := d.timer
	d.timer = nil
	sc := d.stopCtx
	d.stopCtx = nil
	releasedWork := false
	if d.workHeld {
		d.workHeld = false
		releasedWork = d.tc.adjustWork(-1)
	}
	d.mu.Unlock()

	if t != nil {
		t.Stop()
	}
	if sc != nil {
		sc()
	}
	if releasedWork {
		d.tc.flushPending()
	}
}

func (d *deferredState[T]) schedule(next T) {
	d.mu.Lock()
	if d.disposed || d.isDisposed() {
		d.mu.Unlock()
		return
	}
	d.latest = next
	d.scheduled = true
	addedWork := false
	if !d.workHeld {
		d.workHeld = true
		addedWork = d.tc.adjustWork(1)
	}
	d.mu.Unlock()

	if addedWork {
		d.tc.flushPending()
	}

	d.mu.Lock()
	if !d.disposed && !d.isDisposed() && d.scheduled && !d.committing && d.timer == nil {
		if d.commitFn == nil {
			d.commitFn = d.commit
		}
		delay := d.maxDelay
		if delay < 0 {
			delay = 0
		}
		d.timer = time.AfterFunc(delay, d.commitFn)
	}
	d.mu.Unlock()
}

func (d *deferredState[T]) commit() {
	d.mu.Lock()
	d.timer = nil
	if d.disposed || d.isDisposed() || d.committing || !d.scheduled {
		releasedWork := false
		if !d.committing && !d.scheduled && d.workHeld {
			d.workHeld = false
			releasedWork = d.tc.adjustWork(-1)
		}
		d.mu.Unlock()
		if releasedWork {
			d.tc.flushPending()
		}
		return
	}
	d.committing = true
	val := d.latest
	d.scheduled = false
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		d.committing = false
		if !d.disposed && !d.isDisposed() && d.scheduled {
			if d.timer == nil {
				if d.commitFn == nil {
					d.commitFn = d.commit
				}
				delay := d.maxDelay
				if delay < 0 {
					delay = 0
				}
				d.timer = time.AfterFunc(delay, d.commitFn)
			}
			d.mu.Unlock()
			return
		}
		releasedWork := false
		if d.workHeld {
			d.workHeld = false
			releasedWork = d.tc.adjustWork(-1)
		}
		d.mu.Unlock()
		if releasedWork {
			d.tc.flushPending()
		}
	}()

	d.applyValue(val)
}

func (d *deferredState[T]) applyValue(val T) {
	if d.isDisposed() {
		return
	}
	if d.owner != nil {
		d.owner.Runtime().Batch(func() {
			if !d.isDisposed() {
				d.out.Set(val)
			}
		})
		return
	}
	Batch(d.ctx, func() {
		if !d.isDisposed() {
			d.out.Set(val)
		}
	})
}

// Deferred returns a reactive Read[T] that mirrors src immediately on initial
// evaluation and trails subsequent changes asynchronously via the scope's
// TransitionController so urgent updates stay responsive.
func Deferred[T any](ctx context.Context, src Getter[T], opts ...DeferredOptions) Read[T] {
	return DeferredEqual(ctx, src, nil, opts...)
}

// DeferredEqual is like Deferred but uses eq to suppress redundant downstream
// notifications when the deferred value equals the previously committed value.
func DeferredEqual[T any](ctx context.Context, src Getter[T], eq func(a, b T) bool, opts ...DeferredOptions) Read[T] {
	var zero T
	if src == nil {
		return Const(zero)
	}
	owner, hasOwner := OwnerFromContext(ctx)
	if !hasOwner || owner == nil || owner.Disposed() || (ctx != nil && ctx.Err() != nil) {
		return Const(src(Untracked()))
	}

	var maxDelay time.Duration
	for _, opt := range opts {
		if opt.MaxDelay > 0 {
			maxDelay = opt.MaxDelay
		}
	}

	out := NewEqual(zero, eq)
	tc := getOrCreateTransitionController(ctx)
	d := &deferredState[T]{
		ctx:      ctx,
		owner:    owner,
		tc:       tc,
		out:      out,
		maxDelay: maxDelay,
	}

	owner.OnCleanup(d.dispose)
	if sc := watchContextCancel(ctx, owner, d.dispose); sc != nil {
		d.mu.Lock()
		if d.disposed {
			d.mu.Unlock()
			sc()
			return Const(src(Untracked()))
		}
		d.stopCtx = sc
		d.mu.Unlock()
	}

	initialized := false
	watchWithOwner(owner, func(t *Track) {
		next := src(t)
		if !initialized {
			initialized = true
			out.Set(next)
			return
		}
		if eq != nil {
			d.mu.Lock()
			inFlight := d.scheduled || d.committing
			d.mu.Unlock()
			if !inFlight && eq(out.Peek(), next) {
				return
			}
		}
		d.schedule(next)
	})

	return out
}
