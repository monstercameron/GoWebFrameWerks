package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const maxPrefetchCacheEntries = 32

// WithPrefetch attaches an explicit prefetch hook to a route. When Prefetch(ctx, path)
// matches the route (and all route guards allow access), fn is invoked once per
// in-flight path to warm data or caches ahead of navigation.
func WithPrefetch(fn func(ctx context.Context, rc *Context) error) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fn != nil {
			c.prefetchHooks = append(c.prefetchHooks, fn)
		}
	})
}

// WithPrefetchBinary associates a same-origin lazy .wasm binary URL with a route
// so Prefetch(ctx, path) pre-triggers PrefetchBinary(wasmURL) on user intent.
func WithPrefetchBinary(wasmURL string) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if wasmURL != "" {
			c.prefetchBinary = wasmURL
		}
	})
}

// WithPrefetchLoader registers a typed route data loader for intent-based
// prefetching. When Prefetch(ctx, path) runs, loader executes once (deduplicated
// in-flight) and caches the result so the subsequent Loaded/LoadedPage navigation
// consumes it without refetching.
func WithPrefetchLoader[T any](loader func(context.Context, *Context) (T, error)) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if loader != nil {
			c.prefetchLoader = func(ctx context.Context, rc *Context) (any, error) {
				return loader(ctx, rc)
			}
		}
	})
}

func prefetchCacheKey(rc *Context) string {
	loc := rc.Location(rx.Untracked())
	key := rc.loaderKey()
	if loc.RawQuery != "" {
		key += "?" + loc.RawQuery
	}
	return key
}

func (r *muxRoot) hasPrefetchCached(key string) bool {
	if r == nil || key == "" {
		return false
	}
	r.prefetchMu.Lock()
	_, ok := r.prefetchCache[key]
	r.prefetchMu.Unlock()
	return ok
}

func (r *muxRoot) putPrefetch(key string, val any) {
	if r == nil || key == "" {
		return
	}
	r.prefetchMu.Lock()
	defer r.prefetchMu.Unlock()
	if r.prefetchCache == nil {
		r.prefetchCache = make(map[string]any, 8)
	}
	if _, exists := r.prefetchCache[key]; !exists {
		if len(r.prefetchOrder) >= maxPrefetchCacheEntries {
			oldest := r.prefetchOrder[0]
			r.prefetchOrder = r.prefetchOrder[1:]
			delete(r.prefetchCache, oldest)
		}
		r.prefetchOrder = append(r.prefetchOrder, key)
	}
	r.prefetchCache[key] = val
}

func takePrefetched[T any](rc *Context) (T, bool) {
	var zero T
	if rc == nil {
		return zero, false
	}
	live := rc.target()
	if live == nil || live.mux == nil || live.mux.root == nil {
		return zero, false
	}
	root := live.mux.root
	key := prefetchCacheKey(rc)
	root.prefetchMu.Lock()
	raw, ok := root.prefetchCache[key]
	if ok {
		delete(root.prefetchCache, key)
		for i, k := range root.prefetchOrder {
			if k == key {
				root.prefetchOrder = append(root.prefetchOrder[:i], root.prefetchOrder[i+1:]...)
				break
			}
		}
	}
	root.prefetchMu.Unlock()
	if !ok {
		return zero, false
	}
	val, typeOK := raw.(T)
	if !typeOK {
		return zero, false
	}
	return val, true
}

// Prefetch resolves path against the *Mux bound in ctx and pre-triggers its
// registered lazy binary prefetch (WithPrefetchBinary), typed loader prefetch
// (WithPrefetchLoader), and custom prefetch hooks (WithPrefetch). Concurrent
// calls for the same normalized path+query are deduplicated in-flight, and
// guarded routes are skipped unless all route guards return GuardAllow.
func Prefetch(ctx context.Context, path string) {
	if path == "" || isExternalHref(path) {
		return
	}
	rc := From(ctx)
	if rc == nil {
		return
	}
	live := rc.target()
	if live == nil || live.mux == nil || live.mux.root == nil {
		return
	}
	root := live.mux.root

	normPath, rawQuery, hash := parseRawURL(path)
	route, params := root.match(normPath)
	if route == nil {
		return
	}
	extra := root.extraFor(route)
	if extra == nil || (extra.prefetchBinary == "" && extra.prefetchLoader == nil && len(extra.prefetchHooks) == 0) {
		return
	}

	canonical := formatURL(normPath, rawQuery, "")
	root.prefetchMu.Lock()
	if root.prefetchInFlight == nil {
		root.prefetchInFlight = make(map[string]struct{}, 4)
	}
	if _, busy := root.prefetchInFlight[canonical]; busy {
		root.prefetchMu.Unlock()
		return
	}
	root.prefetchInFlight[canonical] = struct{}{}
	root.prefetchMu.Unlock()

	defer func() {
		root.prefetchMu.Lock()
		delete(root.prefetchInFlight, canonical)
		root.prefetchMu.Unlock()
	}()

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("Router", "router.Prefetch", "tertiary", startMs, normPath)
		}()
	}

	loc := Location{
		Path:     normPath,
		RawQuery: rawQuery,
		Hash:     hash,
		Pattern:  route.pattern.raw,
		Params:   params,
	}
	prefetchRC := live.newRequestScope(loc)
	prefetchCtx := WithContext(ctx, prefetchRC)

	for _, g := range route.guards {
		if g == nil {
			continue
		}
		if g(prefetchCtx, prefetchRC).Action != GuardAllow {
			return
		}
	}

	if extra.prefetchBinary != "" {
		_ = PrefetchBinary(extra.prefetchBinary)
	}

	if extra.prefetchLoader != nil {
		cacheKey := prefetchCacheKey(prefetchRC)
		if !root.hasPrefetchCached(cacheKey) {
			if val, err := extra.prefetchLoader(prefetchCtx, prefetchRC); err == nil {
				root.putPrefetch(cacheKey, val)
			}
		}
	}

	for _, hook := range extra.prefetchHooks {
		if hook != nil {
			_ = hook(prefetchCtx, prefetchRC)
		}
	}
}

// PrefetchOnIntent returns an h.Item that triggers Prefetch(ctx, path) when the
// element receives pointer hover (mouseenter) or keyboard focus (focus).
func PrefetchOnIntent(ctx context.Context, path string) h.Item {
	trigger := func(_ h.Event) {
		dispatchNav(func() {
			Prefetch(ctx, path)
		})
	}
	return h.Group(
		h.OnMouseEnter(trigger),
		h.OnFocus(trigger),
	)
}
