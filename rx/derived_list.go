package rx

import (
	"context"
	"slices"
	"time"
)

const (
	maxDerivedIncrementalKeys = 1024
	// minDerivedShiftBudgetLen is the derived length at or above which multi-key
	// flush() bounds cumulative O(N) MoveKey/InsertAt/RemoveKey shifts before
	// falling back to a single O(N log N) rebuild.
	minDerivedShiftBudgetLen = 1024
	// derivedShiftBudgetFactor sets the cumulative shifted-element budget per
	// multi-key flush as a multiple of the derived list length.
	derivedShiftBudgetFactor = 4
)

// RebuildStats reports timing and item counts for a DerivedList rebuild or incremental flush.
type RebuildStats struct {
	Duration    time.Duration
	SourceLen   int
	ResultLen   int
	Incremental bool
}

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
	// SkipSort optionally returns true when sorting should be skipped for the current
	// rebuild or incremental update (preserving source order in O(N) without sorting).
	SkipSort func() bool
	// OnRebuild is optionally invoked after each full rebuild or incremental flush
	// with elapsed duration, source/result lengths, and whether it ran incrementally.
	OnRebuild func(RebuildStats)
}

// DerivedListStateOptions configures a stateful reactive derived view created by
// NewDerivedListWithState.
type DerivedListStateOptions[T any, S any] struct {
	// State reads reactive filter/sort control signals and returns an immutable snapshot S.
	// Changes to signals read in State trigger an immediate rebuild, bypassing Throttle.
	State func(*Track) S
	// Filter optionally returns whether item should be included given the current state S.
	Filter func(item T, state S) bool
	// Compare optionally returns a three-way comparator (<0, 0, >0) for the current state S.
	// Returning nil skips sorting completely (preserving source order).
	Compare func(state S) func(a, b T) int
	// Equal optionally compares two items for value equality in the derived KeyedList.
	Equal func(a, b T) bool
	// Throttle optionally coalesces data-driven rebuilds triggered by source mutations.
	Throttle time.Duration
	// OnRebuild is optionally invoked after each full rebuild or incremental flush
	// with elapsed duration, source/result lengths, and whether it ran incrementally.
	OnRebuild func(RebuildStats)
}

// NewDerivedList creates a reactive filtered and/or sorted KeyedList view over source.
//
// It preserves source's key extractor and equality predicate (unless opts.Equal is
// provided), scans source without copying T values via pointer-free index sorting
// with slices.SortStableFunc, materializes directly into the derived KeyedList with
// zero-allocation same-key-set reorders, and subscribes zero-copy to source.ContentVersion.
//
// When opts.Deps is provided, changes to those control signals trigger an immediate
// rebuild, cancelling any pending throttled data rebuild. When ctx carries an active
// rx.Owner, all watchers and throttle timers are automatically disposed when the Owner
// disposes (or ctx is cancelled). If ctx has no active Owner, an initial build is
// performed and the populated KeyedList is returned.
func NewDerivedList[K comparable, T any](ctx context.Context, source *KeyedList[K, T], opts DerivedListOptions[T]) *KeyedList[K, T] {
	baseCmp := opts.Compare
	if baseCmp == nil && opts.Less != nil {
		less := opts.Less
		baseCmp = func(a, b T) int {
			if less(a, b) {
				return -1
			}
			if less(b, a) {
				return 1
			}
			return 0
		}
	}

	var readState func(*Track) struct{}
	if opts.Deps != nil {
		deps := opts.Deps
		readState = func(t *Track) struct{} {
			deps(t)
			return struct{}{}
		}
	}

	var filter func(T, struct{}) bool
	if opts.Filter != nil {
		f := opts.Filter
		filter = func(item T, _ struct{}) bool {
			return f(item)
		}
	}

	var resolveCmp func(struct{}) func(a, b T) int
	if baseCmp != nil {
		resolveCmp = func(struct{}) func(a, b T) int {
			return baseCmp
		}
	}

	return newDerivedListCore[K, T, struct{}](ctx, source, derivedCoreOptions[T, struct{}]{
		readState:  readState,
		filter:     filter,
		resolveCmp: resolveCmp,
		skipSort:   opts.SkipSort,
		equal:      opts.Equal,
		throttle:   opts.Throttle,
		onRebuild:  opts.OnRebuild,
	})
}

