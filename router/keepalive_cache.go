package router

import (
	"path"
	"strings"
	"sync"
)

const defaultKeepAliveMax = 5

// KeepAliveCacheConfig configures cross-route KeepAlive view caching and LRU eviction.
type KeepAliveCacheConfig struct {
	Include []string
	Exclude []string
	Max     int
}

// KeepAliveCacheOption configures a KeepAliveCache.
type KeepAliveCacheOption func(*KeepAliveCacheConfig)

// KeepAliveInclude restricts cross-route caching to route patterns matching any
// of patterns. Supports exact route patterns, segment-boundary prefixes, and
// glob wildcards (*, **, ?).
func KeepAliveInclude(patterns ...string) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		for _, p := range patterns {
			if p = strings.TrimSpace(p); p != "" {
				c.Include = append(c.Include, p)
			}
		}
	}
}

// KeepAliveExclude prevents route patterns matching any of patterns from being
// cached. Exclude always takes precedence over Include and per-route KeepAlive().
func KeepAliveExclude(patterns ...string) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		for _, p := range patterns {
			if p = strings.TrimSpace(p); p != "" {
				c.Exclude = append(c.Exclude, p)
			}
		}
	}
}

// KeepAliveMax sets the maximum number of inactive routes retained in the LRU
// cache before evicting and disposing the least-recently-used route's *rx.Owner.
// Values <= 0 fall back to the default (5).
func KeepAliveMax(n int) KeepAliveCacheOption {
	return func(c *KeepAliveCacheConfig) {
		c.Max = n
	}
}

// KeepAliveCache holds cross-route KeepAlive matching rules and tracks per-Context
// LRU recency order for inactive cached route entries.
type KeepAliveCache struct {
	mu    sync.Mutex
	cfg   KeepAliveCacheConfig
	byCtx map[*Context][]string // LRU (index 0) -> MRU (len-1) of inactive patterns
}

