package rx

import (
	"context"
	"slices"
	"time"
)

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

	if ctx.Done() != nil {
		stopCtx := context.AfterFunc(ctx, func() {
			disposed.Store(true)
		})
		owner.OnCleanup(func() {
			disposed.Store(true)
			stopCtx()
		})
	} else {
		owner.OnCleanup(func() {
			disposed.Store(true)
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
			rebuild()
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
			rebuild()
		}
	})

	return derived
}
