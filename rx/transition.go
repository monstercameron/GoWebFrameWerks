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

// TransitionController coordinates interruptible low-priority transitions and
// deferred value updates within an Owner or context scope.
type TransitionController struct {
	ctx        context.Context
	owner      *Owner
	pendingSig *Signal[bool]

	gen            atomicUint64
	disposedAtomic atomicBool

	mu                   mutex
	completedGen         uint64
	hasMainPending       bool
	activeWork           int
	timer                *time.Timer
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
	tc.gen.Add(1)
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

func (tc *TransitionController) addWork(delta int) {
	if tc == nil || delta == 0 {
		return
	}
	tc.mu.Lock()
	if tc.disposed {
		tc.mu.Unlock()
		return
	}
	tc.activeWork += delta
	if tc.activeWork < 0 {
		tc.activeWork = 0
	}
	tc.mu.Unlock()
	tc.flushPending()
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
			tc.mu.Unlock()
			return
		}
		tc.publishing = true
		tc.lastPublishedPending = want
		tc.mu.Unlock()

		tc.pendingSig.Set(want)

		tc.mu.Lock()
		tc.publishing = false
		tc.mu.Unlock()
	}
}

// IsPending returns a reactive Read[bool] indicating whether any transition or
// deferred update is currently queued or running on this controller.
func (tc *TransitionController) IsPending() Read[bool] {
	if tc == nil {
		return Const(false)
	}
	return tc.pendingSig
}

// Transition schedules fn as a low-priority batched update on this controller,
// superseding any earlier queued transition.
func (tc *TransitionController) Transition(fn func()) {
	if fn == nil {
		return
	}
	tc.transitionWithCtx(tc.ctx, tc.owner, func(_ func() bool) {
		fn()
	})
}

// TransitionCancellable schedules fn as a low-priority batched update on this
// controller, passing a stale predicate that returns true once a newer
// transition supersedes this one or the scope is disposed.
func (tc *TransitionController) TransitionCancellable(fn func(stale func() bool)) {
	if fn == nil {
		return
	}
	tc.transitionWithCtx(tc.ctx, tc.owner, fn)
}

func (tc *TransitionController) transitionWithCtx(callCtx context.Context, callOwner *Owner, fn func(stale func() bool)) {
	if tc == nil || fn == nil || tc.isDisposed() {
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
	myGen := tc.gen.Add(1)
	old := tc.timer
	if !tc.hasMainPending {
		tc.hasMainPending = true
		tc.activeWork++
	}
	tc.timer = time.AfterFunc(0, func() {
		tc.run(myGen, callCtx, callOwner, fn)
	})
	tc.mu.Unlock()

	if old != nil {
		old.Stop()
	}
	tc.flushPending()
}

func (tc *TransitionController) run(myGen uint64, callCtx context.Context, callOwner *Owner, fn func(stale func() bool)) {
	stale := func() bool {
		return tc.gen.Load() != myGen ||
			tc.disposedAtomic.Load() ||
			(callOwner != nil && callOwner.Disposed())
	}

	tc.mu.Lock()
	if tc.gen.Load() == myGen {
		tc.timer = nil
	}
	superseded := tc.disposed || tc.gen.Load() != myGen ||
		(callOwner != nil && callOwner.Disposed()) ||
		(callCtx != nil && callCtx.Err() != nil)
	tc.mu.Unlock()

	if superseded {
		tc.completeMainIfLatest(myGen)
		return
	}

	defer tc.completeMainIfLatest(myGen)

	batchCtx := callCtx
	if batchCtx == nil && callOwner != nil {
		if tc.owner != nil {
			tc.owner.Runtime().Batch(func() {
				if !stale() {
					fn(stale)
				}
			})
			return
		}
	}
	Batch(batchCtx, func() {
		if !stale() {
			fn(stale)
		}
	})
}

func (tc *TransitionController) completeMainIfLatest(myGen uint64) {
	tc.mu.Lock()
	if myGen > tc.completedGen {
		tc.completedGen = myGen
	}
	if tc.hasMainPending && tc.completedGen >= tc.gen.Load() {
		tc.hasMainPending = false
		tc.activeWork--
		if tc.activeWork < 0 {
			tc.activeWork = 0
		}
	}
	tc.mu.Unlock()
	tc.flushPending()
}

// Transition schedules fn as a low-priority batched update in ctx's transition
// scope, superseding any earlier queued transition so urgent input updates
// commit immediately.
func Transition(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	TransitionCancellable(ctx, func(_ func() bool) {
		fn()
	})
}

// TransitionCancellable schedules fn as a low-priority batched update in ctx's
// transition scope and passes a stale() predicate that returns true as soon as
// a newer transition supersedes it or the owning scope is disposed.
func TransitionCancellable(ctx context.Context, fn func(stale func() bool)) {
	if fn == nil {
		return
	}
	tc := getOrCreateTransitionController(ctx)
	if tc == nil {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		var canceled atomicBool
		stale := func() bool {
			return canceled.Load() || (ctx != nil && ctx.Err() != nil)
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
	tc.transitionWithCtx(ctx, owner, fn)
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

	mu        mutex
	latest    T
	seq       uint64
	timer     *time.Timer
	stopCtx   func() bool
	scheduled bool
	disposed  bool
}

func (d *deferredState[T]) isDisposed() bool {
	return d.disposed ||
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
	d.seq++
	t := d.timer
	d.timer = nil
	sc := d.stopCtx
	d.stopCtx = nil
	wasScheduled := d.scheduled
	d.scheduled = false
	d.mu.Unlock()

	if t != nil {
		t.Stop()
	}
	if sc != nil {
		sc()
	}
	if wasScheduled && d.tc != nil {
		d.tc.addWork(-1)
	}
}

func (d *deferredState[T]) schedule(next T) {
	d.mu.Lock()
	if d.isDisposed() {
		d.mu.Unlock()
		return
	}
	d.latest = next
	d.seq++
	mySeq := d.seq
	addedWork := false
	if !d.scheduled {
		d.scheduled = true
		addedWork = true
	}

	var oldTimer *time.Timer
	if d.maxDelay <= 0 {
		oldTimer = d.timer
		d.timer = time.AfterFunc(0, func() {
			d.commit(mySeq)
		})
	} else if d.timer == nil {
		d.timer = time.AfterFunc(d.maxDelay, func() {
			d.commitWindow()
		})
	}
	d.mu.Unlock()

	if oldTimer != nil {
		oldTimer.Stop()
	}
	if addedWork && d.tc != nil {
		d.tc.addWork(1)
	}
}

func (d *deferredState[T]) commit(mySeq uint64) {
	d.mu.Lock()
	if d.isDisposed() || d.seq != mySeq {
		d.mu.Unlock()
		return
	}
	d.timer = nil
	val := d.latest
	wasScheduled := d.scheduled
	d.scheduled = false
	d.mu.Unlock()

	d.applyValue(val, wasScheduled)
}

func (d *deferredState[T]) commitWindow() {
	d.mu.Lock()
	if d.isDisposed() {
		d.mu.Unlock()
		return
	}
	d.timer = nil
	val := d.latest
	wasScheduled := d.scheduled
	d.scheduled = false
	d.mu.Unlock()

	d.applyValue(val, wasScheduled)
}

func (d *deferredState[T]) applyValue(val T, wasScheduled bool) {
	defer func() {
		if wasScheduled && d.tc != nil {
			d.tc.addWork(-1)
		}
	}()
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
			pending := d.scheduled
			d.mu.Unlock()
			if !pending && eq(out.Peek(), next) {
				return
			}
		}
		d.schedule(next)
	})

	return out
}
