package rpc

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// PagedQuery manages cursor- or token-based infinite/paginated queries with
// reactive signals, concurrent duplicate FetchNext prevention, and stale
// response rejection across Refresh/Reset.
type PagedQuery[PageParam, PageData any] struct {
	fetch        func(context.Context, PageParam) (PageData, error)
	initialParam PageParam
	nextParam    func(last PageData) (PageParam, bool)
	baseCtx      context.Context

	pagesSig       *rx.Signal[[]PageData]
	loadingSig     *rx.Signal[bool]
	loadingMoreSig *rx.Signal[bool]
	errSig         *rx.Signal[error]
	hasMoreSig     *rx.Signal[bool]

	pubMu sync.Mutex // always locked before mu when publishing signal updates
	mu    sync.Mutex

	generation   uint64
	pages        []PageData
	nextParamVal PageParam
	hasNext      bool
	hasFetched   bool
	inFlight     bool
	cancelCur    context.CancelFunc
}

// NewPagedQuery constructs a PagedQuery backed by query, starting from
// initialParam and using nextParam to compute each subsequent page token.
func NewPagedQuery[PageParam, PageData any](
	query *QueryDef[PageParam, PageData],
	initialParam PageParam,
	nextParam func(last PageData) (PageParam, bool),
) *PagedQuery[PageParam, PageData] {
	var fetch func(context.Context, PageParam) (PageData, error)
	if query != nil {
		fetch = query.Call
	}
	return NewPagedQueryFunc(initialParam, fetch, nextParam)
}

// NewPagedQueryFunc constructs a PagedQuery backed by a custom fetch function.
func NewPagedQueryFunc[PageParam, PageData any](
	initialParam PageParam,
	fetch func(context.Context, PageParam) (PageData, error),
	nextParam func(last PageData) (PageParam, bool),
) *PagedQuery[PageParam, PageData] {
	return &PagedQuery[PageParam, PageData]{
		fetch:          fetch,
		initialParam:   initialParam,
		nextParam:      nextParam,
		pagesSig:       rx.NewEqual[[]PageData](nil, nil),
		loadingSig:     rx.New(false),
		loadingMoreSig: rx.New(false),
		errSig:         rx.NewEqual[error](nil, func(a, b error) bool { return a == b }),
		hasMoreSig:     rx.New(true),
		hasNext:        true,
	}
}

// UsePagedQuery constructs a PagedQuery bound to ctx's *rx.Runtime and *rx.Owner.
// In-flight fetches are automatically cancelled when the owner is disposed, and
// signal updates are batched against ctx's reactive runtime.
func UsePagedQuery[PageParam, PageData any](
	ctx context.Context,
	query *QueryDef[PageParam, PageData],
	initialParam PageParam,
	nextParam func(last PageData) (PageParam, bool),
) *PagedQuery[PageParam, PageData] {
	pq := NewPagedQuery(query, initialParam, nextParam)
	pq.baseCtx = ctx
	if ctx != nil {
		if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
			owner.OnCleanup(pq.cancelInFlight)
		}
		if query != nil && query.m != nil && len(query.m.tags) > 0 {
			if cache, ok := QueryCacheFromContext(ctx); ok && cache != nil {
				cache.registerProcTags(query.m.name, query.m.tags)
			}
		}
	}
	return pq
}

// Pages returns the accumulated slice of loaded pages.
func (pq *PagedQuery[PageParam, PageData]) Pages(t *rx.Track) []PageData {
	return pq.pagesSig.Get(t)
}

// loadingGetter returns a reactive getter that is true during the initial page load
// or while Refresh is in flight.
func (pq *PagedQuery[PageParam, PageData]) loadingGetter() rx.Getter[bool] {
	return pq.loadingSig.Get
}

// loadingMoreGetter returns a reactive getter that is true while FetchNext is loading
// a subsequent page after at least one page has already been loaded.
func (pq *PagedQuery[PageParam, PageData]) loadingMoreGetter() rx.Getter[bool] {
	return pq.loadingMoreSig.Get
}

// errorGetter returns a reactive getter for the last fetch error, if any.
func (pq *PagedQuery[PageParam, PageData]) errorGetter() rx.Getter[error] {
	return pq.errSig.Get
}

