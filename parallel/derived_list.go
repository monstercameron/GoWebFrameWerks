package parallel

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const derivedFilterChunkSize = 256

// DerivedListOptions configures an asynchronously computed reactive view
// created by DeriveList.
type DerivedListOptions[K comparable, T any] struct {
	// Pool optionally specifies the worker *Pool used to execute TaskName.
	// When nil (or when TaskName is empty / unregistered), filtering and sorting
	// fall back cleanly to an asynchronous chunked goroutine.
	Pool *Pool
	// TaskName optionally names a TaskDef[[]T, []T] registered on Pool's Registry
	// to execute the filter/sort workload off the main thread.
	TaskName string
	// Filter optionally selects items included in the derived list when running
	// locally (or when no registered TaskName is supplied).
	Filter func(T) bool
	// Compare optionally defines a three-way comparator (<0, 0, >0) passed to
	// slices.SortStableFunc when running locally.
	Compare func(a, b T) int
	// Deps optionally reads reactive control signals (for example, a search query
	// or sort column). Changes to Deps cancel any pending throttled data rebuild
	// and dispatch immediately.
	Deps func(*rx.Track)
	// Throttle optionally coalesces rapid source mutations before dispatching a
	// background rebuild. Zero dispatches immediately on every update.
	Throttle time.Duration
	// Key extracts the unique primary key of type K for each item in the derived
	// KeyedList.
	Key func(T) K
}

