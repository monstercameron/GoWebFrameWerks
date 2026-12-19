package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type suspenseBoundaryKey struct{}

// SuspenseBoundary aggregates initial pending counts of async primitives
// (such as AsyncMemo) created within its context scope, powering Solid 2.0
// loading/suspense boundaries without flashing on subsequent refetches.
type SuspenseBoundary struct {
	mu            mutex
	pending       int
	publishing    bool
	lastPublished int
	countSig      *Signal[int]
}

// WithSuspenseBoundary attaches a new SuspenseBoundary to ctx and returns
// the derived context and boundary.
func WithSuspenseBoundary(ctx context.Context) (context.Context, *SuspenseBoundary) {
	if ctx == nil {
		ctx = context.Background()
	}
	sb := &SuspenseBoundary{
		countSig: New(0),
	}
	return context.WithValue(ctx, suspenseBoundaryKey{}, sb), sb
}

// SuspenseBoundaryFromContext extracts the nearest SuspenseBoundary from ctx, if any.
func SuspenseBoundaryFromContext(ctx context.Context) (*SuspenseBoundary, bool) {
	if ctx == nil {
		return nil, false
	}
	sb, ok := ctx.Value(suspenseBoundaryKey{}).(*SuspenseBoundary)
	return sb, ok && sb != nil
}

func (sb *SuspenseBoundary) addPending(delta int) {
	if sb == nil || delta == 0 {
		return
	}
	sb.mu.Lock()
	sb.pending += delta
	if sb.pending < 0 {
		sb.pending = 0
	}
	sb.mu.Unlock()
	sb.flushPending()
}

func (sb *SuspenseBoundary) flushPending() {
	for {
		sb.mu.Lock()
		if sb.publishing {
			sb.mu.Unlock()
			return
		}
		want := sb.pending
		if want == sb.lastPublished {
			sb.mu.Unlock()
			return
		}
		sb.publishing = true
		sb.lastPublished = want
		sb.mu.Unlock()

		sb.publishCount(want)
	}
}

// publishCount writes the pending count. The publishing flag is cleared on the way out
// even when a subscriber panics, so later counts still publish.
func (sb *SuspenseBoundary) publishCount(want int) {
	defer sb.clearPublishing()
	sb.countSig.Set(want)
}

func (sb *SuspenseBoundary) clearPublishing() {
	sb.mu.Lock()
	sb.publishing = false
	sb.mu.Unlock()
}

// PendingCount returns the number of currently pending initial async operations
// in this boundary and subscribes t.
func (sb *SuspenseBoundary) PendingCount(t *Track) int {
	if sb == nil {
		return 0
	}
	return sb.countSig.Get(t)
}

// Pending reports whether any initial async operation in this boundary is still pending.
func (sb *SuspenseBoundary) Pending(t *Track) bool {
	return sb.PendingCount(t) > 0
}

// PeekPending returns the pending count without tracking dependencies.
func (sb *SuspenseBoundary) PeekPending() int {
	if sb == nil {
		return 0
	}
	return sb.countSig.Peek()
}

type asyncMemoConfig[T any] struct {
	initial      T
	hasInitial   bool
	eq           func(a, b T) bool
	keepPrevious bool
}

// AsyncMemoOption configures an AsyncMemo.
type AsyncMemoOption[T any] interface {
	asyncMemoOption(*asyncMemoConfig[T])
}

type asyncMemoOptionFn[T any] func(*asyncMemoConfig[T])

func (f asyncMemoOptionFn[T]) asyncMemoOption(c *asyncMemoConfig[T]) { f(c) }

// WithAsyncInitial seeds an AsyncMemo with an initial ready value so reads do not
// enter PendingInitial while the initial fetch runs in the background.
func WithAsyncInitial[T any](v T) AsyncMemoOption[T] {
	return asyncMemoOptionFn[T](func(c *asyncMemoConfig[T]) {
		c.initial = v
		c.hasInitial = true
	})
}