// hasMoreGetter returns a reactive getter indicating whether more pages are available.
func (pq *PagedQuery[PageParam, PageData]) hasMoreGetter() rx.Getter[bool] {
	return pq.hasMoreSig.Get
}

func (pq *PagedQuery[PageParam, PageData]) batch(ctx context.Context, fn func()) {
	if ctx != nil {
		if rt, ok := rx.RuntimeFromContext(ctx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	if pq.baseCtx != nil {
		if rt, ok := rx.RuntimeFromContext(pq.baseCtx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	fn()
}

func (pq *PagedQuery[PageParam, PageData]) publishIfGen(ctx context.Context, gen uint64, fn func()) {
	pq.pubMu.Lock()
	defer pq.pubMu.Unlock()

	pq.mu.Lock()
	current := pq.generation == gen
	pq.mu.Unlock()
	if !current {
		return
	}
	pq.batch(ctx, fn)
}

func (pq *PagedQuery[PageParam, PageData]) cancelInFlight() {
	pq.mu.Lock()
	pq.generation++
	if pq.cancelCur != nil {
		pq.cancelCur()
		pq.cancelCur = nil
	}
	pq.inFlight = false
	pq.mu.Unlock()
}

// FetchNext loads the next page (or the initial page if none have been loaded).
// Concurrent duplicate FetchNext calls while a fetch is already in flight are
// ignored and return nil. If Reset or Refresh runs while FetchNext is in flight,
// the stale response is discarded cleanly without mutating state.
func (pq *PagedQuery[PageParam, PageData]) FetchNext(ctx context.Context) error {
	if pq == nil || pq.fetch == nil {
		return errcode.New(errcode.RPCUnregistered, "paged query is nil", nil)
	}
	if ctx == nil {
		if pq.baseCtx != nil {
			ctx = pq.baseCtx
		} else {
			ctx = context.Background()
		}
	}

	pq.mu.Lock()
	if !pq.hasNext || pq.inFlight {
		pq.mu.Unlock()
		return nil
	}
	pq.inFlight = true
	gen := pq.generation
	isFirst := !pq.hasFetched
	param := pq.initialParam
	if !isFirst {
		param = pq.nextParamVal
	}
	fetchCtx, cancel := context.WithCancel(ctx)
	pq.cancelCur = cancel
	pq.mu.Unlock()

	pq.publishIfGen(ctx, gen, func() {
		pq.errSig.Set(nil)
		if isFirst {
			pq.loadingSig.Set(true)
			pq.loadingMoreSig.Set(false)
		} else {
			pq.loadingMoreSig.Set(true)
		}
	})

	completed := false
	defer func() {
		cancel()
		if !completed {
			pq.pubMu.Lock()
			defer pq.pubMu.Unlock()
			pq.mu.Lock()
			if pq.generation == gen {
				pq.inFlight = false
				pq.cancelCur = nil
				pq.mu.Unlock()
				pq.batch(ctx, func() {
					pq.loadingSig.Set(false)
					pq.loadingMoreSig.Set(false)
				})
			} else {
				pq.mu.Unlock()
			}
		}
	}()

	page, err := pq.fetch(fetchCtx, param)
	completed = true

	pq.pubMu.Lock()
	defer pq.pubMu.Unlock()

	pq.mu.Lock()
	if pq.generation != gen {
		pq.mu.Unlock()
		return nil
	}
	pq.inFlight = false
	pq.cancelCur = nil

	if err != nil {
		pq.mu.Unlock()
		pq.batch(ctx, func() {
			pq.loadingSig.Set(false)
			pq.loadingMoreSig.Set(false)
			pq.errSig.Set(err)
		})
		return err
	}

	nextPages := make([]PageData, len(pq.pages)+1)
	copy(nextPages, pq.pages)
	nextPages[len(pq.pages)] = page
	pq.pages = nextPages
	pq.hasFetched = true

	var nextP PageParam
	var more bool
	if pq.nextParam != nil {
		nextP, more = pq.nextParam(page)
	}
	pq.nextParamVal = nextP
	pq.hasNext = more
	pq.mu.Unlock()

	pq.batch(ctx, func() {
		pq.pagesSig.Set(nextPages)
		pq.hasMoreSig.Set(more)
		pq.errSig.Set(nil)
		pq.loadingSig.Set(false)
		pq.loadingMoreSig.Set(false)
	})
	return nil
}

// Refresh cancels any in-flight fetch (rejecting any stale response), re-fetches
// the first page from initialParam (bypassing stale cache), and replaces the
// accumulated pages with the refreshed first page on success.
func (pq *PagedQuery[PageParam, PageData]) Refresh(ctx context.Context) error {
	if pq == nil || pq.fetch == nil {
		return errcode.New(errcode.RPCUnregistered, "paged query is nil", nil)
	}
	if ctx == nil {
		if pq.baseCtx != nil {
			ctx = pq.baseCtx
		} else {
			ctx = context.Background()
		}
	}

	pq.mu.Lock()
	pq.generation++
	gen := pq.generation
	if pq.cancelCur != nil {
		pq.cancelCur()
		pq.cancelCur = nil
	}
	pq.inFlight = true
	fetchCtx, cancel := context.WithCancel(withForceRefresh(ctx))
	pq.cancelCur = cancel
	param := pq.initialParam
	pq.mu.Unlock()

	pq.publishIfGen(ctx, gen, func() {
		pq.errSig.Set(nil)
		pq.loadingSig.Set(true)
		pq.loadingMoreSig.Set(false)
	})

	completed := false
	defer func() {
		cancel()
		if !completed {
			pq.pubMu.Lock()
			defer pq.pubMu.Unlock()
			pq.mu.Lock()
			if pq.generation == gen {
				pq.inFlight = false
				pq.cancelCur = nil
				pq.mu.Unlock()
				pq.batch(ctx, func() {
					pq.loadingSig.Set(false)
					pq.loadingMoreSig.Set(false)
				})
			} else {
				pq.mu.Unlock()
			}
		}
	}()

	page, err := pq.fetch(fetchCtx, param)
	completed = true

	pq.pubMu.Lock()
	defer pq.pubMu.Unlock()

	pq.mu.Lock()
	if pq.generation != gen {
		pq.mu.Unlock()
		return nil
	}
	pq.inFlight = false
	pq.cancelCur = nil

	if err != nil {
		pq.mu.Unlock()
		pq.batch(ctx, func() {
			pq.loadingSig.Set(false)
			pq.loadingMoreSig.Set(false)
			pq.errSig.Set(err)
		})
		return err
	}

	nextPages := []PageData{page}
	pq.pages = nextPages
	pq.hasFetched = true

	var nextP PageParam
	var more bool
	if pq.nextParam != nil {
		nextP, more = pq.nextParam(page)
	}
	pq.nextParamVal = nextP
	pq.hasNext = more
	pq.mu.Unlock()

	pq.batch(ctx, func() {
		pq.pagesSig.Set(nextPages)
		pq.hasMoreSig.Set(more)
		pq.errSig.Set(nil)
		pq.loadingSig.Set(false)
		pq.loadingMoreSig.Set(false)
	})
	return nil
}

// Reset clears all loaded pages and errors, cancels any in-flight fetch (so its
// stale response is dropped), and resets the query back to its initial state.
func (pq *PagedQuery[PageParam, PageData]) Reset() {
	if pq == nil {
		return
	}

	pq.pubMu.Lock()
	defer pq.pubMu.Unlock()

	pq.mu.Lock()
	pq.generation++
	if pq.cancelCur != nil {
		pq.cancelCur()
		pq.cancelCur = nil
	}
	pq.inFlight = false
	pq.pages = nil
	pq.hasFetched = false
	pq.hasNext = true
	var zeroParam PageParam
	pq.nextParamVal = zeroParam
	pq.mu.Unlock()

	pq.batch(pq.baseCtx, func() {
		pq.pagesSig.Set(nil)
		pq.loadingSig.Set(false)
		pq.loadingMoreSig.Set(false)
		pq.errSig.Set(nil)
		pq.hasMoreSig.Set(true)
	})
}
