//go:build !js || !wasm

package app

import (
	"container/list"
	"context"
	"html"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

const (
	defaultComponentCacheMaxEntries = 256
	defaultComponentCacheTTL        = 60 * time.Second
)

type (
	cacheScopeCtxKey       struct{}
	componentCacheCtxKey   struct{}
	inComponentCacheCtxKey struct{}
)

// WithCacheScope attaches an explicit user or session cache scope to ctx.
// Private CacheComponent calls require a non-empty scope to cache entries and
// isolate cached HTML per scope. Passing an empty or whitespace-only scope
// clears any inherited scope so private components bypass the cache.
func WithCacheScope(ctx context.Context, userOrSessionScope string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, cacheScopeCtxKey{}, strings.TrimSpace(userOrSessionScope))
}

// CacheScopeFromContext returns the active user or session cache scope from ctx.
// It returns ("", false) when no non-empty scope is present.
func CacheScopeFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	scope, ok := ctx.Value(cacheScopeCtxKey{}).(string)
	if !ok || scope == "" {
		return "", false
	}
	return scope, true
}

func isInsideComponentCache(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, ok := ctx.Value(inComponentCacheCtxKey{}).(bool)
	return ok && v
}

// ComponentCacheStats reports operational counters for a ComponentCache.
type ComponentCacheStats struct {
	Hits             int64
	Misses           int64
	BypassedUnscoped int64
	Evictions        int64
	Invalidations    int64
	Entries          int
}

type componentCacheKey struct {
	public bool
	scope  string
	key    string
}

type componentCacheEntry struct {
	key       componentCacheKey
	html      string
	tags      map[string]struct{}
	expiresAt time.Time
	elem      *list.Element
}

// ComponentCache is a bounded, concurrency-safe LRU cache for SSR-rendered
// component fragments. Entries are isolated by (scope, key) by default and
// shared across users only when CachePublic() is explicitly specified.
type ComponentCache struct {
	maxEntries int
	now        func() time.Time

	mu       sync.Mutex
	entries  map[componentCacheKey]*componentCacheEntry
	order    *list.List
	tagIndex map[string]map[componentCacheKey]struct{}

	hits             int64
	misses           int64
	bypassedUnscoped int64
	evictions        int64
	invalidations    int64
}

// NewComponentCache creates a ComponentCache bounded to maxEntries items.
// When maxEntries <= 0, a default capacity of 256 is used.
func NewComponentCache(maxEntries int) *ComponentCache {
	if maxEntries <= 0 {
		maxEntries = defaultComponentCacheMaxEntries
	}
	return &ComponentCache{
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    make(map[componentCacheKey]*componentCacheEntry),
		order:      list.New(),
		tagIndex:   make(map[string]map[componentCacheKey]struct{}),
	}
}

// WithComponentCache attaches cache to ctx for use by CacheComponent and RevalidateTag.
func WithComponentCache(ctx context.Context, cache *ComponentCache) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, componentCacheCtxKey{}, cache)
}

// ComponentCacheFromContext extracts the active *ComponentCache from ctx, if any.
func ComponentCacheFromContext(ctx context.Context) (*ComponentCache, bool) {
	if ctx == nil {
		return nil, false
	}
	cache, ok := ctx.Value(componentCacheCtxKey{}).(*ComponentCache)
	if !ok || cache == nil {
		return nil, false
	}
	return cache, true
}

type componentCacheConfig struct {
	ttl    time.Duration
	tags   []string
	public bool
}

// CacheOption configures an individual CacheComponent call.
type CacheOption func(*componentCacheConfig)

// CacheTTL sets how long the rendered component fragment stays fresh.
// Non-positive durations fall back to the default 60s TTL.
func CacheTTL(d time.Duration) CacheOption {
	return func(cfg *componentCacheConfig) {
		if d > 0 {
			cfg.ttl = d
		}
	}
}

// CacheTags associates invalidation tags with the cached component fragment.
// Empty or whitespace-only tags are ignored.
func CacheTags(tags ...string) CacheOption {
	return func(cfg *componentCacheConfig) {
		for _, raw := range tags {
			tag := strings.TrimSpace(raw)
			if tag != "" {
				cfg.tags = append(cfg.tags, tag)
			}
		}
	}
}

