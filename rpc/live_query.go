package rpc

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Proc is a convenience alias for *QueryDef[In, Out].
type Proc[In, Out any] = *QueryDef[In, Out]

// StreamProc is a convenience alias for *StreamDef[In, Delta].
type StreamProc[In, Delta any] = *StreamDef[In, Delta]

type liveQueryBaseConfig struct {
	client  *Client
	cache   *QueryCache
	tags    []string
	onError func(error)
}

type liveQueryConfig[Out any] struct {
	liveQueryBaseConfig
	hasInitial       bool
	initialData      Out
	keepPreviousData bool
}

// LiveQueryOption configures a LiveQueryHandle created by UseLiveQuery.
type LiveQueryOption[Out any] interface {
	applyLiveQueryAny(any)
}

type commonLiveQueryOpt func(*liveQueryBaseConfig)

func (f commonLiveQueryOpt) applyLiveQueryAny(dst any) {
	if base, ok := dst.(*liveQueryBaseConfig); ok {
		f(base)
	}
}

type typedLiveQueryOpt[Out any] func(*liveQueryConfig[Out])

func (f typedLiveQueryOpt[Out]) applyLiveQueryAny(dst any) {
	if cfg, ok := dst.(*liveQueryConfig[Out]); ok {
		f(cfg)
	}
}

// WithLiveTags attaches cache invalidation tags to the live query so server or
// client tag invalidations refetch the underlying query snapshot.
func WithLiveTags(tags ...string) commonLiveQueryOpt {
	return commonLiveQueryOpt(func(c *liveQueryBaseConfig) {
		c.tags = append(c.tags, tags...)
	})
}

// WithLiveClient attaches an RPC Client to both the initial query and the live
// stream subscription.
func WithLiveClient(client *Client) commonLiveQueryOpt {
	return commonLiveQueryOpt(func(c *liveQueryBaseConfig) {
		c.client = client
	})
}

// WithLiveCache overrides the QueryCache synchronized with incoming stream deltas.
func WithLiveCache(cache *QueryCache) commonLiveQueryOpt {
	return commonLiveQueryOpt(func(c *liveQueryBaseConfig) {
		c.cache = cache
	})
}

// WithLiveOnError registers a callback invoked when the live stream encounters
// a transport or decode error.
func WithLiveOnError(fn func(error)) commonLiveQueryOpt {
	return commonLiveQueryOpt(func(c *liveQueryBaseConfig) {
		c.onError = fn
	})
}

// WithLiveInitial seeds the LiveQueryHandle with an initial value before the
// first query response or stream delta arrives.
func WithLiveInitial[Out any](v Out) LiveQueryOption[Out] {
	return typedLiveQueryOpt[Out](func(c *liveQueryConfig[Out]) {
		c.initialData = v
		c.hasInitial = true
	})
}

// WithLiveKeepPrevious preserves the previous value while refetching. Once a live
// query has data, a failed refetch does not remove it: Data stays true next to Err.
func WithLiveKeepPrevious[Out any](keep bool) LiveQueryOption[Out] {
	return typedLiveQueryOpt[Out](func(c *liveQueryConfig[Out]) {
		c.keepPreviousData = keep
	})
}

// LiveQueryHandle joins a QueryDef with a StreamDef so a cached query stays
// continuously updated as typed deltas arrive over the stream transport.
type LiveQueryHandle[Out any] struct {
	ctx  context.Context
	base *QueryHandle[Out]

	pubMu       sync.Mutex // always locked before mu when publishing signal updates
	mu          sync.Mutex
	liveVal     Out
	hasLive     bool
	liveVer     uint64
	seenBaseSeq uint64

	dataSig      *rx.Signal[Out]
	hasDataSig   *rx.Signal[bool]
	connectedSig *rx.Signal[bool]
	streamErrSig *rx.Signal[error]

	refetchFn func()
}

