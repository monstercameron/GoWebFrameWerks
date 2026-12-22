package rpc

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ProvideQueryCache attaches cache to ctx via rx.Provide so UseQuery,
// UseMutation, and other RPC helpers share the same QueryCache. Unlike
// WithQueryCache, the caller retains ownership of cache and it is not cleared
// automatically when a child Owner is disposed.
func ProvideQueryCache(ctx context.Context, cache *QueryCache) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if cache == nil {
		return ctx
	}
	return rx.Provide(ctx, queryCacheKey, cache)
}

// ============================================================================
// UseQuery / QueryHandle
// ============================================================================

type queryHandleConfig struct {
	client           *Client
	cache            *QueryCache
	tags             []string
	hasInitial       bool
	initialData      any
	keepPreviousData bool
	keepDataOnError  bool
	initFetchVer     uint64
	nextFetchSeq     func() uint64
}

// UseQueryOption configures a QueryHandle created by UseQuery or UseQueryStatic.
type UseQueryOption interface {
	applyQuery(*queryHandleConfig)
}

type queryHandleOptFn func(*queryHandleConfig)

func (f queryHandleOptFn) applyQuery(c *queryHandleConfig) { f(c) }

// WithQueryClient attaches an RPC Client to requests executed by the QueryHandle.
func WithQueryClient(c *Client) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.client = c
	})
}

// WithCache overrides the QueryCache used for caching and tag invalidation.
// When omitted, the cache from ctx (via QueryCacheFromContext) is used.
func WithCache(cache *QueryCache) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.cache = cache
	})
}

// WithQueryTags attaches additional cache invalidation tags to the QueryHandle.
// These are combined with any tags declared on the QueryDef via WithTags.
func WithQueryTags(tags ...string) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.tags = append(cfg.tags, tags...)
	})
}

// WithInitialData seeds the QueryHandle with an initial resolved value before
// its first manual or reactive refetch.
func WithInitialData[Out any](v Out) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.initialData = v
		cfg.hasInitial = true
	})
}

// WithKeepPreviousData preserves the previous resolved value while refetching.
// When the refetch fails, Data reports ok == false; see WithKeepDataOnError.
func WithKeepPreviousData(keep bool) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.keepPreviousData = keep
	})
}

// WithKeepDataOnError keeps the last resolved value available after a failed
// refetch, next to Err. When keep is true it includes WithKeepPreviousData. The
// value is dropped when the failed load was for another input. Read Err
// separately from Data, because Data stays true after an error. It is
// rx.WithKeepOnError for a QueryHandle.
func WithKeepDataOnError(keep bool) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.keepDataOnError = keep
	})
}

func withInitialFetchSeq(next func() uint64, initVer uint64) UseQueryOption {
	return queryHandleOptFn(func(cfg *queryHandleConfig) {
		cfg.nextFetchSeq = next
		cfg.initFetchVer = initVer
	})
}

type optimisticPatch[Out any] struct {
	id    uint64
	epoch uint64
	fn    func(Out) Out
	val   Out
}

// QueryHandle provides a unified reactive handle around an RPC QueryDef with
// tag-based invalidation and synchronous optimistic overlays with exact rollback.
type QueryHandle[Out any] struct {
	ctx    context.Context
	res    *rx.Resource[Out]
	client *Client
	cache  *QueryCache
	tags   []string

	refetchFn func()

	optMu        sync.Mutex
	optNextID    uint64
	optEpoch     uint64
	optPatches   []optimisticPatch[Out]
	optActiveSig *rx.Signal[bool]
	optValSig    *rx.Signal[Out]

	fetchMu      sync.Mutex
	fetchDoneSeq uint64
	fetchDoneVer uint64
	seenDoneSeq  uint64
	fetchEpoch   uint64
}

