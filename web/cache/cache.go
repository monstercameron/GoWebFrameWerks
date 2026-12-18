// Package cache provides a typed wrapper around the browser Cache Storage API
// (window.caches) with a thread-safe in-memory fallback for native/SSR builds,
// along with standard caching strategies.
package cache

import (
	"context"
	"errors"
)

var (
	// ErrInvalidName indicates an empty or invalid cache name.
	ErrInvalidName = errors.New("cache: name must not be empty")
	// ErrInvalidURL indicates an empty or invalid request URL.
	ErrInvalidURL = errors.New("cache: url must not be empty")
	// ErrFetchRequired indicates a nil fetch function when a network fetch is required.
	ErrFetchRequired = errors.New("cache: fetch function is required")
	// ErrUnavailable indicates the browser Cache Storage API is not available.
	ErrUnavailable = errors.New("cache: window.caches is unavailable")
)

// Entry represents a cached HTTP response entry.
type Entry struct {
	URL     string
	Status  int
	Headers map[string]string
	Body    []byte
}

// FetchFunc fetches a fresh Entry for the given request URL.
type FetchFunc func(ctx context.Context, reqURL string) (Entry, error)

// CacheFirst returns a cached entry if present, otherwise fetches from the
// network, stores the fetched entry in the cache, and returns it.
func CacheFirst(ctx context.Context, c *Cache, reqURL string, fetch FetchFunc) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	entry, ok, err := c.Match(ctx, reqURL)
	if err != nil {
		return Entry{}, err
	}
	if ok {
		return entry, nil
	}
	if fetch == nil {
		return Entry{}, ErrFetchRequired
	}
	fresh, err := fetch(ctx, reqURL)
	if err != nil {
		return Entry{}, err
	}
	if err := c.Put(ctx, reqURL, fresh); err != nil {
		return Entry{}, err
	}
	return fresh, nil
}

// StaleWhileRevalidate returns a cached entry immediately if present while
// triggering a background fetch to update the cache. If onUpdate is non-nil and
// the background revalidation succeeds, onUpdate is called with the fresh entry.
// On a cache miss, it fetches synchronously, stores the result, and returns it.
func StaleWhileRevalidate(ctx context.Context, c *Cache, reqURL string, fetch FetchFunc, onUpdate func(Entry)) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	entry, ok, err := c.Match(ctx, reqURL)
	if err != nil {
		return Entry{}, err
	}
	if ok {
		if fetch != nil {
			go func() {
				if ctx.Err() != nil {
					return
				}
				fresh, err := fetch(ctx, reqURL)
				if err != nil {
					return
				}
				if err := c.Put(ctx, reqURL, fresh); err != nil {
					return
				}
				if onUpdate != nil {
					onUpdate(fresh)
				}
			}()
		}
		return entry, nil
	}
	if fetch == nil {
		return Entry{}, ErrFetchRequired
	}
	fresh, err := fetch(ctx, reqURL)
	if err != nil {
		return Entry{}, err
	}
	if err := c.Put(ctx, reqURL, fresh); err != nil {
		return Entry{}, err
	}
	return fresh, nil
}

// NetworkFirst attempts to fetch a fresh entry from the network and updates
// the cache on success. If the network fetch fails, it falls back to any
// matching cached entry.
func NetworkFirst(ctx context.Context, c *Cache, reqURL string, fetch FetchFunc) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if fetch == nil {
		entry, ok, err := c.Match(ctx, reqURL)
		if err != nil {
			return Entry{}, err
		}
		if ok {
			return entry, nil
		}
		return Entry{}, ErrFetchRequired
	}
	fresh, err := fetch(ctx, reqURL)
	if err == nil {
		if putErr := c.Put(ctx, reqURL, fresh); putErr != nil {
			return Entry{}, putErr
		}
		return fresh, nil
	}
	entry, ok, matchErr := c.Match(ctx, reqURL)
	if matchErr == nil && ok {
		return entry, nil
	}
	return Entry{}, err
}

func cloneEntry(e Entry) Entry {
	var headers map[string]string
	if e.Headers != nil {
		headers = make(map[string]string, len(e.Headers))
		for k, v := range e.Headers {
			headers[k] = v
		}
	}
	var body []byte
	if e.Body != nil {
		body = make([]byte, len(e.Body))
		copy(body, e.Body)
	}
	return Entry{
		URL:     e.URL,
		Status:  e.Status,
		Headers: headers,
		Body:    body,
	}
}
