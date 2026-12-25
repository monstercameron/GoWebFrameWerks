package router

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const maxPrefetchCacheEntries = 32

type prefetchState struct {
	inFlight map[string]struct{}
	cache    map[string]any
	order    []string
}

func (r *muxRoot) ensurePrefetchStateLocked() *prefetchState {
	if ps, ok := r.prefetch.(*prefetchState); ok && ps != nil {
		return ps
	}
	ps := &prefetchState{}
	r.prefetch = ps
	return ps
}

// WithPrefetch attaches an explicit prefetch hook to a route. When Prefetch(ctx, path)
// matches the route (and all route guards allow access), fn is invoked once per
// in-flight path to warm data or caches ahead of navigation.
func WithPrefetch(fn func(ctx context.Context, rc *Context) error) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fn != nil {
			ec := ensureRouteExtCfg(c)
			ec.prefetchHooks = append(ec.prefetchHooks, fn)
		}
	})
}

// WithPrefetchBinary associates a same-origin lazy .wasm binary URL with a route
// so Prefetch(ctx, path) pre-triggers PrefetchBinary(wasmURL) on user intent.
func WithPrefetchBinary(wasmURL string) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if wasmURL != "" {
			ec := ensureRouteExtCfg(c)
			ec.prefetchBinary = wasmURL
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
			ec := ensureRouteExtCfg(c)
			ec.prefetchLoader = func(ctx context.Context, rc *Context) (any, error) {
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
	ps, ok := r.prefetch.(*prefetchState)
	var found bool
	if ok && ps != nil {
		_, found = ps.cache[key]
	}
	r.prefetchMu.Unlock()
	return found
}

func (r *muxRoot) putPrefetch(key string, val any) {
	if r == nil || key == "" {
		return
	}
	r.prefetchMu.Lock()
	defer r.prefetchMu.Unlock()
	ps := r.ensurePrefetchStateLocked()
	if ps.cache == nil {
		ps.cache = make(map[string]any, 8)
	}
	if _, exists := ps.cache[key]; !exists {
		if len(ps.order) >= maxPrefetchCacheEntries {
			oldest := ps.order[0]
			ps.order = ps.order[1:]
			delete(ps.cache, oldest)
		}
		ps.order = append(ps.order, key)
	}
	ps.cache[key] = val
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
	ps, ok := root.prefetch.(*prefetchState)
	var raw any
	var found bool
	if ok && ps != nil {
		raw, found = ps.cache[key]
		if found {
			delete(ps.cache, key)
			for i, k := range ps.order {
				if k == key {
					ps.order = append(ps.order[:i], ps.order[i+1:]...)
					break
				}
			}
		}
	}
	root.prefetchMu.Unlock()
	if !found {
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
//
// path is resolved as Navigate resolves it, so "?month=2" is the current page with
// another query, and the sticky parameters of the mux are added. A path that is
// empty or only a fragment does nothing, since going there loads nothing.
func Prefetch(ctx context.Context, path string) {
	if rel, pathless := pathlessTarget(path); pathless && !strings.HasPrefix(rel, "?") || isExternalHref(path) {
		return
	}
	rc := From(ctx)
	if rc == nil {
		return
	}
	from := rc.here()
	live := rc.target()
	if live == nil || live.mux == nil || live.mux.root == nil {
		return
	}
	root := live.mux.root

	normPath, rawQuery, hash := parseRawURL(live.mux.resolveTarget(from, path, false, false))
	route, params := root.match(normPath)
	if route == nil {
		return
	}
	extra := root.rawRouteExtra(route)
	if extra == nil || (extra.prefetchBinary == "" && extra.prefetchLoader == nil && len(extra.prefetchHooks) == 0) {
		return
	}

	canonical := formatURL(normPath, rawQuery, "")
	root.prefetchMu.Lock()
	ps := root.ensurePrefetchStateLocked()
	if ps.inFlight == nil {
		ps.inFlight = make(map[string]struct{}, 4)
	}
	if _, busy := ps.inFlight[canonical]; busy {
		root.prefetchMu.Unlock()
		return
	}
	ps.inFlight[canonical] = struct{}{}
	root.prefetchMu.Unlock()

	defer func() {
		root.prefetchMu.Lock()
		delete(ps.inFlight, canonical)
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
	prefetchCtx := WithContext(jsutil.WithoutEventDispatch(ctx), prefetchRC)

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