// WithAsyncEqual sets the equality predicate used to suppress redundant value
// notifications when a refetch resolves to an equal value.
func WithAsyncEqual[T any](eq func(a, b T) bool) AsyncMemoOption[T] {
	return asyncMemoOptionFn[T](func(c *asyncMemoConfig[T]) {
		c.eq = eq
	})
}

// WithAsyncKeepPrevious controls whether the previous resolved value stays ready
// during subsequent refetches (default true so refetches do not flash blank).
func WithAsyncKeepPrevious[T any](keep bool) AsyncMemoOption[T] {
	return asyncMemoOptionFn[T](func(c *asyncMemoConfig[T]) {
		c.keepPrevious = keep
	})
}

type asyncMemoRun struct {
	id         uint64
	proxy      *compNode
	proxyCore  *memoCore
	watcher    *compNode
	cancel     context.CancelFunc
	fetchDone  bool // guarded by rt.mu
	superseded bool // guarded by rt.mu
}

// AsyncMemo is a reactive async derived computation that automatically tracks
// any Signals or Memos read via Track inside its fetch function, cancels in-flight
// work whenever dependencies change or its Owner disposes, and publishes results
// atomically into the reactive graph.
type AsyncMemo[T any] struct {
	ctx          context.Context
	owner        *Owner
	rt           *Runtime
	fetch        func(t *Track, asyncCtx context.Context) (T, error)
	keepPrevious bool
	suspense     *SuspenseBoundary

	valSig            *Signal[T]
	readySig          *Signal[bool]
	loadingSig        *Signal[bool]
	pendingInitialSig *Signal[bool]
	errSig            *Signal[error]

	// Lock ordering: mu -> rt.mu (never rt.mu -> mu).
	mu              mutex
	pubMu           mutex
	reqID           atomicUint64
	disposedAtomic  atomicBool
	disposed        bool
	settled         bool
	reportedPending bool
	stopCtx         func() bool
	current         *asyncMemoRun
}

// NewAsyncMemo creates a reactive AsyncMemo bound to ctx's Owner.
// Signals and Memos read through t inside fetch are tracked automatically: any
// change cancels the in-flight asyncCtx and schedules a fresh fetch.
func NewAsyncMemo[T any](
	ctx context.Context,
	fetch func(t *Track, asyncCtx context.Context) (T, error),
	opts ...AsyncMemoOption[T],
) *AsyncMemo[T] {
	o := mustOwner(ctx)
	cfg := asyncMemoConfig[T]{
		keepPrevious: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt.asyncMemoOption(&cfg)
		}
	}

	var initVal T
	if cfg.hasInitial {
		initVal = cfg.initial
	}
	eq := cfg.eq
	if eq == nil {
		eq = func(_, _ T) bool { return false }
	}

	suspense, _ := SuspenseBoundaryFromContext(ctx)
	alreadyDead := o.Disposed() || (ctx != nil && ctx.Err() != nil)
	startPendingInitial := !alreadyDead && fetch != nil && !cfg.hasInitial

	am := &AsyncMemo[T]{
		ctx:               ctx,
		owner:             o,
		rt:                o.rt,
		fetch:             fetch,
		keepPrevious:      cfg.keepPrevious,
		suspense:          suspense,
		valSig:            NewEqual(initVal, eq),
		readySig:          New(cfg.hasInitial),
		loadingSig:        New(false),
		pendingInitialSig: New(startPendingInitial),
		errSig:            NewEqual[error](nil, sameNilErr),
		settled:           cfg.hasInitial,
	}

	if alreadyDead {
		am.disposed = true
		am.disposedAtomic.Store(true)
		return am
	}

	o.OnCleanup(am.dispose)
	if sc := watchContextCancel(ctx, o, am.dispose); sc != nil {
		am.mu.Lock()
		if am.disposed {
			am.mu.Unlock()
			sc()
			return am
		}
		am.stopCtx = sc
		am.mu.Unlock()
	}

	if fetch != nil {
		if startPendingInitial && suspense != nil {
			am.mu.Lock()
			if !am.disposed && !am.settled && !am.reportedPending {
				am.reportedPending = true
				am.mu.Unlock()
				suspense.addPending(1)
			} else {
				am.mu.Unlock()
			}
		}
		am.startRun(0)
	}

	return am
}

