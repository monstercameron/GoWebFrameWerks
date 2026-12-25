package rpc

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Call executes the query, using the per-runtime QueryCache (dedup, SWR) and
// retry policy when configured.
func (q *QueryDef[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	rawIn, err := q.m.codec.Marshal(in)
	if err != nil {
		return zero, errcode.New(errcode.RPCBadRequest, "failed to encode query input", err)
	}

	fetcher := func(fctx context.Context) (any, error) {
		return q.fetchWithRetry(fctx, in, rawIn)
	}

	cache, hasCache := QueryCacheFromContext(ctx)
	if hasCache && len(q.m.tags) > 0 {
		cache.registerProcTags(q.m.name, q.m.tags)
	}
	if !hasCache || q.m.noDedup && q.m.staleTime == 0 && !q.m.swr {
		v, err := fetcher(ctx)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}

	v, err := cache.getOrFetch(ctx, q.m, string(rawIn), fetcher)
	if err != nil {
		return zero, err
	}
	if v == nil {
		return zero, nil
	}
	return v.(Out), nil
}

const maxRetryDelay = 30 * time.Second

func retryBackoffDelay(baseDelay time.Duration, attempt int) time.Duration {
	if baseDelay <= 0 {
		baseDelay = 50 * time.Millisecond
	}
	shift := min(attempt-1, 30)
	if shift < 0 {
		shift = 0
	}
	if baseDelay > maxRetryDelay>>uint(shift) {
		return maxRetryDelay
	}
	delay := baseDelay << uint(shift)
	if delay <= 0 || delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	return delay
}

func (q *QueryDef[In, Out]) fetchWithRetry(ctx context.Context, in In, rawIn []byte) (Out, error) {
	var zero Out
	attempts := q.m.retryMaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	baseDelay := q.m.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = 50 * time.Millisecond
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := retryBackoffDelay(baseDelay, attempt)
			// Add up to 25% jitter to prevent thundering herds.
			jitter := time.Duration(rand.Int64N(int64(delay/4) + 1))
			timer := time.NewTimer(delay + jitter)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}

		out, err := q.executeOnce(ctx, in, rawIn)
		if err == nil {
			return out, nil
		}
		lastErr = err
		if !isRetryableError(err) || ctx.Err() != nil {
			return zero, err
		}
	}
	return zero, lastErr
}

func isRetryableError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) && se != nil {
		return se.Status == 429 || se.Status >= 500
	}
	var ce *errcode.Error
	if errors.As(err, &ce) && ce != nil {
		switch ce.Code {
		case errcode.RPCBadRequest, errcode.RPCCSRF, errcode.RPCTooLarge, errcode.RPCActionInSSR,
			errcode.RPCUnauthorized, errcode.RPCNotFound:
			return false
		}
	}
	return true
}