// UseLiveQuery executes query against in, subscribes to stream with the same
// input, and folds each incoming Delta via apply(cur, delta) into both the
// local reactive signal and the active QueryCache entry so sibling readers stay
// synchronized. The stream is owner-scoped and automatically closed when ctx is
// cancelled or its *rx.Owner is disposed.
func UseLiveQuery[In, Out, Delta any](
	ctx context.Context,
	query Proc[In, Out],
	stream StreamProc[In, Delta],
	in In,
	apply func(cur Out, delta Delta) Out,
	opts ...LiveQueryOption[Out],
) *LiveQueryHandle[Out] {
	if ctx == nil {
		ctx = context.Background()
	}

	var cfg liveQueryConfig[Out]
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if common, ok := opt.(commonLiveQueryOpt); ok {
			common.applyLiveQueryAny(&cfg.liveQueryBaseConfig)
		} else {
			opt.applyLiveQueryAny(&cfg)
		}
	}

	cache := cfg.cache
	if cache == nil {
		if c, ok := QueryCacheFromContext(ctx); ok {
			cache = c
		}
	}

	// Share a single monotonic sequence across the initial query, subsequent
	// refetches, stream deltas, and QueryCache writes so the newest data always
	// wins regardless of arrival order.
	var localSeq atomic.Uint64
	nextSeq := func() uint64 {
		if cache != nil {
			return cache.nextSeq()
		}
		return localSeq.Add(1)
	}
	initVer := nextSeq()

	queryOpts := make([]UseQueryOption, 0, 6)
	if cfg.client != nil {
		queryOpts = append(queryOpts, WithQueryClient(cfg.client))
	}
	if cache != nil {
		queryOpts = append(queryOpts, WithCache(cache))
	}
	if len(cfg.tags) > 0 {
		queryOpts = append(queryOpts, WithQueryTags(cfg.tags...))
	}
	if cfg.hasInitial {
		queryOpts = append(queryOpts, WithInitialData(cfg.initialData))
	}
	if cfg.keepPreviousData {
		queryOpts = append(queryOpts, WithKeepPreviousData(true))
	}
	queryOpts = append(queryOpts, withInitialFetchSeq(nextSeq, initVer))

	base := UseQueryStatic(ctx, query, in, queryOpts...)

	var zero Out
	initVal := zero
	if cfg.hasInitial {
		initVal = cfg.initialData
	}
	h := &LiveQueryHandle[Out]{
		ctx:          ctx,
		base:         base,
		liveVal:      initVal,
		hasLive:      cfg.hasInitial,
		dataSig:      rx.NewEqual(initVal, func(_, _ Out) bool { return false }),
		hasDataSig:   rx.New(cfg.hasInitial),
		connectedSig: rx.New(false),
		streamErrSig: rx.NewEqual[error](nil, func(a, b error) bool { return a == b }),
	}

	var encodedIn string
	if query != nil && query.m != nil {
		if raw, err := query.m.codec.Marshal(in); err == nil {
			encodedIn = string(raw)
		}
		if cache != nil {
			if len(cfg.tags) > 0 {
				cache.registerProcTags(query.m.name, cfg.tags)
			}
			if len(query.m.tags) > 0 {
				cache.registerProcTags(query.m.name, query.m.tags)
			}
		}
	}

	// Sync initial / refetched query snapshots into the live signal without
	// clobbering stream deltas that carry a newer version.
	rx.WatchSync(ctx, func(t *rx.Track) {
		val, ok := base.Data(t)
		if !ok {
			return
		}
		base.fetchMu.Lock()
		doneSeq := base.fetchDoneSeq
		doneVer := base.fetchDoneVer
		base.fetchMu.Unlock()

		h.mu.Lock()
		shouldApply := false
		var appliedVer uint64
		if doneSeq > h.seenBaseSeq {
			h.seenBaseSeq = doneSeq
			if doneVer > h.liveVer {
				h.liveVer = doneVer
				appliedVer = doneVer
				shouldApply = true
			}
		} else if !h.hasLive {
			appliedVer = h.liveVer
			shouldApply = true
		}
		if shouldApply {
			h.liveVal = val
			h.hasLive = true
		}
		h.mu.Unlock()

		if shouldApply {
			h.publishIfCurrent(appliedVer, func() {
				h.dataSig.Set(val)
				h.hasDataSig.Set(true)
			})
		}
	})

	h.refetchFn = func() {
		h.streamErrSig.Set(nil)
		base.Refetch()
	}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	if stream != nil && apply != nil && ctx.Err() == nil && (!hasOwner || owner == nil || !owner.Disposed()) {
		subCtx := ctx
		if cfg.client != nil {
			subCtx = WithClient(subCtx, cfg.client)
		}
		if cache != nil {
			subCtx = ProvideQueryCache(subCtx, cache)
		}
		subCtx, subCancel := context.WithCancel(subCtx)

		var unsubOnce sync.Once
		cleanup := func() {
			unsubOnce.Do(func() {
				subCancel()
				h.pubMu.Lock()
				h.connectedSig.Set(false)
				h.pubMu.Unlock()
			})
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

		stream.Subscribe(subCtx, in, func(delta Delta) {
			if subCtx.Err() != nil {
				return
			}
			h.mu.Lock()
			var cur Out
			if h.hasLive {
				cur = h.liveVal
			} else if val, ok := base.Data(rx.Untracked()); ok {
				cur = val
			}
			next := apply(cur, delta)
			var deltaVer uint64
			if cache != nil && query != nil && query.m != nil {
				deltaVer = cache.storeLive(query.m, encodedIn, next, time.Now())
			} else {
				deltaVer = nextSeq()
			}
			h.liveVal = next
			h.hasLive = true
			if deltaVer > h.liveVer {
				h.liveVer = deltaVer
			}
			h.mu.Unlock()

			h.pubMu.Lock()
			h.mu.Lock()
			current := h.liveVer == deltaVer
			h.mu.Unlock()
			if subCtx.Err() == nil {
				h.batch(func() {
					if current {
						h.dataSig.Set(next)
						h.hasDataSig.Set(true)
					}
					h.connectedSig.Set(true)
					h.streamErrSig.Set(nil)
				})
			}
			h.pubMu.Unlock()
		}, func(err error) {
			if subCtx.Err() != nil {
				return
			}
			h.pubMu.Lock()
			active := subCtx.Err() == nil
			if active {
				h.batch(func() {
					h.connectedSig.Set(false)
					h.streamErrSig.Set(err)
				})
			}
			h.pubMu.Unlock()
			if active && cfg.onError != nil {
				cfg.onError(err)
			}
		})
	}

	return h
}