// NewDerivedListWithState creates a stateful reactive filtered and/or sorted KeyedList
// view over source. Control signals are read cleanly inside opts.State(t), whose returned
// snapshot S is passed to opts.Filter and opts.Compare without closure side-effect hacks.
// Returning nil from opts.Compare(state) skips sorting completely.
func NewDerivedListWithState[K comparable, T any, S any](ctx context.Context, source *KeyedList[K, T], opts DerivedListStateOptions[T, S]) *KeyedList[K, T] {
	return newDerivedListCore[K, T, S](ctx, source, derivedCoreOptions[T, S]{
		readState:  opts.State,
		filter:     opts.Filter,
		resolveCmp: opts.Compare,
		equal:      opts.Equal,
		throttle:   opts.Throttle,
		onRebuild:  opts.OnRebuild,
	})
}

type derivedCoreOptions[T any, S any] struct {
	readState  func(*Track) S
	filter     func(T, S) bool
	resolveCmp func(S) func(a, b T) int
	skipSort   func() bool
	equal      func(a, b T) bool
	throttle   time.Duration
	onRebuild  func(RebuildStats)
}

type derivedScratch[K comparable, T any] struct {
	mu      mutex
	srcRows []*keyedRow[K, T]
	snapVer uint64
	hasSnap bool
	idx     []int
}

func (s *derivedScratch[K, T]) take() ([]*keyedRow[K, T], uint64, bool, []int) {
	s.mu.Lock()
	rows, ver, has, idx := s.srcRows, s.snapVer, s.hasSnap, s.idx
	s.srcRows = nil
	s.snapVer = 0
	s.hasSnap = false
	s.idx = nil
	s.mu.Unlock()
	return rows, ver, has, idx
}

func (s *derivedScratch[K, T]) put(rows []*keyedRow[K, T], ver uint64, has bool, idx []int, disposed bool) {
	if disposed {
		if len(rows) > 0 {
			clear(rows)
		}
		return
	}
	idx = idx[:0]
	s.mu.Lock()
	if cap(rows) >= cap(s.srcRows) {
		if len(s.srcRows) > 0 {
			clear(s.srcRows)
		}
		s.srcRows = rows
		s.snapVer = ver
		s.hasSnap = has
	} else if len(rows) > 0 {
		clear(rows)
	}
	if cap(idx) > cap(s.idx) {
		s.idx = idx
	}
	s.mu.Unlock()
}

func (s *derivedScratch[K, T]) dispose() {
	s.mu.Lock()
	rows := s.srcRows
	s.srcRows = nil
	s.snapVer = 0
	s.hasSnap = false
	s.idx = nil
	s.mu.Unlock()
	if len(rows) > 0 {
		clear(rows)
	}
}

