package cache_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/cache"
)

func testCtx() context.Context {
	return cache.WithStorage(context.Background(), cache.NewMemoryStorage())
}

func TestCacheLifecycle(t *testing.T) {
	skipWithoutCacheAPI(t)
	t.Run("open_list_delete", func(t *testing.T) {
		ctx := testCtx()

		if _, err := cache.Open(ctx, ""); !errors.Is(err, cache.ErrInvalidName) {
			t.Fatalf("Open empty name: got %v, want %v", err, cache.ErrInvalidName)
		}

		c1, err := cache.Open(ctx, "assets-v1")
		if err != nil {
			t.Fatalf("Open assets-v1: got %v, want nil", err)
		}
		if got := c1.Name(); got != "assets-v1" {
			t.Fatalf("Name(): got %q, want %q", got, "assets-v1")
		}

		if _, err := cache.Open(ctx, "api-v1"); err != nil {
			t.Fatalf("Open api-v1: got %v, want nil", err)
		}

		names, err := cache.CacheNames(ctx)
		if err != nil {
			t.Fatalf("CacheNames: got %v, want nil", err)
		}
		if len(names) != 2 || names[0] != "api-v1" || names[1] != "assets-v1" {
			t.Fatalf("CacheNames: got %v, want [api-v1 assets-v1]", names)
		}

		deleted, err := cache.DeleteCache(ctx, "api-v1")
		if err != nil || !deleted {
			t.Fatalf("DeleteCache api-v1: got (%v, %v), want (true, nil)", deleted, err)
		}
		deleted, err = cache.DeleteCache(ctx, "missing")
		if err != nil || deleted {
			t.Fatalf("DeleteCache missing: got (%v, %v), want (false, nil)", deleted, err)
		}
		if _, err := cache.DeleteCache(ctx, ""); !errors.Is(err, cache.ErrInvalidName) {
			t.Fatalf("DeleteCache empty: got %v, want %v", err, cache.ErrInvalidName)
		}
	})

	t.Run("cancelled_context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testCtx())
		cancel()

		if _, err := cache.Open(ctx, "v1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Open cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := cache.DeleteCache(ctx, "v1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("DeleteCache cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := cache.CacheNames(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("CacheNames cancelled: got %v, want %v", err, context.Canceled)
		}
	})
}

