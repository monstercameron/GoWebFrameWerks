package rx

import "context"

type optimisticPatch[P any] struct {
	id      uint64
	payload P
}

// OptimisticValue projects an authoritative base Read[T] through a sequence of
// in-flight optimistic patches P applied in insertion order.
type OptimisticValue[T any, P any] struct {
	base      Read[T]
	apply     func(current T, pending P) T
	eq        func(a, b T) bool
	owner     *Owner
	rt        *Runtime
	verSig    *Signal[uint64]
	countSig  *Signal[int]
	valueMemo *Memo[T]

	mu         mutex
	nextID     uint64
	ver        uint64
	patches    []optimisticPatch[P]
	disposed   bool
	publishing bool
	pubCount   int
	pubVer     uint64
}

var _ Read[int] = (*OptimisticValue[int, int])(nil)

// Optimistic creates an OptimisticValue that reads base and folds active
// pending patches P in insertion order via apply.
func Optimistic[T any, P any](ctx context.Context, base Read[T], apply func(current T, pending P) T) *OptimisticValue[T, P] {
	return OptimisticEqual(ctx, base, nil, apply)
}

// OptimisticEqual creates an OptimisticValue with a custom equality predicate
// eq used to suppress redundant downstream updates when the folded value matches
// the previous result.
func OptimisticEqual[T any, P any](ctx context.Context, base Read[T], eq func(a, b T) bool, apply func(current T, pending P) T) *OptimisticValue[T, P] {
	owner, hasOwner := OwnerFromContext(ctx)
	var rt *Runtime
	if hasOwner && owner != nil {
		rt = owner.Runtime()
	}

	o := &OptimisticValue[T, P]{
		base:     base,
		apply:    apply,
		eq:       eq,
		owner:    owner,
		rt:       rt,
		verSig:   New(uint64(0)),
		countSig: New(0),
	}

	if hasOwner && owner != nil && !owner.Disposed() {
		o.valueMemo = NewMemoEqual(ctx, eq, o.eval)
		owner.OnCleanup(o.cleanup)
	} else if hasOwner && owner != nil && owner.Disposed() {
		o.disposed = true
	}

	return o
}

func (o *OptimisticValue[T, P]) eval(t *Track) T {
	var cur T
	if o.base != nil {
		cur = o.base.Get(t)
	}
	o.verSig.Get(t)

	if o.apply == nil {
		return cur
	}

	o.mu.Lock()
	n := len(o.patches)
	if n == 0 {
		o.mu.Unlock()
		return cur
	}
	var stack [4]P
	var snap []P
	if n <= len(stack) {
		snap = stack[:n]
	} else {
		snap = make([]P, n)
	}
	for i := 0; i < n; i++ {
		snap[i] = o.patches[i].payload
	}
	o.mu.Unlock()

	for i := 0; i < n; i++ {
		cur = o.apply(cur, snap[i])
	}
	return cur
}

func (o *OptimisticValue[T, P]) cleanup() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.disposed {
		o.mu.Unlock()
		return
	}
	o.disposed = true
	clear(o.patches)
	o.patches = nil
	o.ver++
	o.mu.Unlock()
	o.flushSignals()
}

func (o *OptimisticValue[T, P]) flushSignals() {
	for {
		o.mu.Lock()
		if o.publishing {
			o.mu.Unlock()
			return
		}
		wantCount := len(o.patches)
		wantVer := o.ver
		if wantCount == o.pubCount && wantVer == o.pubVer {
			o.mu.Unlock()
			return
		}
		o.publishing = true
		o.pubCount = wantCount
		o.pubVer = wantVer
		o.mu.Unlock()

		o.publishSignals(wantCount, wantVer)
	}
}

// publishSignals writes the pending count and version. The publishing flag is cleared on
// the way out even when a subscriber panics, so later patches still publish.
func (o *OptimisticValue[T, P]) publishSignals(count int, ver uint64) {
	defer o.clearPublishing()
	o.rt.Batch(func() {
		o.countSig.Set(count)
		o.verSig.Set(ver)
	})
}