// CachePublic explicitly opts a component fragment into cross-user sharing
// under the public cache namespace. Only use this for data-independent markup.
func CachePublic() CacheOption {
	return func(cfg *componentCacheConfig) {
		cfg.public = true
	}
}

// CachePrivate enforces user/session-scoped caching (the default). If no scope
// is present in ctx, CacheComponent bypasses the cache rather than sharing data.
func CachePrivate() CacheOption {
	return func(cfg *componentCacheConfig) {
		cfg.public = false
	}
}

// CacheComponent renders and caches a component's SSR HTML fragment.
//
// Security invariant (SEC-5): caching is explicit and user-scoped by default.
//   - If no *ComponentCache is attached to ctx, render(ctx) runs directly.
//   - If CachePrivate() is active (default) and ctx carries no non-empty scope
//     from WithCacheScope, the cache is bypassed, BypassedUnscoped is incremented,
//     and render(ctx) runs dynamically so data never leaks across users.
//   - Cache keys isolate public entries (CachePublic) from private entries even
//     if a private scope happens to be literally named "public".
func CacheComponent(ctx context.Context, key string, render func(context.Context) h.Node, opts ...CacheOption) h.Node {
	if render == nil {
		return h.None()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cache, ok := ComponentCacheFromContext(ctx)
	if !ok || cache == nil {
		return render(ctx)
	}

	cfg := componentCacheConfig{
		ttl:    defaultComponentCacheTTL,
		public: false,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var ck componentCacheKey
	if cfg.public {
		ck = componentCacheKey{public: true, key: key}
	} else {
		scope, hasScope := CacheScopeFromContext(ctx)
		if !hasScope {
			cache.recordBypassUnscoped()
			return render(ctx)
		}
		ck = componentCacheKey{public: false, scope: scope, key: key}
	}

	if cachedHTML, hit := cache.get(ck); hit {
		return h.RawHTML(sanitize.TrustedHTML(cachedHTML))
	}

	renderCtx := context.WithValue(ctx, inComponentCacheCtxKey{}, true)
	node := render(renderCtx)
	rendered := RenderNodeSSR(renderCtx, node, nil, nil, nil)
	cache.put(ck, rendered, cfg.ttl, cfg.tags)
	return h.RawHTML(sanitize.TrustedHTML(rendered))
}

// RevalidateTag evicts all cached entries carrying any of tags from the
// *ComponentCache attached to ctx and returns the number of removed entries.
func RevalidateTag(ctx context.Context, tags ...string) int {
	cache, ok := ComponentCacheFromContext(ctx)
	if !ok || cache == nil {
		return 0
	}
	return cache.RevalidateTag(tags...)
}

// RevalidateTag evicts all cached entries carrying any of tags and returns the
// total number of distinct entries removed.
func (c *ComponentCache) RevalidateTag(tags ...string) int {
	if c == nil || len(tags) == 0 {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		keys := c.tagIndex[tag]
		if len(keys) == 0 {
			continue
		}
		toRemove := make([]componentCacheKey, 0, len(keys))
		for k := range keys {
			toRemove = append(toRemove, k)
		}
		for _, k := range toRemove {
			if entry, ok := c.entries[k]; ok {
				c.removeEntryLocked(entry)
				removed++
			}
		}
	}
	c.invalidations += int64(removed)
	return removed
}

// Purge removes all cached entries and clears the tag index.
func (c *ComponentCache) Purge() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[componentCacheKey]*componentCacheEntry)
	c.order.Init()
	c.tagIndex = make(map[string]map[componentCacheKey]struct{})
}

