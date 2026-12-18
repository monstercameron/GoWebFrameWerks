package rx

import (
	"context"
	"slices"
	"time"
)

const maxDerivedIncrementalKeys = 1024

// DerivedListOptions configures a reactive derived view created by NewDerivedList.
type DerivedListOptions[T any] struct {
	// Filter optionally returns whether an item should be included in the derived view.
	Filter func(T) bool
	// Less optionally defines the sort order (returning true when a precedes b).
	// Ignored when Compare is non-nil.
	Less func(a, b T) bool
	// Compare optionally defines a three-way comparator (<0, 0, >0) passed directly
	// to slices.SortStableFunc (preferred over Less for zero-overhead Wasm sorting).
	Compare func(a, b T) int
	// Deps optionally reads reactive filter/sort control signals (e.g. search query,
	// sort column). Changes to Deps trigger an immediate rebuild, bypassing Throttle.
	Deps func(*Track)
	// Equal optionally compares two items for value equality in the derived KeyedList.
	Equal func(a, b T) bool
	// Throttle optionally coalesces data-driven rebuilds triggered by source mutations
	// (e.g. 150*time.Millisecond for 50k-row lists with 100 updates/sec). Zero rebuilds immediately.
	Throttle time.Duration
}

// NewDerivedList creates a reactive filtered and/or sorted KeyedList view over source.
//
// It preserves source's key extractor and equality predicate (unless opts.Equal is
// provided), scans source without copying unfiltered rows via PeekLen + At(Untracked),
// sorts with slices.SortStableFunc, and subscribes zero-copy to source.ContentVersion.
//
// When opts.Deps is provided, changes to those control signals trigger an immediate
// rebuild, cancelling any pending throttled data rebuild. When ctx carries an active
// rx.Owner, all watchers and throttle timers are automatically disposed when the Owner
// disposes (or ctx is cancelled). If ctx has no active Owner, an initial build is
// performed and the populated KeyedList is returned.
func NewDerivedList[K comparable, T any](ctx context.Context, source *KeyedList[K, T], opts DerivedListOptions[T]) *KeyedList[K, T] {
	if source == nil {
		return NewKeyedListEqual[K, T](nil, func(T) K {
			var zero K
			return zero
		}, opts.Equal)
	}

	eq := opts.Equal
	if eq == nil {
		eq = source.eq
	}
	derived := NewKeyedListEqual[K, T](nil, source.keyFn, eq)

	cmp := opts.Compare
	if cmp == nil && opts.Less != nil {
		less := opts.Less
		cmp = func(a, b T) int {
			if less(a, b) {
				return -1
			}
			if less(b, a) {
				return 1
			}
			return 0
		}
	}

	var (
		disposed     atomicBool
		rebuildGen   atomicUint64
		lastBuiltVer atomicUint64
	)

	isDisposed := func() bool {
		if disposed.Load() {
			return true
		}
		return ctx != nil && ctx.Err() != nil
	}

	doRebuild := func(checkDisposed bool) {
		if checkDisposed && isDisposed() {
			return
		}
		untracked := Untracked()
		contentVer := source.ContentVersion(untracked)
		myGen := rebuildGen.Add(1)

		n := source.PeekLen()
		var rows []T
		if opts.Filter == nil && n > 0 {
			rows = make([]T, 0, n)
		}
		for i := 0; i < n; i++ {
			item, ok := source.At(untracked, i)
			if !ok {
				break
			}
			if opts.Filter != nil && !opts.Filter(item) {
				continue
			}
			rows = append(rows, item)
		}
		if cmp != nil && len(rows) > 1 {
			slices.SortStableFunc(rows, cmp)
		}
		if (checkDisposed && isDisposed()) || rebuildGen.Load() != myGen {
			return
		}
		lastBuiltVer.Store(contentVer)
		derived.SetAll(rows)
	}

	// Run initial synchronous build before attaching reactive watchers.
	doRebuild(false)

	owner, hasOwner := OwnerFromContext(ctx)
	if !hasOwner || owner == nil || owner.Disposed() || (ctx != nil && ctx.Err() != nil) {
		return derived
	}

	rebuild := func() {
		doRebuild(true)
	}

	type derivedDelta struct {
		mu         mutex
		full       bool
		singleSet  bool
		singleKey  K
		singleOp   keyedListOp
		useMap     bool
		dirtyMap   map[K]keyedListOp
		dirtyOrder []K
	}
	var delta derivedDelta

	clearDelta := func() {
		delta.mu.Lock()
		delta.full = false
		delta.singleSet = false
		delta.useMap = false
		if delta.dirtyMap != nil {
			clear(delta.dirtyMap)
		}
		delta.dirtyOrder = delta.dirtyOrder[:0]
		delta.mu.Unlock()
	}

	recordEvent := func(ev keyedListEvent[K]) {
		if isDisposed() {
			return
		}
		delta.mu.Lock()
		if delta.full {
			delta.mu.Unlock()
			return
		}
		if ev.op == keyedListOpReset {
			delta.full = true
			delta.singleSet = false
			delta.useMap = false
			if delta.dirtyMap != nil {
				clear(delta.dirtyMap)
			}
			delta.dirtyOrder = delta.dirtyOrder[:0]
			delta.mu.Unlock()
			return
		}
		if !delta.useMap {
			if !delta.singleSet {
				delta.singleSet = true
				delta.singleKey = ev.key
				delta.singleOp = ev.op
				delta.mu.Unlock()
				return
			}
			if delta.singleKey == ev.key {
				if cmp == nil && delta.singleOp == keyedListOpRemove && ev.op == keyedListOpAppend {
					delta.full = true
					delta.singleSet = false
					delta.mu.Unlock()
					return
				}
				if delta.singleOp != keyedListOpAppend || ev.op == keyedListOpRemove {
					delta.singleOp = ev.op
				}
				delta.mu.Unlock()
				return
			}
			if delta.dirtyMap == nil {
				delta.dirtyMap = make(map[K]keyedListOp, 16)
			}
			delta.dirtyMap[delta.singleKey] = delta.singleOp
			delta.dirtyOrder = append(delta.dirtyOrder[:0], delta.singleKey)
			delta.singleSet = false
			delta.useMap = true
		}

		prev, exists := delta.dirtyMap[ev.key]
		if !exists {
			delta.dirtyMap[ev.key] = ev.op
			delta.dirtyOrder = append(delta.dirtyOrder, ev.key)
			if len(delta.dirtyOrder) > maxDerivedIncrementalKeys && len(delta.dirtyOrder)*4 > source.PeekLen() {
				delta.full = true
				delta.useMap = false
				clear(delta.dirtyMap)
				delta.dirtyOrder = delta.dirtyOrder[:0]
			}
		} else if cmp == nil && prev == keyedListOpRemove && ev.op == keyedListOpAppend {
			delta.full = true
			delta.useMap = false
			clear(delta.dirtyMap)
			delta.dirtyOrder = delta.dirtyOrder[:0]
		} else if prev != keyedListOpAppend || ev.op == keyedListOpRemove {
			delta.dirtyMap[ev.key] = ev.op
		}
		delta.mu.Unlock()
	}

	rt := owner.Runtime()
	applyOne := func(k K, op keyedListOp) bool {
		item, exists := source.PeekKey(k)
		if !exists {
			derived.RemoveKey(k)
			return true
		}
		if opts.Filter != nil && !opts.Filter(item) {
			derived.RemoveKey(k)
			return true
		}
		idx, inDerived, inOrder := derived.sortedNeighborCheck(k, item, cmp)
		if inDerived {
			if inOrder {
				derived.Set(idx, item)
				return true
			}
			target := derived.findSortedInsertPos(cmp, item, idx)
			updateAndMove := func() {
				derived.Set(idx, item)
				if target != idx {
					derived.MoveKey(k, target)
				}
			}
			if rt != nil {
				rt.Batch(updateAndMove)
			} else {
				updateAndMove()
			}
			return true
		}
		if cmp != nil {
			pos := derived.findSortedInsertPos(cmp, item, -1)
			derived.InsertAt(pos, item)
			return true
		}
		if op == keyedListOpAppend {
			derived.Append(item)
			return true
		}
		return false
	}

	flush := func() {
		if isDisposed() {
			return
		}
		ver := source.ContentVersion(Untracked())

		delta.mu.Lock()
		full := delta.full
		singleSet := delta.singleSet
		singleKey := delta.singleKey
		singleOp := delta.singleOp
		useMap := delta.useMap
		var workOrder []K
		var workOps map[K]keyedListOp
		if useMap {
			workOrder = delta.dirtyOrder
			delta.dirtyOrder = nil
			workOps = delta.dirtyMap
			delta.dirtyMap = nil
		}
		delta.full = false
		delta.singleSet = false
		delta.useMap = false
		delta.mu.Unlock()

		if full {
			rebuild()
			return
		}
		if !singleSet && !useMap {
			if ver != lastBuiltVer.Load() {
				rebuild()
			}
			return
		}

		lastBuiltVer.Store(ver)

		if singleSet {
			if !applyOne(singleKey, singleOp) {
				rebuild()
			}
			return
		}

		if len(workOrder) > maxDerivedIncrementalKeys && len(workOrder)*4 > source.PeekLen() {
			rebuild()
			return
		}

		needRebuild := false
		applyBatch := func() {
			for _, k := range workOrder {
				if isDisposed() {
					return
				}
				if !applyOne(k, workOps[k]) {
					needRebuild = true
					return
				}
			}
		}
		if rt != nil {
			rt.Batch(applyBatch)
		} else {
			applyBatch()
		}

		if cap(workOrder) <= maxDerivedIncrementalKeys*2 {
			clear(workOps)
			workOrder = workOrder[:0]
			delta.mu.Lock()
			if !delta.useMap && delta.dirtyMap == nil {
				delta.dirtyMap = workOps
				delta.dirtyOrder = workOrder
			}
			delta.mu.Unlock()
		}

		if needRebuild {
			rebuild()
		}
	}

	var unregOnce atomicBool
	unregHook := source.addDerivedHook(recordEvent)
	cleanupHook := func() {
		if unregOnce.CompareAndSwap(false, true) {
			unregHook()
			clearDelta()
		}
	}

	if ctx.Done() != nil {
		stopCtx := context.AfterFunc(ctx, func() {
			disposed.Store(true)
			cleanupHook()
		})
		owner.OnCleanup(func() {
			disposed.Store(true)
			cleanupHook()
			stopCtx()
		})
	} else {
		owner.OnCleanup(func() {
			disposed.Store(true)
			cleanupHook()
		})
	}

	var throttler *Throttler
	if opts.Throttle > 0 {
		throttler = NewThrottler(ctx, opts.Throttle, func() {
			if isDisposed() {
				return
			}
			if source.ContentVersion(Untracked()) == lastBuiltVer.Load() {
				return
			}
			flush()
		})
	}

	// Register Deps watcher first so that when both Deps and source change in the
	// same Batch, Deps triggers a single immediate rebuild and the subsequent
	// ContentVersion watcher sees lastBuiltVer == ver and skips redundant work.
	if opts.Deps != nil {
		depsInitialized := false
		watchWithOwner(owner, func(t *Track) {
			opts.Deps(t)
			if !depsInitialized {
				depsInitialized = true
				return
			}
			if isDisposed() {
				return
			}
			if throttler != nil {
				throttler.Cancel()
			}
			clearDelta()
			rebuild()
		})
	}

	contentInitialized := false
	watchWithOwner(owner, func(t *Track) {
		ver := source.ContentVersion(t)
		if !contentInitialized {
			contentInitialized = true
			return
		}
		if isDisposed() {
			return
		}
		if ver == lastBuiltVer.Load() {
			return
		}
		if throttler != nil {
			throttler.Trigger()
		} else {
			flush()
		}
	})

	return derived
}