func (o *OptimisticValue[T, P]) clearPublishing() {
	o.mu.Lock()
	o.publishing = false
	o.mu.Unlock()
}

func (o *OptimisticValue[T, P]) removePatch(id uint64) {
	o.mu.Lock()
	if o.disposed {
		o.mu.Unlock()
		return
	}
	idx := -1
	for i := range o.patches {
		if o.patches[i].id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		o.mu.Unlock()
		return
	}
	copy(o.patches[idx:], o.patches[idx+1:])
	var zeroP P
	o.patches[len(o.patches)-1] = optimisticPatch[P]{payload: zeroP}
	o.patches = o.patches[:len(o.patches)-1]
	o.ver++
	o.mu.Unlock()
	o.flushSignals()
}

// Get returns the current optimistic value (base with all active pending patches
// folded in insertion order) and tracks t.
func (o *OptimisticValue[T, P]) Get(t *Track) T {
	if o == nil {
		var zero T
		return zero
	}
	if o.valueMemo != nil {
		return o.valueMemo.Get(t)
	}
	return o.eval(t)
}

// Peek returns the current optimistic value without tracking dependencies.
func (o *OptimisticValue[T, P]) Peek() T {
	if o == nil {
		var zero T
		return zero
	}
	if o.valueMemo != nil {
		return o.valueMemo.Peek()
	}
	return o.eval(Untracked())
}

// Add appends pending to the active optimistic patch list and immediately
// notifies subscribers. The returned commit and rollback functions both remove
// this exact patch idempotently (calling either or both more than once is a
// no-op).
func (o *OptimisticValue[T, P]) Add(pending P) (commit func(), rollback func()) {
	noop := func() {}
	if o == nil {
		return noop, noop
	}
	o.mu.Lock()
	if o.disposed || (o.owner != nil && o.owner.Disposed()) {
		o.mu.Unlock()
		return noop, noop
	}
	o.nextID++
	id := o.nextID
	o.patches = append(o.patches, optimisticPatch[P]{
		id:      id,
		payload: pending,
	})
	o.ver++
	o.mu.Unlock()

	o.flushSignals()

	var settled atomicBool
	remove := func() {
		if !settled.CompareAndSwap(false, true) {
			return
		}
		o.removePatch(id)
	}
	return remove, remove
}

// Pending reports whether any optimistic patch is currently active and tracks t.
func (o *OptimisticValue[T, P]) Pending(t *Track) bool {
	if o == nil {
		return false
	}
	return o.countSig.Get(t) > 0
}

// PendingCount returns the number of currently active optimistic patches and tracks t.
func (o *OptimisticValue[T, P]) PendingCount(t *Track) int {
	if o == nil {
		return 0
	}
	return o.countSig.Get(t)
}

// ResourceSnapshot is a unified single-call snapshot of an async Resource's
// value, readiness, loading status, and error. It is named ResourceSnapshot
// because ResourceState is already used in rx/async.go for the uint8 lifecycle enum.
type ResourceSnapshot[T any] struct {
	Value   T
	Ready   bool
	Loading bool
	Err     error
}

// UseResource returns an untracked ResourceSnapshot of res. Use
// UseResourceTracked inside reactive computations to subscribe to updates.
func UseResource[T any](ctx context.Context, res *Resource[T]) ResourceSnapshot[T] {
	_ = ctx
	return UseResourceTracked(Untracked(), res)
}

// UseResourceTracked returns a ResourceSnapshot of res and subscribes t to its
// state, value, readiness, and error signals.
func UseResourceTracked[T any](t *Track, res *Resource[T]) ResourceSnapshot[T] {
	if res == nil {
		return ResourceSnapshot[T]{}
	}
	st := res.stateSig.Get(t)
	has := res.hasSig.Get(t)
	err := res.errSig.Get(t)
	ready := has && (st == ResourceReady || (st == ResourceRefreshing && res.keepPrevious))
	var val T
	if ready {
		val = res.valSig.Get(t)
	}
	return ResourceSnapshot[T]{
		Value:   val,
		Ready:   ready,
		Loading: st == ResourcePending || st == ResourceRefreshing,
		Err:     err,
	}
}
