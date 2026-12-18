package rpc

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var queryCacheKey = rx.NewKey[*QueryCache]()

type forceRefreshKey struct{}

func withForceRefresh(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, forceRefreshKey{}, true)
}

func isForceRefresh(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(forceRefreshKey{}).(bool)
	return v
}

type cacheKey struct {
	proc  string
	input string
}

type cacheEntryState uint8

const (
	cacheEntryMiss cacheEntryState = iota
	cacheEntryFresh
	cacheEntryStale
)

type cacheEntry struct {
	val       any
	staleAt   time.Time
	expiresAt time.Time
}

type inflightCall struct {
	mu     sync.Mutex
	refs   int
	cancel context.CancelFunc
	done   chan struct{}
	val    any
	err    error
}

type invalidationListener struct {
	id uint64
	fn func(key string)
}

// QueryCache stores per-runtime cached query responses, in-flight deduplication
// flights, and invalidation subscriptions.
type QueryCache struct {
	mu         sync.Mutex
	entries    map[cacheKey]cacheEntry
	inflight   map[cacheKey]*inflightCall
	listeners  map[string][]invalidationListener
	tagProcs   map[string]map[string]struct{}
	nextID     uint64
	generation uint64
}

// NewQueryCache constructs an isolated QueryCache.
func NewQueryCache() *QueryCache {
	return &QueryCache{
		entries:   make(map[cacheKey]cacheEntry),
		inflight:  make(map[cacheKey]*inflightCall),
		listeners: make(map[string][]invalidationListener),
		tagProcs:  make(map[string]map[string]struct{}),
	}
}

// WithQueryCache attaches an isolated *QueryCache to ctx (via rx.Provide) if
// one is not already present. When ctx carries an *rx.Owner, the cache is
// cleared automatically when the owner is disposed.
func WithQueryCache(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := QueryCacheFromContext(ctx); ok {
		return ctx
	}
	c := NewQueryCache()
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(c.Clear)
	}
	return rx.Provide(ctx, queryCacheKey, c)
}

// QueryCacheFromContext returns the *QueryCache bound to ctx, if any.
func QueryCacheFromContext(ctx context.Context) (*QueryCache, bool) {
	return rx.Use(ctx, queryCacheKey)
}

// Clear removes all cached entries and listeners from the QueryCache.
func (c *QueryCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.generation++
	clear(c.entries)
	clear(c.listeners)
	clear(c.tagProcs)
	for k, fl := range c.inflight {
		fl.mu.Lock()
		cancel := fl.cancel
		fl.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		delete(c.inflight, k)
	}
	c.mu.Unlock()
}

func (c *QueryCache) peek(proc, input string, now time.Time) (any, cacheEntryState) {
	c.mu.Lock()
	entry, ok := c.entries[cacheKey{proc: proc, input: input}]
	if !ok {
		c.mu.Unlock()
		return nil, cacheEntryMiss
	}
	if !entry.expiresAt.IsZero() && !now.Before(entry.expiresAt) {
		delete(c.entries, cacheKey{proc: proc, input: input})
		c.mu.Unlock()
		return nil, cacheEntryMiss
	}
	c.mu.Unlock()

	if !entry.staleAt.IsZero() && now.Before(entry.staleAt) {
		return entry.val, cacheEntryFresh
	}
	return entry.val, cacheEntryStale
}

func (c *QueryCache) store(m *procMeta, input string, val any, now time.Time, gen uint64) {
	if m.staleTime <= 0 && !m.swr && m.cacheTTL <= 0 {
		return
	}
	var staleAt time.Time
	if m.staleTime > 0 {
		staleAt = now.Add(m.staleTime)
	}
	var expiresAt time.Time
	if m.cacheTTL > 0 {
		expiresAt = now.Add(m.cacheTTL)
	} else if !staleAt.IsZero() {
		expiresAt = staleAt
	} else {
		return
	}
	c.mu.Lock()
	if gen == c.generation {
		c.entries[cacheKey{proc: m.name, input: input}] = cacheEntry{
			val:       val,
			staleAt:   staleAt,
			expiresAt: expiresAt,
		}
		c.registerProcTagsLocked(m.name, m.tags)
	}
	c.mu.Unlock()
}