func newDerivedListCore[K comparable, T any, S any](
	ctx context.Context,
	source *KeyedList[K, T],
	opts derivedCoreOptions[T, S],
) *KeyedList[K, T] {
	if source == nil {
		return NewKeyedListEqual[K, T](nil, func(T) K {
			var zero K
			return zero
		}, opts.equal)
	}

	eq := opts.equal
	if eq == nil {
		eq = source.eq
	}
	derived := NewKeyedListEqual[K, T](nil, source.keyFn, eq)

	var (
		disposed     atomicBool
		hasBuilt     atomicBool
		rebuildGen   atomicUint64
		lastBuiltVer atomicUint64
		isSorted     atomicBool

		stateMu  rwMutex
		curState S
		curCmp   func(a, b T) int

		scratch derivedScratch[K, T]
	)

	updateState := func(st S) {
		var cmpFn func(a, b T) int
		if opts.resolveCmp != nil {
			cmpFn = opts.resolveCmp(st)
		}
		stateMu.Lock()
		curState = st
		curCmp = cmpFn
		stateMu.Unlock()
		sorted := cmpFn != nil && (opts.skipSort == nil || !opts.skipSort())
		isSorted.Store(sorted)
	}

	snapshotState := func() (S, func(a, b T) int) {
		stateMu.RLock()
		st := curState
		cmpFn := curCmp
		stateMu.RUnlock()
		if cmpFn != nil && opts.skipSort != nil && opts.skipSort() {
			cmpFn = nil
		}
		isSorted.Store(cmpFn != nil)
		return st, cmpFn
	}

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
		var start time.Time
		if opts.onRebuild != nil {
			start = time.Now()
		}

		untracked := Untracked()
		contentVer := source.ContentVersion(untracked)
		myGen := rebuildGen.Add(1)
		st, activeCmp := snapshotState()

		srcRows, snapVer, hasSnap, idxScratch := scratch.take()
		srcRows, snapVer = source.snapshotRows(srcRows, snapVer, hasSnap)
		n := len(srcRows)

		idxScratch = idxScratch[:0]
		if opts.filter == nil {
			if cap(idxScratch) < n {
				idxScratch = make([]int, n)
			} else {
				idxScratch = idxScratch[:n]
			}
			for i := range idxScratch {
				idxScratch[i] = i
			}
			// Pointer-free []int index sort: zero GC write barriers during concurrent marking,
			// swapping 8-byte ints instead of full T structs, with source values frozen against
			// concurrent writes so no per-comparison Signal mutex is needed.
			if activeCmp != nil && len(idxScratch) > 1 {
				source.withValsFrozen(func() {
					slices.SortStableFunc(idxScratch, func(a, b int) int {
						return activeCmp(srcRows[a].val.val, srcRows[b].val.val)
					})
				})
			}
		} else {
			source.withValsFrozen(func() {
				for i, r := range srcRows {
					if opts.filter(r.val.val, st) {
						idxScratch = append(idxScratch, i)
					}
				}
				if activeCmp != nil && len(idxScratch) > 1 {
					slices.SortStableFunc(idxScratch, func(a, b int) int {
						return activeCmp(srcRows[a].val.val, srcRows[b].val.val)
					})
				}
			})
		}

		if (checkDisposed && isDisposed()) || rebuildGen.Load() != myGen {
			scratch.put(srcRows, snapVer, true, idxScratch, checkDisposed && isDisposed())
			return
		}

		resultLen := len(idxScratch)
		valuesUnchanged := hasBuilt.Load() && contentVer == lastBuiltVer.Load()
		lastBuiltVer.Store(contentVer)
		hasBuilt.Store(true)
		derived.setAllFromIndexed(srcRows, idxScratch, valuesUnchanged)
		scratch.put(srcRows, snapVer, true, idxScratch, checkDisposed && isDisposed())

		if opts.onRebuild != nil {
			opts.onRebuild(RebuildStats{
				Duration:    time.Since(start),
				SourceLen:   n,
				ResultLen:   resultLen,
				Incremental: false,
			})
		}
	}

	// Capture initial state and run synchronous build before attaching reactive watchers.
	if opts.readState != nil {
		updateState(opts.readState(Untracked()))
	} else {
		var zeroS S
		updateState(zeroS)
	}
	doRebuild(false)

	owner, hasOwner := OwnerFromContext(ctx)
	if !hasOwner || owner == nil || owner.Disposed() || (ctx != nil && ctx.Err() != nil) {
		scratch.dispose()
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
		unsorted := !isSorted.Load()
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
				if unsorted && delta.singleOp == keyedListOpRemove && ev.op == keyedListOpAppend {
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
		} else if unsorted && prev == keyedListOpRemove && ev.op == keyedListOpAppend {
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
	applyOne := func(k K, op keyedListOp, st S, activeCmp func(a, b T) int, shiftBudget *int) bool {
		item, exists := source.PeekKey(k)
		if !exists || (opts.filter != nil && !opts.filter(item, st)) {
			if shiftBudget != nil {
				if idx, inDerived, _ := derived.sortedNeighborCheck(k, item, nil); inDerived {
					cost := derived.PeekLen() - idx
					if cost > *shiftBudget {
						return false
					}
					*shiftBudget -= cost
					derived.RemoveKey(k)
				}
				return true
			}
			derived.RemoveKey(k)
			return true
		}
		idx, inDerived, inOrder := derived.sortedNeighborCheck(k, item, activeCmp)
		if inDerived {
			if inOrder {
				derived.Set(idx, item)
				return true
			}
			target := derived.findSortedInsertPos(activeCmp, item, idx)
			if target != idx && shiftBudget != nil {
				cost := target - idx
				if cost < 0 {
					cost = -cost
				}
				if cost > *shiftBudget {
					return false
				}
				*shiftBudget -= cost
			}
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
		if activeCmp != nil {
			pos := derived.findSortedInsertPos(activeCmp, item, -1)
			if shiftBudget != nil {
				cost := derived.PeekLen() - pos
				if cost > *shiftBudget {
					return false
				}
				*shiftBudget -= cost
			}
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
		var start time.Time
		if opts.onRebuild != nil {
			start = time.Now()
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

		st, activeCmp := snapshotState()

		if singleSet {
			if !applyOne(singleKey, singleOp, st, activeCmp, nil) {
				rebuild()
				return
			}
			lastBuiltVer.Store(ver)
			if opts.onRebuild != nil && !isDisposed() {
				opts.onRebuild(RebuildStats{
					Duration:    time.Since(start),
					SourceLen:   source.PeekLen(),
					ResultLen:   derived.PeekLen(),
					Incremental: true,
				})
			}
			return
		}

		if len(workOrder) > maxDerivedIncrementalKeys && len(workOrder)*4 > source.PeekLen() {
			rebuild()
			return
		}

		var shiftBudget *int
		if derivedLen := derived.PeekLen(); derivedLen >= minDerivedShiftBudgetLen {
			budget := derivedLen * derivedShiftBudgetFactor
			shiftBudget = &budget
		}
		needRebuild := false
		applyBatch := func() {
			for _, k := range workOrder {
				if isDisposed() {
					return
				}
				if !applyOne(k, workOps[k], st, activeCmp, shiftBudget) {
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
			return
		}
		if isDisposed() {
			return
		}
		lastBuiltVer.Store(ver)
		if opts.onRebuild != nil {
			opts.onRebuild(RebuildStats{
				Duration:    time.Since(start),
				SourceLen:   source.PeekLen(),
				ResultLen:   derived.PeekLen(),
				Incremental: true,
			})
		}
	}

	var unregOnce atomicBool
	unregHook := source.addDerivedHook(recordEvent)
	cleanupHook := func() {
		if unregOnce.CompareAndSwap(false, true) {
			unregHook()
			clearDelta()
			scratch.dispose()
		}
	}

	if stopCtx := watchContextCancel(ctx, owner, func() {
		disposed.Store(true)
		cleanupHook()
	}); stopCtx != nil {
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
	if opts.throttle > 0 {
		throttler = NewThrottler(ctx, opts.throttle, func() {
			if isDisposed() {
				return
			}
			if source.ContentVersion(Untracked()) == lastBuiltVer.Load() {
				return
			}
			flush()
		})
	}

	// Register State/Deps watcher first so that when both control state and source change
	// in the same Batch, State triggers a single immediate rebuild and the subsequent
	// ContentVersion watcher sees lastBuiltVer == ver and skips redundant work.
	if opts.readState != nil {
		depsInitialized := false
		watchWithOwner(owner, func(t *Track) {
			st := opts.readState(t)
			updateState(st)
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