func TestCacheOperations(t *testing.T) {
	skipWithoutCacheAPI(t)
	ctx := testCtx()
	c, err := cache.Open(ctx, "op-test")
	if err != nil {
		t.Fatalf("Open: got %v, want nil", err)
	}

	t.Run("put_match_clone_isolation", func(t *testing.T) {
		headers := map[string]string{"Content-Type": "text/plain"}
		body := []byte("hello world")
		err := c.Put(ctx, "/hello.txt", cache.Entry{
			Headers: headers,
			Body:    body,
		})
		if err != nil {
			t.Fatalf("Put: got %v, want nil", err)
		}

		// Mutate caller inputs after Put.
		headers["Content-Type"] = "mutated"
		body[0] = 'X'

		got, ok, err := c.Match(ctx, "/hello.txt")
		if err != nil || !ok {
			t.Fatalf("Match: got (%v, %v), want (true, nil)", ok, err)
		}
		if got.Status != 200 {
			t.Errorf("Status: got %d, want 200", got.Status)
		}
		if got.URL != "/hello.txt" {
			t.Errorf("URL: got %q, want %q", got.URL, "/hello.txt")
		}
		if got.Headers["Content-Type"] != "text/plain" {
			t.Errorf("Header Content-Type: got %q, want %q", got.Headers["Content-Type"], "text/plain")
		}
		if !bytes.Equal(got.Body, []byte("hello world")) {
			t.Errorf("Body: got %q, want %q", got.Body, "hello world")
		}

		// Mutate returned Entry and verify cache remains untouched.
		got.Body[0] = 'Y'
		got2, _, _ := c.Match(ctx, "/hello.txt")
		if !bytes.Equal(got2.Body, []byte("hello world")) {
			t.Errorf("Body mutated through Match: got %q, want %q", got2.Body, "hello world")
		}
	})

	t.Run("add_all_keys_delete", func(t *testing.T) {
		if err := c.AddAll(ctx, "/a.js", "/b.css"); err != nil {
			t.Fatalf("AddAll: got %v, want nil", err)
		}
		if err := c.AddAll(ctx, "/ok.js", ""); !errors.Is(err, cache.ErrInvalidURL) {
			t.Fatalf("AddAll empty url: got %v, want %v", err, cache.ErrInvalidURL)
		}

		keys, err := c.Keys(ctx)
		if err != nil {
			t.Fatalf("Keys: got %v, want nil", err)
		}
		if len(keys) != 3 || keys[0] != "/a.js" || keys[1] != "/b.css" || keys[2] != "/hello.txt" {
			t.Fatalf("Keys: got %v, want [/a.js /b.css /hello.txt]", keys)
		}

		deleted, err := c.Delete(ctx, "/a.js")
		if err != nil || !deleted {
			t.Fatalf("Delete /a.js: got (%v, %v), want (true, nil)", deleted, err)
		}
		deleted, err = c.Delete(ctx, "/missing")
		if err != nil || deleted {
			t.Fatalf("Delete /missing: got (%v, %v), want (false, nil)", deleted, err)
		}
	})

	t.Run("validation_and_cancellation", func(t *testing.T) {
		if _, _, err := c.Match(ctx, ""); !errors.Is(err, cache.ErrInvalidURL) {
			t.Errorf("Match empty: got %v, want %v", err, cache.ErrInvalidURL)
		}
		if err := c.Put(ctx, "", cache.Entry{}); !errors.Is(err, cache.ErrInvalidURL) {
			t.Errorf("Put empty: got %v, want %v", err, cache.ErrInvalidURL)
		}
		if _, err := c.Delete(ctx, ""); !errors.Is(err, cache.ErrInvalidURL) {
			t.Errorf("Delete empty: got %v, want %v", err, cache.ErrInvalidURL)
		}

		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, _, err := c.Match(cctx, "/b.css"); !errors.Is(err, context.Canceled) {
			t.Errorf("Match cancelled: got %v, want %v", err, context.Canceled)
		}
		if err := c.Put(cctx, "/b.css", cache.Entry{}); !errors.Is(err, context.Canceled) {
			t.Errorf("Put cancelled: got %v, want %v", err, context.Canceled)
		}
		if err := c.AddAll(cctx, "/x"); !errors.Is(err, context.Canceled) {
			t.Errorf("AddAll cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := c.Delete(cctx, "/b.css"); !errors.Is(err, context.Canceled) {
			t.Errorf("Delete cancelled: got %v, want %v", err, context.Canceled)
		}
		if _, err := c.Keys(cctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Keys cancelled: got %v, want %v", err, context.Canceled)
		}
	})
}

func TestStrategies(t *testing.T) {
	skipWithoutCacheAPI(t)
	netErr := errors.New("network down")

	t.Run("cache_first", func(t *testing.T) {
		ctx := testCtx()
		c, _ := cache.Open(ctx, "cf")

		calls := 0
		fetch := func(_ context.Context, u string) (cache.Entry, error) {
			calls++
			return cache.Entry{URL: u, Status: 200, Body: []byte("from-net")}, nil
		}

		// Miss -> fetches and caches
		got, err := cache.CacheFirst(ctx, c, "/item", fetch)
		if err != nil {
			t.Fatalf("CacheFirst miss: got %v, want nil", err)
		}
		if string(got.Body) != "from-net" || calls != 1 {
			t.Fatalf("CacheFirst miss: got (%q, calls=%d), want (\"from-net\", calls=1)", got.Body, calls)
		}

		// Hit -> does not call fetch
		got, err = cache.CacheFirst(ctx, c, "/item", fetch)
		if err != nil {
			t.Fatalf("CacheFirst hit: got %v, want nil", err)
		}
		if string(got.Body) != "from-net" || calls != 1 {
			t.Fatalf("CacheFirst hit: got (%q, calls=%d), want (\"from-net\", calls=1)", got.Body, calls)
		}

		// Miss with nil fetch
		if _, err := cache.CacheFirst(ctx, c, "/missing", nil); !errors.Is(err, cache.ErrFetchRequired) {
			t.Fatalf("CacheFirst nil fetch: got %v, want %v", err, cache.ErrFetchRequired)
		}

		// Miss with fetch error
		failFetch := func(context.Context, string) (cache.Entry, error) { return cache.Entry{}, netErr }
		if _, err := cache.CacheFirst(ctx, c, "/fail", failFetch); !errors.Is(err, netErr) {
			t.Fatalf("CacheFirst fetch error: got %v, want %v", err, netErr)
		}
	})

	t.Run("stale_while_revalidate", func(t *testing.T) {
		ctx := testCtx()
		c, _ := cache.Open(ctx, "swr")

		// Miss -> synchronous fetch
		got, err := cache.StaleWhileRevalidate(ctx, c, "/data", func(_ context.Context, u string) (cache.Entry, error) {
			return cache.Entry{URL: u, Status: 200, Body: []byte("v1")}, nil
		}, nil)
		if err != nil || string(got.Body) != "v1" {
			t.Fatalf("SWR miss: got (%q, %v), want (\"v1\", nil)", got.Body, err)
		}

		// Hit -> returns stale v1 immediately, updates to v2 asynchronously
		updated := make(chan cache.Entry, 1)
		got, err = cache.StaleWhileRevalidate(ctx, c, "/data", func(_ context.Context, u string) (cache.Entry, error) {
			return cache.Entry{URL: u, Status: 200, Body: []byte("v2")}, nil
		}, func(e cache.Entry) {
			updated <- e
		})
		if err != nil || string(got.Body) != "v1" {
			t.Fatalf("SWR hit: got (%q, %v), want (\"v1\", nil)", got.Body, err)
		}

		fresh := <-updated
		if string(fresh.Body) != "v2" {
			t.Fatalf("SWR onUpdate: got %q, want %q", fresh.Body, "v2")
		}
		cached, ok, _ := c.Match(ctx, "/data")
		if !ok || string(cached.Body) != "v2" {
			t.Fatalf("SWR cached after update: got (%q, %v), want (\"v2\", true)", cached.Body, ok)
		}

		// Miss with nil fetch
		if _, err := cache.StaleWhileRevalidate(ctx, c, "/none", nil, nil); !errors.Is(err, cache.ErrFetchRequired) {
			t.Fatalf("SWR nil fetch: got %v, want %v", err, cache.ErrFetchRequired)
		}
	})

	t.Run("network_first", func(t *testing.T) {
		ctx := testCtx()
		c, _ := cache.Open(ctx, "nf")

		// Network succeeds -> caches and returns fresh
		got, err := cache.NetworkFirst(ctx, c, "/page", func(_ context.Context, u string) (cache.Entry, error) {
			return cache.Entry{URL: u, Status: 200, Body: []byte("live")}, nil
		})
		if err != nil || string(got.Body) != "live" {
			t.Fatalf("NetworkFirst live: got (%q, %v), want (\"live\", nil)", got.Body, err)
		}

		// Network fails -> falls back to cached
		got, err = cache.NetworkFirst(ctx, c, "/page", func(context.Context, string) (cache.Entry, error) {
			return cache.Entry{}, netErr
		})
		if err != nil || string(got.Body) != "live" {
			t.Fatalf("NetworkFirst fallback: got (%q, %v), want (\"live\", nil)", got.Body, err)
		}

		// Network fails and no cache -> returns network error
		if _, err := cache.NetworkFirst(ctx, c, "/uncached", func(context.Context, string) (cache.Entry, error) {
			return cache.Entry{}, netErr
		}); !errors.Is(err, netErr) {
			t.Fatalf("NetworkFirst uncached error: got %v, want %v", err, netErr)
		}

		// Nil fetch falls back to cache or returns ErrFetchRequired
		got, err = cache.NetworkFirst(ctx, c, "/page", nil)
		if err != nil || string(got.Body) != "live" {
			t.Fatalf("NetworkFirst nil fetch cached: got (%q, %v), want (\"live\", nil)", got.Body, err)
		}
		if _, err := cache.NetworkFirst(ctx, c, "/uncached", nil); !errors.Is(err, cache.ErrFetchRequired) {
			t.Fatalf("NetworkFirst nil fetch uncached: got %v, want %v", err, cache.ErrFetchRequired)
		}
	})
}

func TestCacheConcurrency(t *testing.T) {
	skipWithoutCacheAPI(t)
	ctx := testCtx()
	c, err := cache.Open(ctx, "concurrent")
	if err != nil {
		t.Fatalf("Open: got %v, want nil", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := "/item/" + string(rune('a'+id))
			_ = c.Put(ctx, key, cache.Entry{Body: []byte{byte(id)}})
			_, _, _ = c.Match(ctx, key)
			_, _ = c.Keys(ctx)
		}(i)
	}
	wg.Wait()
}

// skipWithoutCacheAPI skips the test when the runtime has no Cache API. Under
// js/wasm in Node there is no window.caches, so Open reports ErrUnavailable;
// browser runs still exercise these paths.
func skipWithoutCacheAPI(t *testing.T) {
	t.Helper()
	if _, err := cache.Open(testCtx(), "probe"); errors.Is(err, cache.ErrUnavailable) {
		t.Skip("skipped: window.caches is unavailable in this runtime (Node under js/wasm); run in a browser to cover the Cache API")
	}
}