func (q *QueryDef[In, Out]) executeOnce(ctx context.Context, in In, rawIn []byte) (Out, error) {
	var zero Out
	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, q.m.name, KindQuery, q.m.codec, in, &out)
		if devhook.Enabled {
			method := "POST"
			if q.m.allowGET && len(rawIn) <= q.m.maxGETBytes {
				method = "GET"
			}
			devhook.TraceSpan("RPC", "rpc."+q.m.name, "secondary-light", startMs, method)
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}
	if dispatch, ok := ssrDispatcherFromContext(ctx); ok {
		v, err := dispatch(ctx, q.m, in)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}
	var out Out
	if err := callTransport(ctx, q.m, rawIn, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// Resource creates a reactive *rx.Resource[Out] bound to ctx's *rx.Owner that
// automatically re-fetches when in(t) changes or when Invalidate is called.
func (q *QueryDef[In, Out]) Resource(ctx context.Context, in rx.Getter[In], opts ...rx.ResourceOption[Out]) *rx.Resource[Out] {
	cache, hasCache := QueryCacheFromContext(ctx)

	var (
		mu      sync.Mutex
		byKey   = make(map[string]In)
		lastKey string
		hasKey  bool
		force   bool
	)

	keyGetter := func(t *rx.Track) string {
		var val In
		if in != nil {
			val = in(t)
		}
		raw, err := q.m.codec.Marshal(val)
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

	// Check if initial value is already in SWR cache so Resource starts in
	// ResourceRefreshing instead of ResourcePending.
	finalOpts := make([]rx.ResourceOption[Out], 0, len(opts)+2)
	if q.m.swr && hasCache {
		var initIn In
		if in != nil {
			initIn = in(rx.Untracked())
		}
		if raw, err := q.m.codec.Marshal(initIn); err == nil {
			if val, state := cache.peek(q.m.name, string(raw), time.Now()); state == cacheEntryStale {
				if typed, ok := val.(Out); ok {
					finalOpts = append(finalOpts, rx.WithInitial(typed), rx.WithKeepPrevious[Out]())
					mu.Lock()
					force = true
					mu.Unlock()
				}
			}
		}
	}
	// The procedure's codec lets rx.WithKey alone record the server-rendered
	// value and replay it at hydration. A caller's codec option still wins.
	finalOpts = append(finalOpts, rx.WithCodec[Out](q.m.codec))
	finalOpts = append(finalOpts, opts...)

	res := rx.NewResourceSource[string, Out](ctx, keyGetter, func(fctx context.Context, key string) (Out, error) {
		mu.Lock()
		val := byKey[key]
		isForce := force
		force = false
		mu.Unlock()

		if isForce {
			fctx = withForceRefresh(fctx)
		}
		return q.Call(fctx, val)
	}, finalOpts...)

	if hasCache {
		if len(q.m.tags) > 0 {
			cache.registerProcTags(q.m.name, q.m.tags)
		}
		unsub := cache.subscribeInvalidation(q.m.name, func(targetKey string) {
			mu.Lock()
			cur := lastKey
			ready := hasKey
			if ready && (targetKey == "" || targetKey == cur) {
				force = true
			}
			mu.Unlock()
			if ready && (targetKey == "" || targetKey == cur) {
				res.Refetch()
			}
		})
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(unsub)
		}
	}

	return res
}

// Invalidate removes cached entries for q (or only the specified keys when
// len(keys) > 0) from ctx's per-runtime QueryCache and triggers active Resources
// to refetch.
func (q *QueryDef[In, Out]) Invalidate(ctx context.Context, keys ...In) {
	cache, ok := QueryCacheFromContext(ctx)
	if !ok {
		return
	}
	if len(keys) == 0 {
		cache.invalidateAll(q.m.name)
		return
	}
	encoded := make([]string, 0, len(keys))
	for _, k := range keys {
		raw, err := q.m.codec.Marshal(k)
		if err == nil {
			encoded = append(encoded, string(raw))
		}
	}
	cache.invalidateKeys(q.m.name, encoded)
}

// Call executes the Action. Calling an Action during an SSR GET render is
// forbidden and returns errcode.RPCActionInSSR.
func (a *ActionDef[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	if IsSSR(ctx) {
		return zero, errcode.New(errcode.RPCActionInSSR, "rpc.Action called during SSR GET: "+a.m.name, nil)
	}
	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, a.m.name, KindAction, a.m.codec, in, &out)
		if devhook.Enabled {
			devhook.TraceSpan("RPC", "rpc."+a.m.name, "secondary-light", startMs, "POST")
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}
	if dispatch, ok := ssrDispatcherFromContext(ctx); ok {
		v, err := dispatch(ctx, a.m, in)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}
	rawIn, err := a.m.codec.Marshal(in)
	if err != nil {
		return zero, errcode.New(errcode.RPCBadRequest, "failed to encode action input", err)
	}
	var out Out
	if err := callTransport(ctx, a.m, rawIn, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// Bind binds this ActionDef to an *rx.Action[In, Out] scoped to ctx's *rx.Owner.
func (a *ActionDef[In, Out]) Bind(ctx context.Context, opts ...rx.ActionOption) *rx.Action[In, Out] {
	return rx.NewAction(ctx, a.Call, opts...)
}