// retireRunLocked must be called with am.mu held. It acquires rt.mu (obeying
// mu -> rt.mu lock ordering) and returns cleanup handles to invoke outside all locks.
func (am *AsyncMemo[T]) retireRunLocked(prev *asyncMemoRun) (context.CancelFunc, *compNode, *compNode) {
	if prev == nil {
		return nil, nil, nil
	}
	cancelFn := prev.cancel
	prev.cancel = nil

	var proxyToUnlink *compNode
	var watcherToFinish *compNode
	if am.rt != nil {
		am.rt.mu.Lock()
		prev.superseded = true
		prev.proxy.state = stateDisposed
		prev.proxy.disposed.Store(true)
		if prev.fetchDone {
			proxyToUnlink = prev.proxy
		}
		if prev.watcher.disposeLocked() {
			watcherToFinish = prev.watcher
		}
		am.rt.mu.Unlock()
	} else {
		prev.superseded = true
		prev.proxy.state = stateDisposed
		prev.proxy.disposed.Store(true)
		if prev.fetchDone {
			proxyToUnlink = prev.proxy
		}
		if prev.watcher.disposeLocked() {
			watcherToFinish = prev.watcher
		}
	}
	return cancelFn, proxyToUnlink, watcherToFinish
}

func (am *AsyncMemo[T]) dispose() {
	am.mu.Lock()
	if am.disposed {
		am.mu.Unlock()
		return
	}
	am.disposed = true
	am.disposedAtomic.Store(true)
	am.reqID.Add(1)
	sc := am.stopCtx
	am.stopCtx = nil
	oldCancel, oldProxy, oldWatcher := am.retireRunLocked(am.current)
	am.current = nil
	wasReported := am.reportedPending
	am.reportedPending = false
	am.mu.Unlock()

	if sc != nil {
		sc()
	}
	if oldCancel != nil {
		oldCancel()
	}
	if oldWatcher != nil {
		oldWatcher.finishDispose()
	}
	if oldProxy != nil {
		oldProxy.runCleanups()
		oldProxy.unlinkAllDeps()
	}
	if wasReported && am.suspense != nil {
		am.suspense.addPending(-1)
	}
}

func (am *AsyncMemo[T]) markSettled() {
	am.mu.Lock()
	am.settled = true
	wasReported := am.reportedPending
	am.reportedPending = false
	am.mu.Unlock()
	if wasReported && am.suspense != nil {
		am.suspense.addPending(-1)
	}
}

