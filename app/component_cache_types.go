package app

import (
	"context"
	"strings"
	"time"
)

// cacheScopeCtxKey is the context key for the user or session cache scope. It
// lives in the portable file so client builds can clear or read the scope with
// the same API as the server.
type cacheScopeCtxKey struct{}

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

// ComponentCacheStats reports operational counters for a ComponentCache.
type ComponentCacheStats struct {
	Hits             int64
	Misses           int64
	BypassedUnscoped int64
	Evictions        int64
	Invalidations    int64
	Entries          int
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
