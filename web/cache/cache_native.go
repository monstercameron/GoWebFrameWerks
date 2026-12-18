//go:build !js || !wasm

package cache

import (
	"context"
	"sort"
	"sync"
)

type storageCtxKey struct{}

// Storage is a thread-safe in-memory CacheStorage implementation for native
// builds and isolated unit tests.
type Storage struct {
	mu     sync.RWMutex
	caches map[string]*memCache
}

type memCache struct {
	mu      sync.RWMutex
	entries map[string]Entry
}

var defaultStorage = NewMemoryStorage()

// NewMemoryStorage creates a new isolated in-memory CacheStorage.
func NewMemoryStorage() *Storage {
	return &Storage{
		caches: make(map[string]*memCache),
	}
}

// WithStorage attaches an isolated Storage to ctx for Open, DeleteCache, and
// CacheNames calls.
func WithStorage(ctx context.Context, s *Storage) context.Context {
	return context.WithValue(ctx, storageCtxKey{}, s)
}

func storageFromContext(ctx context.Context) *Storage {
	if ctx != nil {
		if s, ok := ctx.Value(storageCtxKey{}).(*Storage); ok && s != nil {
			return s
		}
	}
	return defaultStorage
}

// Cache represents a named cache store backed by in-memory Storage.
type Cache struct {
	name  string
	store *memCache
}

// Open opens or creates the named cache.
func Open(ctx context.Context, name string) (*Cache, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidName
	}
	s := storageFromContext(ctx)
	s.mu.Lock()
	mc, ok := s.caches[name]
	if !ok {
		mc = &memCache{entries: make(map[string]Entry)}
		s.caches[name] = mc
	}
	s.mu.Unlock()
	return &Cache{name: name, store: mc}, nil
}

// DeleteCache deletes the named cache from storage and reports whether it existed.
func DeleteCache(ctx context.Context, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if name == "" {
		return false, ErrInvalidName
	}
	s := storageFromContext(ctx)
	s.mu.Lock()
	_, ok := s.caches[name]
	if ok {
		delete(s.caches, name)
	}
	s.mu.Unlock()
	return ok, nil
}

// CacheNames returns the sorted list of cache names in storage.
func CacheNames(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := storageFromContext(ctx)
	s.mu.RLock()
	names := make([]string, 0, len(s.caches))
	for name := range s.caches {
		names = append(names, name)
	}
	s.mu.RUnlock()
	sort.Strings(names)
	return names, nil
}

// Name returns the cache name.
func (c *Cache) Name() string {
	return c.name
}

// Match returns the cached Entry for reqURL if present.
func (c *Cache) Match(ctx context.Context, reqURL string) (Entry, bool, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, false, err
	}
	if reqURL == "" {
		return Entry{}, false, ErrInvalidURL
	}
	c.store.mu.RLock()
	e, ok := c.store.entries[reqURL]
	c.store.mu.RUnlock()
	if !ok {
		return Entry{}, false, nil
	}
	return cloneEntry(e), true, nil
}

// Put stores entry in the cache under reqURL.
func (c *Cache) Put(ctx context.Context, reqURL string, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reqURL == "" {
		return ErrInvalidURL
	}
	cloned := cloneEntry(entry)
	if cloned.URL == "" {
		cloned.URL = reqURL
	}
	if cloned.Status == 0 {
		cloned.Status = 200
	}
	c.store.mu.Lock()
	c.store.entries[reqURL] = cloned
	c.store.mu.Unlock()
	return nil
}

// AddAll validates and populates entries for all given URLs atomically in the
// in-memory store.
func (c *Cache) AddAll(ctx context.Context, urls ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, u := range urls {
		if u == "" {
			return ErrInvalidURL
		}
	}
	c.store.mu.Lock()
	for _, u := range urls {
		c.store.entries[u] = Entry{
			URL:    u,
			Status: 200,
		}
	}
	c.store.mu.Unlock()
	return nil
}

// Delete removes reqURL from the cache and reports whether it was present.
func (c *Cache) Delete(ctx context.Context, reqURL string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if reqURL == "" {
		return false, ErrInvalidURL
	}
	c.store.mu.Lock()
	_, ok := c.store.entries[reqURL]
	if ok {
		delete(c.store.entries, reqURL)
	}
	c.store.mu.Unlock()
	return ok, nil
}

// Keys returns the sorted list of cached request URLs.
func (c *Cache) Keys(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.store.mu.RLock()
	keys := make([]string, 0, len(c.store.entries))
	for k := range c.store.entries {
		keys = append(keys, k)
	}
	c.store.mu.RUnlock()
	sort.Strings(keys)
	return keys, nil
}