func (h *LiveQueryHandle[Out]) publishIfCurrent(ver uint64, fn func()) {
	h.pubMu.Lock()
	defer h.pubMu.Unlock()

	h.mu.Lock()
	current := h.liveVer == ver
	h.mu.Unlock()
	if !current {
		return
	}
	h.batch(fn)
}

func (h *LiveQueryHandle[Out]) batch(fn func()) {
	if h.ctx != nil {
		if rt, ok := rx.RuntimeFromContext(h.ctx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	fn()
}

// Data returns the latest live or query-resolved value and whether one exists,
// and subscribes t.
func (h *LiveQueryHandle[Out]) Data(t *rx.Track) (Out, bool) {
	if h == nil {
		var zero Out
		return zero, false
	}
	if h.hasDataSig.Get(t) {
		return h.dataSig.Get(t), true
	}
	return h.base.Data(t)
}

// Value returns the latest live or query-resolved value (or zero value if
// unresolved) and subscribes t.
func (h *LiveQueryHandle[Out]) Value(t *rx.Track) Out {
	v, _ := h.Data(t)
	return v
}

// IsLoading reports whether the underlying query currently has a fetch in flight,
// and subscribes t.
func (h *LiveQueryHandle[Out]) IsLoading(t *rx.Track) bool {
	if h == nil {
		return false
	}
	return h.base.IsLoading(t)
}

// Err returns the most recent stream or query error, if any, and subscribes t.
func (h *LiveQueryHandle[Out]) Err(t *rx.Track) error {
	if h == nil {
		return nil
	}
	if err := h.streamErrSig.Get(t); err != nil {
		return err
	}
	return h.base.Err(t)
}

// IsConnected reports whether the live stream is currently active and healthy,
// and subscribes t.
func (h *LiveQueryHandle[Out]) IsConnected(t *rx.Track) bool {
	if h == nil {
		return false
	}
	return h.connectedSig.Get(t)
}

// Refetch triggers a forced refresh of the underlying query snapshot.
func (h *LiveQueryHandle[Out]) Refetch() {
	if h != nil && h.refetchFn != nil {
		h.refetchFn()
	}
}
