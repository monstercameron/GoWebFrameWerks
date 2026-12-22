//go:build !js || !wasm

package app

import (
	"container/list"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultRouteCacheMaxEntries   = 256
	defaultRouteCacheMaxBodyBytes = 2 << 20 // 2 MiB
	defaultRouteCacheTTL          = 60 * time.Second
)

// RouteCacheConfig configures an SSR route response cache with tag-based
// invalidation and single-flight stale-while-revalidate (SWR).
type RouteCacheConfig struct {
	// MaxEntries bounds the maximum number of cached route responses using LRU
	// eviction. Defaults to 256 when <= 0.
	MaxEntries int
	// MaxBodyBytes bounds the maximum cacheable response body size in bytes.
	// Defaults to 2 MiB when <= 0.
	MaxBodyBytes int
	// DefaultTTL controls how long a cached response remains fresh.
	// Defaults to 60s when <= 0.
	DefaultTTL time.Duration
	// StaleWhileRevalidate defines the grace window after DefaultTTL expires during
	// which a stale entry is served immediately (X-FW-Cache: STALE) while a single
	// background refresh updates the entry. Zero disables SWR.
	StaleWhileRevalidate time.Duration
	// KeyFunc derives a cache key from an incoming HTTP request. Returning ""
	// bypasses the cache for that request. When nil, defaults to path + sorted
	// query parameters, bypassing non-GET/HEAD requests and requests carrying
	// Cookie or Authorization headers unless AllowAuthenticated is true.
	KeyFunc func(*http.Request) string
	// AllowAuthenticated permits the default KeyFunc to cache requests carrying
	// Cookie or Authorization headers. Ignored when KeyFunc is set.
	AllowAuthenticated bool
	// Now provides the clock used for freshness and SWR expiration checks.
	// Defaults to time.Now when nil.
	Now func() time.Time
}

// RouteCacheStats reports operational counters for a RouteCache.
type RouteCacheStats struct {
	Hits      int64
	StaleHits int64
	Misses    int64
	Evictions int64
	Entries   int
}

type routeCacheTagsCtxKey struct{}

type routeCacheTagCollector struct {
	mu   sync.Mutex
	tags map[string]struct{}
}

func (tc *routeCacheTagCollector) add(tags ...string) {
	if tc == nil || len(tags) == 0 {
		return
	}
	tc.mu.Lock()
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if tc.tags == nil {
			tc.tags = make(map[string]struct{}, len(tags))
		}
		tc.tags[tag] = struct{}{}
	}
	tc.mu.Unlock()
}

func (tc *routeCacheTagCollector) snapshot() map[string]struct{} {
	if tc == nil {
		return nil
	}
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if len(tc.tags) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(tc.tags))
	for tag := range tc.tags {
		out[tag] = struct{}{}
	}
	return out
}

// TagRouteCache attaches invalidation tags to the current HTTP request's
// RouteCache response entry. Handlers and SSR loaders can call TagRouteCache
// multiple times; empty or duplicate tags are ignored. It is a safe no-op when
// r is nil or not wrapped by RouteCache.Middleware.
func TagRouteCache(r *http.Request, tags ...string) {
	if r == nil {
		return
	}
	TagRouteCacheContext(r.Context(), tags...)
}

// TagRouteCacheContext attaches invalidation tags using ctx (for example from
// an SSR loader that receives ctx rather than *http.Request). It is a safe
// no-op when ctx is nil or not wrapped by RouteCache.Middleware.
func TagRouteCacheContext(ctx context.Context, tags ...string) {
	if ctx == nil || len(tags) == 0 {
		return
	}
	if collector, ok := ctx.Value(routeCacheTagsCtxKey{}).(*routeCacheTagCollector); ok && collector != nil {
		collector.add(tags...)
	}
}

type varyHeaderSnapshot struct {
	name    string
	present bool
	values  []string
}

type routeCacheEntry struct {
	key               string
	path              string
	requestURI        string
	header            http.Header
	body              []byte
	hasBody           bool
	noncePlaceholders []string
	varyHeaders       []varyHeaderSnapshot
	tags              map[string]struct{}
	freshUntil        time.Time
	staleUntil        time.Time
	elem              *list.Element
	// policy is the compression the response was captured with. A hit on an
	// entry with policy.on is compressed again for the requesting client.
	policy encodingPolicy
}

// RouteCache caches 200 OK GET/HEAD HTML responses with LRU eviction, tag-based
// invalidation, and single-flight stale-while-revalidate background refreshes.
type RouteCache struct {
	maxEntries         int
	maxBodyBytes       int
	defaultTTL         time.Duration
	swr                time.Duration
	keyFunc            func(*http.Request) string
	allowAuthenticated bool
	now                func() time.Time

	mu         sync.Mutex
	entries    map[string]*routeCacheEntry
	order      *list.List
	tagIndex   map[string]map[string]struct{}
	refreshing map[string]struct{}

	hits      int64
	staleHits int64
	misses    int64
	evictions int64
}

// NewRouteCache creates a RouteCache with normalized configuration defaults.
func NewRouteCache(cfg RouteCacheConfig) *RouteCache {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultRouteCacheMaxEntries
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultRouteCacheMaxBodyBytes
	}
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = defaultRouteCacheTTL
	}
	if cfg.StaleWhileRevalidate < 0 {
		cfg.StaleWhileRevalidate = 0
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &RouteCache{
		maxEntries:         cfg.MaxEntries,
		maxBodyBytes:       cfg.MaxBodyBytes,
		defaultTTL:         cfg.DefaultTTL,
		swr:                cfg.StaleWhileRevalidate,
		keyFunc:            cfg.KeyFunc,
		allowAuthenticated: cfg.AllowAuthenticated,
		now:                cfg.Now,
		entries:            make(map[string]*routeCacheEntry),
		order:              list.New(),
		tagIndex:           make(map[string]map[string]struct{}),
		refreshing:         make(map[string]struct{}),
	}
}