// UseQuery creates a reactive QueryHandle bound to ctx's *rx.Owner that
// re-fetches automatically when input(t) changes or when any of the query's
// invalidation tags are invalidated on the active QueryCache.
func UseQuery[In, Out any](ctx context.Context, def *QueryDef[In, Out], input rx.Getter[In], opts ...UseQueryOption) *QueryHandle[Out] {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg queryHandleConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyQuery(&cfg)
		}
	}

	cache := cfg.cache
	if cache == nil {
		if c, ok := QueryCacheFromContext(ctx); ok {
			cache = c
		}
	}

	var rawTags []string
	if def != nil {
		rawTags = append(rawTags, def.Tags()...)
	}
	rawTags = append(rawTags, cfg.tags...)
	tags := dedupNonEmptyStrings(rawTags)

	var zero Out
	h := &QueryHandle[Out]{
		ctx:          ctx,
		client:       cfg.client,
		cache:        cache,
		tags:         tags,
		optActiveSig: rx.New(false),
		optValSig:    rx.NewEqual(zero, func(_, _ Out) bool { return false }),
	}

	var (
		mu        sync.Mutex
		byKey     = make(map[string]In)
		lastKey   string
		hasKey    bool
		force     bool
		initVer   = cfg.initFetchVer
		nextSeqFn = cfg.nextFetchSeq
	)

	keyGetter := func(t *rx.Track) string {
		var val In
		if input != nil {
			val = input(t)
		}
		var raw []byte
		var err error
		if def != nil && def.m != nil && def.m.codec != nil {
			raw, err = def.m.codec.Marshal(val)
		}
		if err != nil {
			return ""
		}
		k := string(raw)
		mu.Lock()
		byKey[k] = val
		lastKey = k
		hasKey = true
		mu.Unlock()
		return k
	}

	resOpts := make([]rx.ResourceOption[Out], 0, 3)
	if cfg.hasInitial {
		if typed, ok := cfg.initialData.(Out); ok {
			resOpts = append(resOpts, rx.WithInitial(typed))
		}
	}
	if cfg.keepPreviousData {
		resOpts = append(resOpts, rx.WithKeepPrevious[Out]())
	}
	if cfg.keepDataOnError {
		resOpts = append(resOpts, rx.WithKeepOnError[Out]())
	}

	h.res = rx.NewResourceSource[string, Out](ctx, keyGetter, func(fctx context.Context, key string) (Out, error) {
		if def == nil {
			var zeroOut Out
			return zeroOut, errcode.New(errcode.RPCUnregistered, "rpc query is nil", nil)
		}
		mu.Lock()
		val := byKey[key]
		isForce := force
		force = false
		var fetchVer uint64
		if !isForce && initVer > 0 {
			fetchVer = initVer
			initVer = 0
		} else {
			initVer = 0
		}
		mu.Unlock()

		if fetchVer == 0 {
			if nextSeqFn != nil {
				fetchVer = nextSeqFn()
			} else if h.cache != nil {
				fetchVer = h.cache.nextSeq()
			}
		}

		h.optMu.Lock()
		startEpoch := h.optEpoch
		h.optMu.Unlock()

		callCtx := fctx
		if h.client != nil {
			callCtx = WithClient(callCtx, h.client)
		}
		if h.cache != nil {
			callCtx = ProvideQueryCache(callCtx, h.cache)
		}
		if isForce {
			callCtx = withForceRefresh(callCtx)
		}
		if fetchVer > 0 {
			callCtx = withFetchVersion(callCtx, fetchVer)
		}

		out, err := def.Call(callCtx, val)
		if err == nil {
			h.fetchMu.Lock()
			h.fetchDoneSeq++
			if fetchVer > h.fetchDoneVer {
				h.fetchDoneVer = fetchVer
			}
			if startEpoch > h.fetchEpoch {
				h.fetchEpoch = startEpoch
			}
			h.fetchMu.Unlock()
		}
		return out, err
	}, resOpts...)

	// Clear optimistic patches that predate a newly resolved server response.
	rx.WatchSync(ctx, func(t *rx.Track) {
		st := h.res.State(t)
		_, ok := h.res.Data(t)
		if st != rx.ResourceReady || !ok {
			return
		}
		h.fetchMu.Lock()
		if h.fetchDoneSeq <= h.seenDoneSeq {
			h.fetchMu.Unlock()
			return
		}
		h.seenDoneSeq = h.fetchDoneSeq
		clearUpTo := h.fetchEpoch
		h.fetchMu.Unlock()

		h.clearOptimisticUpTo(clearUpTo)
	})

	h.refetchFn = func() {
		mu.Lock()
		ready := hasKey
		if ready {
			force = true
		}
		mu.Unlock()
		if ready {
			h.res.Refetch()
		}
	}

	if h.cache != nil && def != nil && def.m != nil {
		if len(h.tags) > 0 {
			h.cache.registerProcTags(def.m.name, h.tags)
		}
		owner, hasOwner := rx.OwnerFromContext(ctx)
		if ctx.Err() == nil && (!hasOwner || owner == nil || !owner.Disposed()) {
			unsub := h.cache.subscribeInvalidation(def.m.name, func(targetKey string) {
				mu.Lock()
				cur := lastKey
				ready := hasKey
				match := ready && (targetKey == "" || targetKey == cur)
				if match {
					force = true
				}
				mu.Unlock()
				if match {
					h.res.Refetch()
				}
			})
			var unsubOnce sync.Once
			cleanup := func() {
				unsubOnce.Do(unsub)
			}
			if hasOwner && owner != nil {
				owner.OnCleanup(cleanup)
			}
			if ctx.Done() != nil {
				stopAfter := context.AfterFunc(ctx, cleanup)
				if hasOwner && owner != nil {
					owner.OnCleanup(func() { stopAfter() })
				}
			}
		}
	}

	return h
}