func (am *AsyncMemo[T]) startRun(expectedRunID uint64) {
	am.mu.Lock()
	if am.disposed || am.fetch == nil || am.owner.Disposed() || (am.ctx != nil && am.ctx.Err() != nil) {
		am.mu.Unlock()
		return
	}
	if expectedRunID != 0 && (am.current == nil || am.current.id != expectedRunID) {
		am.mu.Unlock()
		return
	}

	oldCancel, oldProxy, oldWatcher := am.retireRunLocked(am.current)

	id := am.reqID.Add(1)
	asyncCtx, cancel := context.WithCancel(am.ctx)

	proxyCore := &memoCore{}
	var proxyID, watcherID uint64
	if am.rt != nil {
		proxyID = am.rt.nextCreationID()
		watcherID = am.rt.nextCreationID()
	}
	proxy := &compNode{
		rt:         am.rt,
		owner:      am.owner,
		ownerDepth: am.owner.depth,
		creationID: proxyID,
		state:      stateClean,
		gen:        1,
		isMemo:     true,
		memo:       proxyCore,
	}
	watcher := &compNode{
		rt:         am.rt,
		owner:      am.owner,
		ownerDepth: am.owner.depth,
		creationID: watcherID,
		state:      stateClean,
		gen:        1,
	}
	run := &asyncMemoRun{
		id:        id,
		proxy:     proxy,
		proxyCore: proxyCore,
		watcher:   watcher,
		cancel:    cancel,
	}

	// proxyCore.evalFn runs strictly under rt.mu and NEVER acquires am.mu.
	proxyCore.evalFn = func(evalRT *Runtime, _ *compNode) uint64 {
		if proxy.state == stateDisposed || run.superseded || proxy.executing {
			return proxyCore.ver.Load()
		}
		if proxy.state == stateClean {
			return proxyCore.ver.Load()
		}
		if proxy.state == stateCheck && run.fetchDone {
			// Safe to inspect proxy.depsHead: fetch goroutine finished and
			// published run.fetchDone = true under rt.mu.
			changed := evalRT.checkDepsLocked(proxy)
			if !changed {
				if proxy.state == stateCheck {
					proxy.state = stateClean
				}
				return proxyCore.ver.Load()
			}
		}
		proxy.state = stateClean
		return proxyCore.ver.Add(1)
	}
	watcher.runFn = func(_ *Track) {
		am.startRun(id)
	}
	watcher.trackSource(proxyCore, 0)

	am.current = run
	am.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldWatcher != nil {
		oldWatcher.finishDispose()
	}
	if oldProxy != nil {
		oldProxy.runCleanups()
		oldProxy.unlinkAllDeps()
	}

	stillCurrent := false
	publishRxBatch(am.ctx, &am.pubMu, func() bool {
		stillCurrent = am.reqID.Load() == id && !am.disposedAtomic.Load() && !am.owner.Disposed()
		return stillCurrent
	}, func() {
		am.errSig.Set(nil)
		am.loadingSig.Set(true)
		if !am.keepPrevious {
			var zero T
			am.readySig.Set(false)
			am.valSig.Set(zero)
		}
	})
	if !stillCurrent {
		cancel()
		needUnlink := false
		if am.rt != nil {
			am.rt.mu.Lock()
			run.fetchDone = true
			needUnlink = run.superseded || run.proxy.state == stateDisposed
			am.rt.mu.Unlock()
		} else {
			run.fetchDone = true
			needUnlink = run.superseded || run.proxy.state == stateDisposed
		}
		if needUnlink {
			run.proxy.runCleanups()
			run.proxy.unlinkAllDeps()
		}
		return
	}

	go func() {
		defer cancel()

		track := &Track{
			node:  run.proxy,
			owner: am.owner,
			rt:    am.rt,
			gen:   1,
		}

		var (
			val      T
			fetchErr error
			panicked bool
			panicVal any
		)

		func() {
			defer func() {
				if rec := recover(); rec != nil {
					panicked = true
					panicVal = rec
				}
			}()
			val, fetchErr = am.fetch(track, asyncCtx)
		}()

		// Publish run.fetchDone under rt.mu and verify no tracked dependency
		// changed in the narrow window between Signal.mu.RUnlock and trackSource.
		needUnlink := false
		staleDeps := false
		if am.rt != nil {
			am.rt.mu.Lock()
			if !am.rt.flushing && am.rt.evaluating == 0 && len(am.rt.inbox) > 0 {
				am.rt.drainInboxLocked()
			}
			run.fetchDone = true
			if run.superseded || run.proxy.state == stateDisposed || am.disposedAtomic.Load() || am.reqID.Load() != id {
				needUnlink = true
			} else {
				if run.proxy.state == stateDirty {
					staleDeps = true
				} else {
					staleDeps = am.rt.checkDepsLocked(run.proxy)
					if !staleDeps && run.proxy.state == stateDirty {
						staleDeps = true
					}
				}
				if run.superseded || run.proxy.state == stateDisposed || am.disposedAtomic.Load() || am.reqID.Load() != id {
					needUnlink = true
					staleDeps = false
				}
			}
			am.rt.mu.Unlock()
		} else {
			run.fetchDone = true
			if run.superseded || run.proxy.state == stateDisposed || am.disposedAtomic.Load() || am.reqID.Load() != id {
				needUnlink = true
			}
		}

		if needUnlink {
			run.proxy.runCleanups()
			run.proxy.unlinkAllDeps()
			return
		}

		if staleDeps {
			am.startRun(id)
			return
		}

		if panicked {
			var cause error
			if e, ok := panicVal.(error); ok {
				cause = e
			}
			rerr := errcode.New(errcode.ConcPanic, "panic in rx.AsyncMemo fetch", cause)
			reported := false
			publishRxBatch(am.ctx, &am.pubMu, func() bool {
				if am.reqID.Load() != id || am.disposedAtomic.Load() || am.owner.Disposed() {
					return false
				}
				reported = true
				return true
			}, func() {
				am.errSig.Set(rerr)
				am.loadingSig.Set(false)
				am.pendingInitialSig.Set(false)
			})
			if reported {
				am.markSettled()
				am.owner.ReportError(rerr)
			}
			return
		}

		if am.reqID.Load() != id || am.disposedAtomic.Load() || am.owner.Disposed() {
			return
		}

		published := false
		publishRxBatch(am.ctx, &am.pubMu, func() bool {
			if am.reqID.Load() != id || am.disposedAtomic.Load() || am.owner.Disposed() {
				return false
			}
			published = true
			return true
		}, func() {
			if fetchErr != nil {
				am.errSig.Set(fetchErr)
				am.loadingSig.Set(false)
				am.pendingInitialSig.Set(false)
				return
			}
			am.valSig.Set(val)
			am.readySig.Set(true)
			am.errSig.Set(nil)
			am.loadingSig.Set(false)
			am.pendingInitialSig.Set(false)
		})
		if published {
			am.markSettled()
		}
	}()
}