// Stats returns a snapshot of the ComponentCache counters and current entry count.
func (c *ComponentCache) Stats() ComponentCacheStats {
	if c == nil {
		return ComponentCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return ComponentCacheStats{
		Hits:             c.hits,
		Misses:           c.misses,
		BypassedUnscoped: c.bypassedUnscoped,
		Evictions:        c.evictions,
		Invalidations:    c.invalidations,
		Entries:          len(c.entries),
	}
}

func (c *ComponentCache) recordBypassUnscoped() {
	c.mu.Lock()
	c.bypassedUnscoped++
	c.mu.Unlock()
}

func (c *ComponentCache) clockNow() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *ComponentCache) get(ck componentCacheKey) (string, bool) {
	now := c.clockNow()
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[ck]
	if !ok {
		c.misses++
		return "", false
	}
	if !now.Before(entry.expiresAt) {
		c.removeEntryLocked(entry)
		c.misses++
		return "", false
	}
	c.order.MoveToFront(entry.elem)
	c.hits++
	return entry.html, true
}

func (c *ComponentCache) put(ck componentCacheKey, htmlOut string, ttl time.Duration, tags []string) {
	if ttl <= 0 {
		ttl = defaultComponentCacheTTL
	}
	now := c.clockNow()
	var tagSet map[string]struct{}
	if len(tags) > 0 {
		tagSet = make(map[string]struct{}, len(tags))
		for _, t := range tags {
			tagSet[t] = struct{}{}
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.entries[ck]; ok {
		c.removeEntryLocked(existing)
	}
	c.ensureCapacityLocked(now)

	entry := &componentCacheEntry{
		key:       ck,
		html:      htmlOut,
		tags:      tagSet,
		expiresAt: now.Add(ttl),
	}
	entry.elem = c.order.PushFront(entry)
	c.entries[ck] = entry
	for tag := range tagSet {
		keys := c.tagIndex[tag]
		if keys == nil {
			keys = make(map[componentCacheKey]struct{}, 4)
			c.tagIndex[tag] = keys
		}
		keys[ck] = struct{}{}
	}
}

func (c *ComponentCache) ensureCapacityLocked(now time.Time) {
	if len(c.entries) < c.maxEntries {
		return
	}
	// Evict expired entries before dropping live LRU entries.
	for elem := c.order.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*componentCacheEntry)
		if !now.Before(entry.expiresAt) {
			c.removeEntryLocked(entry)
		}
		elem = prev
	}
	for len(c.entries) >= c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*componentCacheEntry)
		c.removeEntryLocked(entry)
		c.evictions++
	}
}

func (c *ComponentCache) removeEntryLocked(entry *componentCacheEntry) {
	if entry == nil {
		return
	}
	if entry.elem != nil {
		c.order.Remove(entry.elem)
		entry.elem = nil
	}
	delete(c.entries, entry.key)
	for tag := range entry.tags {
		if keys, ok := c.tagIndex[tag]; ok {
			delete(keys, entry.key)
			if len(keys) == 0 {
				delete(c.tagIndex, tag)
			}
		}
	}
}

// CacheHole marks a dynamic Partial Pre-Rendering (PPR) hole inside a
// component tree.
//
// When rendered inside an active CacheComponent shell, it emits clean PPR hole
// markers (`<!--fw:ppr:hole name="<escaped>">--><fallback><!--/fw:ppr:hole-->`)
// compatible with `fw export --ppr` (`builder.BuildPPRShell` / `StreamPPR`).
// Outside a CacheComponent render, it renders render(ctx) directly.
func CacheHole(name string, fallback h.Node, render func(context.Context) h.Node) h.Node {
	return &view.AwaitNode{
		Key: "ppr:" + name,
		Poll: func(ctx context.Context, _ view.TrackToken) (bool, error, h.Node) {
			if isInsideComponentCache(ctx) {
				escapedName := html.EscapeString(name)
				var fbHTML string
				if fallback != nil {
					fbHTML = RenderNodeSSR(ctx, fallback, nil, nil, nil)
				}
				marker := `<!--fw:ppr:hole name="` + escapedName + `"-->` + fbHTML + `<!--/fw:ppr:hole-->`
				return true, nil, h.RawHTML(sanitize.TrustedHTML(marker))
			}
			if render == nil {
				return true, nil, fallback
			}
			return true, nil, render(ctx)
		},
	}
}