// NewKeepAliveCache constructs a KeepAliveCache configured with opts.
func NewKeepAliveCache(opts ...KeepAliveCacheOption) *KeepAliveCache {
	cfg := KeepAliveCacheConfig{
		Max: defaultKeepAliveMax,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.Max <= 0 {
		cfg.Max = defaultKeepAliveMax
	}
	return &KeepAliveCache{
		cfg: cfg,
	}
}

// WithKeepAliveCache enables cross-route KeepAlive view caching with LRU eviction
// on a Mux. Matched routes are deactivated (without disposing their *rx.Owner)
// when navigated away from, restored without re-running their page constructor
// when revisited, and evicted/disposed in LRU order once inactive entries exceed Max.
func WithKeepAliveCache(opts ...KeepAliveCacheOption) MuxOption {
	cache := NewKeepAliveCache(opts...)
	ops := &keepAliveCacheOps{
		matches:      cache.Matches,
		isExcluded:   cache.isExcluded,
		remove:       cache.remove,
		pushInactive: cache.pushInactive,
		clearCtx:     cache.clearCtx,
	}
	return muxOptionFn(func(c *muxConfig) {
		c.keepAliveCache = ops
	})
}

// Max returns the maximum number of inactive cached routes retained before LRU eviction.
func (k *KeepAliveCache) Max() int {
	if k == nil || k.cfg.Max <= 0 {
		return defaultKeepAliveMax
	}
	return k.cfg.Max
}

// Matches reports whether routePattern should be cached according to Exclude and Include rules.
// Exclude always takes precedence over Include. When Include is empty, all non-excluded
// route patterns match.
func (k *KeepAliveCache) Matches(routePattern string) bool {
	if k == nil || routePattern == "" {
		return false
	}
	if k.isExcluded(routePattern) {
		return false
	}
	if len(k.cfg.Include) == 0 {
		return true
	}
	for _, pat := range k.cfg.Include {
		if matchKeepAlivePattern(pat, routePattern) {
			return true
		}
	}
	return false
}

func (k *KeepAliveCache) isExcluded(routePattern string) bool {
	if k == nil || routePattern == "" {
		return false
	}
	for _, pat := range k.cfg.Exclude {
		if matchKeepAlivePattern(pat, routePattern) {
			return true
		}
	}
	return false
}

func (k *KeepAliveCache) remove(ctx *Context, pattern string) {
	if k == nil || ctx == nil || pattern == "" {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	list := k.byCtx[ctx]
	for i, p := range list {
		if p == pattern {
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(k.byCtx, ctx)
			} else {
				k.byCtx[ctx] = list
			}
			return
		}
	}
}

func (k *KeepAliveCache) pushInactive(ctx *Context, pattern string) []string {
	if k == nil || ctx == nil || pattern == "" {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.byCtx == nil {
		k.byCtx = make(map[*Context][]string)
	}
	list := k.byCtx[ctx]
	for i, p := range list {
		if p == pattern {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	list = append(list, pattern)

	maxN := k.Max()
	var evicted []string
	if len(list) > maxN {
		overflow := len(list) - maxN
		evicted = make([]string, overflow)
		copy(evicted, list[:overflow])
		list = append([]string(nil), list[overflow:]...)
	}
	k.byCtx[ctx] = list
	return evicted
}

func (k *KeepAliveCache) clearCtx(ctx *Context) {
	if k == nil || ctx == nil {
		return
	}
	k.mu.Lock()
	delete(k.byCtx, ctx)
	k.mu.Unlock()
}

func (m *Mux) keepAliveCache() *keepAliveCacheOps {
	if m == nil || m.root == nil {
		return nil
	}
	return m.root.cfg.keepAliveCache
}

func (m *Mux) shouldKeepAlive(route *compiledRoute) bool {
	if route == nil || route.pattern.raw == "" {
		return false
	}
	if cache := m.keepAliveCache(); cache != nil {
		if cache.isExcluded(route.pattern.raw) {
			return false
		}
		if cache.matches(route.pattern.raw) {
			return true
		}
	}
	return route.keepAlive
}

func normalizeKeepAlivePattern(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" || p == "/{$}" {
		return p
	}
	if strings.HasSuffix(p, "/**") || strings.HasSuffix(p, "/*") || strings.HasSuffix(p, "/") {
		return p
	}
	return trimTrailingSlashes(p)
}

func matchKeepAlivePattern(pat, routePattern string) bool {
	pat = normalizeKeepAlivePattern(pat)
	routePattern = normalizeKeepAlivePattern(routePattern)
	if pat == "" || routePattern == "" {
		return false
	}
	if pat == routePattern {
		return true
	}
	if pat == "/" {
		return routePattern == "/{$}"
	}
	if pat == "/{$}" {
		return routePattern == "/"
	}
	if strings.HasSuffix(pat, "/**") {
		base := trimTrailingSlashes(strings.TrimSuffix(pat, "/**"))
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.HasSuffix(pat, "/*") {
		base := trimTrailingSlashes(strings.TrimSuffix(pat, "/*"))
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.HasSuffix(pat, "/") {
		base := trimTrailingSlashes(pat)
		if base == "" || base == "/" {
			return true
		}
		return routePattern == base || strings.HasPrefix(routePattern, base+"/")
	}
	if strings.ContainsAny(pat, "*?[") {
		return matchGlob(pat, routePattern)
	}
	return routePattern == pat || strings.HasPrefix(routePattern, pat+"/")
}

func matchGlob(pat, str string) bool {
	if strings.Contains(pat, "**") {
		return matchDoubleStar(pat, str)
	}
	ok, err := path.Match(pat, str)
	return err == nil && ok
}

func matchDoubleStar(pat, str string) bool {
	if pat == "**" {
		return true
	}
	idx := strings.Index(pat, "**")
	if idx < 0 {
		ok, err := path.Match(pat, str)
		return err == nil && ok
	}
	prefix := pat[:idx]
	rest := pat[idx+2:]
	if prefix != "" && !strings.HasPrefix(str, prefix) {
		return false
	}
	rem := str[len(prefix):]
	if rest == "" {
		return true
	}
	if strings.HasPrefix(rest, "/") && strings.HasSuffix(prefix, "/") {
		rest = rest[1:]
		if matchDoubleStar(rest, rem) {
			return true
		}
	}
	for i := 0; i <= len(rem); i++ {
		if matchDoubleStar(rest, rem[i:]) {
			return true
		}
	}
	return false
}