// UseQueryStatic creates a QueryHandle for a static input value.
func UseQueryStatic[In, Out any](ctx context.Context, def *QueryDef[In, Out], input In, opts ...UseQueryOption) *QueryHandle[Out] {
	return UseQuery(ctx, def, func(*rx.Track) In { return input }, opts...)
}

func (h *QueryHandle[Out]) batch(fn func()) {
	if h.ctx != nil {
		if rt, ok := rx.RuntimeFromContext(h.ctx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	fn()
}

func (h *QueryHandle[Out]) clearOptimisticUpTo(epoch uint64) {
	var zero Out
	h.optMu.Lock()
	if len(h.optPatches) == 0 {
		h.optMu.Unlock()
		return
	}
	kept := h.optPatches[:0]
	for _, p := range h.optPatches {
		if p.epoch > epoch {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(h.optPatches) {
		h.optMu.Unlock()
		return
	}
	h.optPatches = kept
	var active bool
	var val Out
	if len(h.optPatches) > 0 {
		active = true
		val = h.optPatches[len(h.optPatches)-1].val
	}
	h.optMu.Unlock()

	h.batch(func() {
		if active {
			h.optValSig.Set(val)
			h.optActiveSig.Set(true)
			return
		}
		h.optValSig.Set(zero)
		h.optActiveSig.Set(false)
	})
}

// Data returns (value, true) when a resolved or optimistic value is available,
// and subscribes t.
func (h *QueryHandle[Out]) Data(t *rx.Track) (Out, bool) {
	if h == nil {
		var zero Out
		return zero, false
	}
	if h.optActiveSig.Get(t) {
		return h.optValSig.Get(t), true
	}
	return h.res.Data(t)
}

// Value returns the current optimistic or resolved value (or zero value if
// unresolved) and subscribes t.
func (h *QueryHandle[Out]) Value(t *rx.Track) Out {
	if h == nil {
		var zero Out
		return zero
	}
	if h.optActiveSig.Get(t) {
		return h.optValSig.Get(t)
	}
	return h.res.Get(t)
}

// IsLoading reports whether a fetch is currently in flight and subscribes t.
func (h *QueryHandle[Out]) IsLoading(t *rx.Track) bool {
	if h == nil {
		return false
	}
	return h.res.IsLoading(t)
}

// Err returns the last fetch error, if any, and subscribes t.
func (h *QueryHandle[Out]) Err(t *rx.Track) error {
	if h == nil {
		return nil
	}
	return h.res.Err(t)
}

// IsReady reports whether a resolved or optimistic value is available and subscribes t.
func (h *QueryHandle[Out]) IsReady(t *rx.Track) bool {
	if h == nil {
		return false
	}
	if h.optActiveSig.Get(t) {
		return true
	}
	_, ok := h.res.Data(t)
	return ok
}

// Refetch triggers a forced refresh of the query, cancelling any prior in-flight fetch.
func (h *QueryHandle[Out]) Refetch() {
	if h != nil && h.refetchFn != nil {
		h.refetchFn()
	}
}

// optBaseLocked returns the value the patch at idx is applied to: the patch below
// it, or the resolved query data. The caller holds optMu.
func (h *QueryHandle[Out]) optBaseLocked(idx int) Out {
	if idx > 0 {
		return h.optPatches[idx-1].val
	}
	v, _ := h.res.PeekData()
	return v
}

// SetOptimistic synchronously applies fn to the live query value and returns an
// idempotent rollback closure that restores the prior state. Rolling back a
// patch that is not the newest re-applies the newer patches' functions to the
// remaining state, so fn must be pure: it may run more than once.
func (h *QueryHandle[Out]) SetOptimistic(fn func(Out) Out) (rollback func()) {
	if h == nil || fn == nil {
		return func() {}
	}

	h.optMu.Lock()
	var prev Out
	if len(h.optPatches) > 0 {
		prev = h.optPatches[len(h.optPatches)-1].val
	} else {
		prev, _ = h.res.PeekData()
	}
	next := fn(prev)
	h.optNextID++
	id := h.optNextID
	h.optEpoch++
	epoch := h.optEpoch
	h.optPatches = append(h.optPatches, optimisticPatch[Out]{
		id:    id,
		epoch: epoch,
		fn:    fn,
		val:   next,
	})
	h.optMu.Unlock()

	h.batch(func() {
		h.optValSig.Set(next)
		h.optActiveSig.Set(true)
	})

	var once sync.Once
	return func() {
		once.Do(func() {
			var zero Out
			h.optMu.Lock()
			idx := -1
			for i, p := range h.optPatches {
				if p.id == id {
					idx = i
					break
				}
			}
			if idx < 0 {
				h.optMu.Unlock()
				return
			}
			isTop := idx == len(h.optPatches)-1
			h.optPatches = append(h.optPatches[:idx], h.optPatches[idx+1:]...)

			if !isTop {
				// Later patches were computed from the patch just removed. Re-apply
				// them on the patch below it, so the visible value drops the
				// rolled-back change instead of still showing its effect.
				base := h.optBaseLocked(idx)
				for i := idx; i < len(h.optPatches); i++ {
					h.optPatches[i].val = h.optPatches[i].fn(base)
					base = h.optPatches[i].val
				}
				top := h.optPatches[len(h.optPatches)-1].val
				h.optMu.Unlock()
				h.batch(func() {
					h.optValSig.Set(top)
					h.optActiveSig.Set(true)
				})
				return
			}
			var active bool
			var restoreVal Out
			if len(h.optPatches) > 0 {
				active = true
				restoreVal = h.optPatches[len(h.optPatches)-1].val
			}
			h.optMu.Unlock()

			h.batch(func() {
				if active {
					h.optValSig.Set(restoreVal)
					h.optActiveSig.Set(true)
					return
				}
				h.optValSig.Set(zero)
				h.optActiveSig.Set(false)
			})
		})
	}
}