func (c *QueryCache) getOrFetch(ctx context.Context, m *procMeta, input string, fetcher func(context.Context) (any, error)) (any, error) {
	now := time.Now()
	if !isForceRefresh(ctx) {
		val, state := c.peek(m.name, input, now)
		switch state {
		case cacheEntryFresh:
			return val, nil
		case cacheEntryStale:
			if m.swr {
				c.revalidateAsync(ctx, m, input, fetcher)
				return val, nil
			}
		}
	}

	if m.noDedup {
		c.mu.Lock()
		gen := c.generation
		c.mu.Unlock()
		val, err := fetcher(ctx)
		if err == nil {
			c.store(m, input, val, time.Now(), gen)
		}
		return val, err
	}

	return c.doDedup(ctx, m, input, fetcher)
}

func (c *QueryCache) revalidateAsync(ctx context.Context, m *procMeta, input string, fetcher func(context.Context) (any, error)) {
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.timeout)
	go func() {
		defer cancel()
		_, _ = c.doDedup(bgCtx, m, input, fetcher)
	}()
}

func (c *QueryCache) doDedup(ctx context.Context, m *procMeta, input string, fetcher func(context.Context) (any, error)) (any, error) {
	key := cacheKey{proc: m.name, input: input}

	c.mu.Lock()
	fl, exists := c.inflight[key]
	if exists {
		fl.mu.Lock()
		fl.refs++
		fl.mu.Unlock()
		c.mu.Unlock()
	} else {
		flightCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		fl = &inflightCall{
			refs:   1,
			cancel: cancel,
			done:   make(chan struct{}),
		}
		gen := c.generation
		c.inflight[key] = fl
		c.mu.Unlock()

		go func() {
			defer cancel()
			val, err := fetcher(flightCtx)
			if err == nil {
				c.store(m, input, val, time.Now(), gen)
			}

			c.mu.Lock()
			if c.inflight[key] == fl {
				delete(c.inflight, key)
			}
			c.mu.Unlock()

			fl.val = val
			fl.err = err
			close(fl.done)
		}()
	}

	select {
	case <-fl.done:
		return fl.val, fl.err
	case <-ctx.Done():
		fl.mu.Lock()
		fl.refs--
		last := fl.refs <= 0
		cancel := fl.cancel
		fl.mu.Unlock()

		if last {
			c.mu.Lock()
			if c.inflight[key] == fl {
				delete(c.inflight, key)
			}
			c.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
		return nil, ctx.Err()
	}
}

func (c *QueryCache) subscribeInvalidation(proc string, fn func(key string)) func() {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.listeners[proc] = append(c.listeners[proc], invalidationListener{id: id, fn: fn})
	c.mu.Unlock()

	return func() {
		c.mu.Lock()
		list := c.listeners[proc]
		for i, item := range list {
			if item.id == id {
				list[i] = list[len(list)-1]
				list[len(list)-1] = invalidationListener{}
				list = list[:len(list)-1]
				break
			}
		}
		if len(list) == 0 {
			delete(c.listeners, proc)
		} else {
			c.listeners[proc] = list
		}
		c.mu.Unlock()
	}
}

func (c *QueryCache) invalidateAll(proc string) {
	c.mu.Lock()
	for k := range c.entries {
		if k.proc == proc {
			delete(c.entries, k)
		}
	}
	list := append([]invalidationListener(nil), c.listeners[proc]...)
	c.mu.Unlock()

	for _, l := range list {
		if l.fn != nil {
			l.fn("")
		}
	}
}

func (c *QueryCache) invalidateKeys(proc string, keys []string) {
	c.mu.Lock()
	for _, k := range keys {
		delete(c.entries, cacheKey{proc: proc, input: k})
	}
	list := append([]invalidationListener(nil), c.listeners[proc]...)
	c.mu.Unlock()

	for _, l := range list {
		if l.fn != nil {
			for _, k := range keys {
				l.fn(k)
			}
		}
	}
}