// DeriveList creates a reactive derived *rx.KeyedList[K, T] over src together
// with a pending *rx.Signal[bool] that is true while a background rebuild is in
// flight.
//
// DeriveList subscribes zero-copy to src.ContentVersion and opts.Deps,
// snapshots source items via PeekLen + At(rx.Untracked()), and dispatches
// filter/sort work asynchronously to opts.Pool (when opts.TaskName is registered)
// or to a panic-contained, chunked fallback goroutine.
//
// A monotonic generation counter and per-run cancel context guarantee that
// stale or out-of-order completions never overwrite newer results. All watchers,
// timers, and in-flight work are canceled automatically when ctx is canceled or
// its attached rx.Owner disposes.
func DeriveList[K comparable, T any](ctx context.Context, src *rx.KeyedList[K, T], opts DerivedListOptions[K, T]) (*rx.KeyedList[K, T], *rx.Signal[bool]) {
	if ctx == nil {
		ctx = context.Background()
	}

	keyFn := opts.Key
	if keyFn == nil {
		var zero K
		keyFn = func(T) K { return zero }
	}

	derived := rx.NewKeyedListEqual[K, T](nil, keyFn, nil)
	pending := rx.New(false)
	if src == nil {
		return derived, pending
	}

	pool := opts.Pool
	if pool == nil {
		if ctxPool, ok := poolFromContext(ctx); ok {
			pool = ctxPool
		}
	}

	var (
		mu         sync.Mutex
		disposed   atomic.Bool
		gen        atomic.Uint64
		lastVer    atomic.Uint64
		activeStop context.CancelFunc
		stopCtx    func() bool
	)

	isDisposed := func() bool {
		return disposed.Load() || ctx.Err() != nil
	}

	shutdown := func() {
		if !disposed.CompareAndSwap(false, true) {
			return
		}
		mu.Lock()
		sa := stopCtx
		stopCtx = nil
		stop := activeStop
		activeStop = nil
		mu.Unlock()
		if sa != nil {
			sa()
		}
		if stop != nil {
			stop()
		}
		gen.Add(1)
		pending.Set(false)
	}

	var runner taskRunner
	if pool != nil && opts.TaskName != "" && pool.reg != nil {
		if r, ok := pool.reg.lookupTask(opts.TaskName); ok {
			runner = r
		}
	}

	dispatch := func() {
		if isDisposed() {
			return
		}
		untracked := rx.Untracked()
		ver := src.ContentVersion(untracked)
		n := src.PeekLen()
		snap := make([]T, 0, n)
		for i := 0; i < n; i++ {
			item, ok := src.At(untracked, i)
			if !ok {
				break
			}
			snap = append(snap, item)
		}

		myGen := gen.Add(1)
		lastVer.Store(ver)

		runCtx, runCancel := context.WithCancel(ctx)
		mu.Lock()
		if disposed.Load() || ctx.Err() != nil {
			mu.Unlock()
			runCancel()
			return
		}
		prevStop := activeStop
		activeStop = runCancel
		mu.Unlock()
		if prevStop != nil {
			prevStop()
		}

		pending.Set(true)
		go func() {
			defer runCancel()

			var (
				result []T
				err    error
			)

			func() {
				defer func() {
					if r := recover(); r != nil {
						err = panicToWorkerDied(r)
					}
				}()

				if runner != nil && pool != nil {
					var out any
					out, err = pool.execTask(runCtx, opts.TaskName, runner, snap)
					if err == nil {
						if typed, ok := out.([]T); ok {
							result = typed
						} else if out == nil {
							result = nil
						} else {
							err = ErrRejected
						}
					}
					return
				}

				result, err = filterAndSortChunked(runCtx, snap, opts.Filter, opts.Compare, func() bool {
					return gen.Load() != myGen || isDisposed()
				})
			}()

			// Ignore stale, canceled, or disposed completions so out-of-order
			// worker responses can never overwrite newer results.
			if isDisposed() || gen.Load() != myGen {
				return
			}

			mu.Lock()
			if gen.Load() == myGen {
				activeStop = nil
			}
			mu.Unlock()

			if err != nil {
				pending.Set(false)
				return
			}

			derived.SetAll(result)
			if gen.Load() == myGen && !isDisposed() {
				pending.Set(false)
			}
		}()
	}

	// Register lifecycle cleanup before launching the initial dispatch.
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil {
		if owner.Disposed() || ctx.Err() != nil {
			disposed.Store(true)
			return derived, pending
		}
		owner.OnCleanup(shutdown)
	}
	if ctx.Done() != nil {
		mu.Lock()
		if !disposed.Load() {
			stopCtx = context.AfterFunc(ctx, shutdown)
		}
		mu.Unlock()
	}

	// Trigger initial asynchronous build.
	dispatch()

	if !hasOwner || owner == nil || owner.Disposed() || ctx.Err() != nil {
		return derived, pending
	}

	var throttler *rx.Throttler
	if opts.Throttle > 0 {
		throttler = rx.NewThrottler(ctx, opts.Throttle, func() {
			if isDisposed() {
				return
			}
			if src.ContentVersion(rx.Untracked()) == lastVer.Load() {
				return
			}
			dispatch()
		})
	}

	if opts.Deps != nil {
		depsInit := false
		rx.WatchSync(ctx, func(t *rx.Track) {
			opts.Deps(t)
			if !depsInit {
				depsInit = true
				return
			}
			if isDisposed() {
				return
			}
			if throttler != nil {
				throttler.Cancel()
			}
			dispatch()
		})
	}

	contentInit := false
	rx.WatchSync(ctx, func(t *rx.Track) {
		ver := src.ContentVersion(t)
		if !contentInit {
			contentInit = true
			return
		}
		if isDisposed() {
			return
		}
		if ver == lastVer.Load() {
			return
		}
		if throttler != nil {
			throttler.Trigger()
		} else {
			dispatch()
		}
	})

	return derived, pending
}

func filterAndSortChunked[T any](
	ctx context.Context,
	src []T,
	filter func(T) bool,
	compare func(a, b T) int,
	stale func() bool,
) ([]T, error) {
	if ctx.Err() != nil || stale() {
		return nil, context.Canceled
	}

	var out []T
	if filter == nil {
		if len(src) > 0 {
			out = make([]T, len(src))
			copy(out, src)
		}
	} else {
		for i, item := range src {
			if i%derivedFilterChunkSize == 0 && (ctx.Err() != nil || stale()) {
				return nil, context.Canceled
			}
			if filter(item) {
				out = append(out, item)
			}
		}
	}

	if ctx.Err() != nil || stale() {
		return nil, context.Canceled
	}
	if compare != nil && len(out) > 1 {
		slices.SortStableFunc(out, compare)
	}
	if ctx.Err() != nil || stale() {
		return nil, context.Canceled
	}
	return out, nil
}