// Get returns the current value, readiness flag, and last error, subscribing t
// to all three signals atomically.
func (am *AsyncMemo[T]) Get(t *Track) (val T, ready bool, err error) {
	if am == nil {
		return val, false, nil
	}
	ready = am.readySig.Get(t)
	err = am.errSig.Get(t)
	val = am.valSig.Get(t)
	return val, ready, err
}

// Value returns the current resolved (or initial/zero) value and subscribes t
// only to value changes.
func (am *AsyncMemo[T]) Value(t *Track) T {
	if am == nil {
		var zero T
		return zero
	}
	return am.valSig.Get(t)
}

// Peek returns the current value without tracking dependencies.
func (am *AsyncMemo[T]) Peek() T {
	if am == nil {
		var zero T
		return zero
	}
	return am.valSig.Peek()
}

// Ready reports whether a resolved (or initial) value is currently available
// and subscribes t.
func (am *AsyncMemo[T]) Ready(t *Track) bool {
	if am == nil {
		return false
	}
	return am.readySig.Get(t)
}

// Loading reports whether an initial fetch or refetch is currently in flight
// and subscribes t.
func (am *AsyncMemo[T]) Loading(t *Track) bool {
	if am == nil {
		return false
	}
	return am.loadingSig.Get(t)
}

// PendingInitial reports whether the AsyncMemo has not yet completed its first
// resolution (success or error) and has no initial value. It remains false on
// all subsequent refetches, powering Solid 2.0 loading boundaries.
func (am *AsyncMemo[T]) PendingInitial(t *Track) bool {
	if am == nil {
		return false
	}
	return am.pendingInitialSig.Get(t)
}

// Err returns the most recent fetch error, if any, and subscribes t.
func (am *AsyncMemo[T]) Err(t *Track) error {
	if am == nil {
		return nil
	}
	return am.errSig.Get(t)
}

// Refetch cancels any in-flight fetch and triggers a fresh fetch execution.
func (am *AsyncMemo[T]) Refetch() {
	if am == nil {
		return
	}
	am.startRun(0)
}
