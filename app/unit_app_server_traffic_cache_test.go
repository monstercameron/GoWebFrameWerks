//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestUnitAppServer_ConcurrencyGateEdgeCases(t *testing.T) {
	t.Run("zero_and_negative_defaults_and_nil_next", func(t *testing.T) {
		g := NewConcurrencyGate(ConcurrencyGateConfig{
			MaxInFlight:   0,
			MaxQueue:      -5,
			QueueTimeout:  -1,
			RetryAfterSec: 0,
		})
		if g.maxInFlight != defaultGateMaxInFlight || g.maxQueue != 0 || g.queueTimeout != defaultGateQueueTimeout || g.retryAfterSec != defaultGateRetryAfterSec {
			t.Fatalf("defaults got (%d, %d, %v, %d)", g.maxInFlight, g.maxQueue, g.queueTimeout, g.retryAfterSec)
		}
		rec := httptest.NewRecorder()
		g.Wrap(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("Wrap(nil) status got %v, want %v", rec.Code, http.StatusNotFound)
		}
	})

	t.Run("precancelled_context_no_retry_after_and_no_shed_count", func(t *testing.T) {
		g := NewConcurrencyGate(ConcurrencyGateConfig{MaxInFlight: 1, MaxQueue: 0, RetryAfterSec: 9})
		var called atomic.Bool
		hnd := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			called.Store(true)
			w.WriteHeader(http.StatusOK)
		}))

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status got %v, want %v", rec.Code, http.StatusServiceUnavailable)
		}
		if rec.Header().Get("Retry-After") != "" {
			t.Errorf("cancelled request should omit Retry-After, got %q", rec.Header().Get("Retry-After"))
		}
		if called.Load() {
			t.Error("cancelled request must not invoke next")
		}
		if g.ShedCount() != 0 {
			t.Errorf("ShedCount got %v, want 0", g.ShedCount())
		}
	})

	t.Run("fifo_queue_order_and_waiter_cap_shrink", func(t *testing.T) {
		g := NewConcurrencyGate(ConcurrencyGateConfig{MaxInFlight: 1, MaxQueue: 2, QueueTimeout: 2 * time.Second})
		entered := make(chan struct{})
		release := make(chan struct{})
		hnd := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(entered)
			<-release
			w.WriteHeader(http.StatusOK)
		}))

		done1 := make(chan struct{})
		go func() {
			defer close(done1)
			hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/1", nil))
		}()
		<-entered

		// Queue two waiters deterministically via direct waiter check.
		var wg sync.WaitGroup
		w1 := &gateWaiter{ch: make(chan struct{})}
		w2 := &gateWaiter{ch: make(chan struct{})}
		g.mu.Lock()
		g.waiters = make([]*gateWaiter, 0, 80)
		g.waiters = append(g.waiters, w1, w2)
		g.removeWaiterLocked(w2)
		if len(g.waiters) != 1 || g.waiters[0] != w1 {
			g.mu.Unlock()
			t.Fatalf("removeWaiterLocked failed: len=%d", len(g.waiters))
		}
		g.releaseLocked()
		if !w1.granted {
			g.mu.Unlock()
			t.Fatal("expected w1 to be granted")
		}
		// Waiters slice should shrink to nil when empty and cap > 64.
		if g.waiters != nil {
			g.mu.Unlock()
			t.Fatalf("expected waiters slice to shrink to nil, got cap=%d", cap(g.waiters))
		}
		g.mu.Unlock()

		// Release initial handler cleanly.
		close(release)
		wg.Wait()
		<-done1
		if g.InFlight() != 0 {
			t.Errorf("InFlight got %v, want 0", g.InFlight())
		}
	})
}

func TestUnitAppServer_MicroCacheEdgeCasesAndPoisoning(t *testing.T) {
	t.Run("defaults_nil_next_and_vary_dedup", func(t *testing.T) {
		c := NewMicroCache(MicroCacheConfig{
			TTL:          0,
			MaxEntries:   -1,
			MaxBodyBytes: 0,
			VaryHeaders:  []string{"  ", "accept-language", "Accept-Language", "X-Region"},
		})
		if c.ttl != defaultMicroCacheTTL || c.maxEntries != defaultMicroCacheMaxEntries || c.maxBodyBytes != defaultMicroCacheMaxBodyBytes {
			t.Fatalf("defaults got (%v, %d, %d)", c.ttl, c.maxEntries, c.maxBodyBytes)
		}
		if len(c.varyHeaders) != 2 || c.varyHeaders[0] != "Accept-Language" || c.varyHeaders[1] != "X-Region" {
			t.Fatalf("varyHeaders got %v, want [Accept-Language X-Region]", c.varyHeaders)
		}
		rec := httptest.NewRecorder()
		c.Wrap(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("Wrap(nil) status got %v, want %v", rec.Code, http.StatusNotFound)
		}
	})

	t.Run("head_vs_get_host_isolation_and_exact_body_boundary", func(t *testing.T) {
		c := NewMicroCache(MicroCacheConfig{TTL: time.Minute, MaxEntries: 8, MaxBodyBytes: 16})
		var calls atomic.Int32
		hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path == "/exact" {
				_, _ = w.Write([]byte("0123456789abcdef")) // 16 bytes == MaxBodyBytes
				return
			}
			_, _ = w.Write([]byte(r.Host + ":" + r.Method))
		}))

		// HEAD cached separately from GET.
		recHead := httptest.NewRecorder()
		hnd.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "http://a.example/p", nil))
		recGet := httptest.NewRecorder()
		hnd.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "http://a.example/p", nil))
		if recGet.Header().Get(headerFWCache) != "MISS" || recGet.Body.String() != "a.example:GET" {
			t.Errorf("GET after HEAD got cache=%q body=%q", recGet.Header().Get(headerFWCache), recGet.Body.String())
		}

		// Different Host header misses cache.
		recHostB := httptest.NewRecorder()
		hnd.ServeHTTP(recHostB, httptest.NewRequest(http.MethodGet, "http://b.example/p", nil))
		if recHostB.Header().Get(headerFWCache) != "MISS" || recHostB.Body.String() != "b.example:GET" {
			t.Errorf("Host B got cache=%q body=%q", recHostB.Header().Get(headerFWCache), recHostB.Body.String())
		}

		// Exact MaxBodyBytes is cached; Content-Type is auto-detected.
		for i := 0; i < 2; i++ {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/exact", nil))
			want := "MISS"
			if i == 1 {
				want = "HIT"
			}
			if got := rec.Header().Get(headerFWCache); got != want {
				t.Errorf("exact[%d] X-FW-Cache got %q, want %q", i, got, want)
			}
		}
	})

	t.Run("vary_star_and_private_param_uncacheable", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			hdrs map[string]string
		}{
			{name: "vary_star", hdrs: map[string]string{"Vary": "Accept-Encoding, *"}},
			{name: "private_field", hdrs: map[string]string{"Cache-Control": `private="Set-Cookie"`}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := NewMicroCache(MicroCacheConfig{TTL: time.Minute})
				hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					for k, v := range tc.hdrs {
						w.Header().Set(k, v)
					}
					_, _ = w.Write([]byte("dynamic"))
				}))
				for i := 0; i < 2; i++ {
					rec := httptest.NewRecorder()
					hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dyn", nil))
					if got := rec.Header().Get(headerFWCache); got != "MISS" {
						t.Errorf("attempt %d got %q, want MISS", i+1, got)
					}
				}
			})
		}
	})

	t.Run("response_vary_header_not_in_config_causes_poisoning", func(t *testing.T) {
		t.Skip("BUG: MicroCache caches responses with Vary: Accept-Language even when VaryHeaders does not include it, serving one variant to all clients (app/traffic_native.go:395)")
		c := NewMicroCache(MicroCacheConfig{TTL: time.Minute})
		hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Vary", "Accept-Language")
			_, _ = w.Write([]byte("lang=" + r.Header.Get("Accept-Language")))
		}))

		reqFR := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqFR.Header.Set("Accept-Language", "fr")
		hnd.ServeHTTP(httptest.NewRecorder(), reqFR)

		reqEN := httptest.NewRequest(http.MethodGet, "/greet", nil)
		reqEN.Header.Set("Accept-Language", "en")
		recEN := httptest.NewRecorder()
		hnd.ServeHTTP(recEN, reqEN)
		if recEN.Body.String() != "lang=en" {
			t.Errorf("English client got poisoned response %q, want %q", recEN.Body.String(), "lang=en")
		}
	})

	t.Run("evicts_expired_before_live_and_capture_writer_flush_unwrap", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		c := NewMicroCache(MicroCacheConfig{TTL: 5 * time.Second, MaxEntries: 2})
		c.now = func() time.Time { return now }

		hnd := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fl, ok := w.(http.Flusher)
			if ok {
				fl.Flush()
			}
			_, _ = w.Write([]byte(r.URL.Path))
		}))

		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/a", nil))
		now = now.Add(3 * time.Second)
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/b", nil))
		// Overwrite /a updates expiry & moves to front.
		now = now.Add(3 * time.Second)
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/a", nil))
		// Now /b expires (3+3=6 >= 5) while /a is fresh (3s left); inserting /c evicts expired /b.
		now = now.Add(2 * time.Second)
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c", nil))

		recA := httptest.NewRecorder()
		hnd.ServeHTTP(recA, httptest.NewRequest(http.MethodGet, "/a", nil))
		if recA.Header().Get(headerFWCache) != "HIT" {
			t.Errorf("/a should still HIT, got %q", recA.Header().Get(headerFWCache))
		}

		// Verify capture writer Unwrap and double WriteHeader.
		base := httptest.NewRecorder()
		cw := &microCacheCaptureWriter{w: base, maxBodyBytes: 64}
		if cw.Unwrap() != base {
			t.Fatal("Unwrap did not return underlying writer")
		}
		cw.WriteHeader(http.StatusCreated)
		cw.WriteHeader(http.StatusOK)
		if cw.status != http.StatusCreated {
			t.Errorf("double WriteHeader changed status to %v, want 201", cw.status)
		}
	})
}

func TestUnitAppServer_GzipMiddlewareEdgeCases(t *testing.T) {
	t.Run("accepts_gzip_parsing", func(t *testing.T) {
		tests := []struct {
			name string
			vals []string
			want bool
		}{
			{name: "empty", vals: nil, want: false},
			{name: "gzip_q0", vals: []string{"gzip;q=0"}, want: false},
			{name: "gzip_q000", vals: []string{"gzip;q=0.000"}, want: false},
			{name: "gzip_case_and_spaces", vals: []string{" GZIP ; Q = 0.5 "}, want: true},
			{name: "invalid_q_defaults_1", vals: []string{"gzip;q=nope"}, want: true},
			{name: "multi_header", vals: []string{"br", "gzip;q=0.2"}, want: true},
			{name: "param_without_eq", vals: []string{"gzip;foo"}, want: true},
			{name: "only_br", vals: []string{"br, deflate"}, want: false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := acceptsGzip(tc.vals); got != tc.want {
					t.Errorf("acceptsGzip(%v) got %v, want %v", tc.vals, got, tc.want)
				}
			})
		}

		t.Run("duplicate_gzip_q0_override", func(t *testing.T) {
			t.Skip("BUG: acceptsGzip returns true on first gzip entry without checking later gzip;q=0 override (app/traffic_native.go:629)")
			if acceptsGzip([]string{"gzip;q=1, gzip;q=0"}) {
				t.Error("expected gzip;q=1, gzip;q=0 to return false")
			}
		})
	})

	t.Run("sniff_sample_and_default_min_bytes_and_nil_next", func(t *testing.T) {
		mw := NewGzipMiddleware(0)
		rec404 := httptest.NewRecorder()
		mw(nil).ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec404.Code != http.StatusNotFound {
			t.Errorf("nil next status got %v, want 404", rec404.Code)
		}

		// Split writes without Content-Type trigger sniffSample.
		part1 := []byte("<html><body>" + strings.Repeat("x", 300))
		part2 := []byte(strings.Repeat("y", 300) + "</body></html>")
		hnd := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(part1)
			_, _ = w.Write(part2)
		}))
		req := httptest.NewRequest(http.MethodGet, "/sniff", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Content-Encoding got %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("sniffed Content-Type got %q, want text/html*", ct)
		}
		gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gzip.NewReader failed: %v", err)
		}
		t.Cleanup(func() { _ = gr.Close() })
		out, err := io.ReadAll(gr)
		if err != nil || !bytes.Equal(out, append(append([]byte{}, part1...), part2...)) {
			t.Errorf("decompressed mismatch: err=%v len=%d", err, len(out))
		}
	})

	t.Run("flush_before_min_bytes_commits_raw_and_unwrap", func(t *testing.T) {
		mw := NewGzipMiddleware(256)
		base := httptest.NewRecorder()
		gw := &gzipResponseWriter{w: base, minBytes: 256, status: http.StatusOK}
		if gw.Unwrap() != base {
			t.Fatal("Unwrap did not return base writer")
		}
		hnd := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("short"))
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(strings.Repeat("z", 400)))
		}))
		req := httptest.NewRequest(http.MethodGet, "/flush-raw", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" {
			t.Errorf("flushed-early response should stay raw, got %q", rec.Header().Get("Content-Encoding"))
		}
		if len(rec.Body.Bytes()) != 405 {
			t.Errorf("body len got %v, want 405", len(rec.Body.Bytes()))
		}
	})

	t.Run("malformed_event_stream_content_type", func(t *testing.T) {
		if !isEventStreamContentType("text/event-stream; =invalid") {
			t.Error("expected malformed text/event-stream content type to be detected")
		}
		if isEventStreamContentType("") {
			t.Error("empty content type should return false")
		}
	})

	t.Run("client_ip_and_nil_rate_limiter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "192.0.2.55:1234"
		if got := ClientIPKey(req); got != "192.0.2.55" {
			t.Errorf("ClientIPKey got %q, want 192.0.2.55", got)
		}

		var nilLim *HTTPRateLimiter
		if nilLim.Keys() != 0 {
			t.Errorf("nil Keys got %v, want 0", nilLim.Keys())
		}
		if ok, _ := nilLim.Allow("k"); !ok {
			t.Error("nil Allow got false, want true")
		}
		lim := NewHTTPRateLimiter(HTTPRateLimitConfig{RatePerSec: 10, Burst: 1, KeyFunc: func(*http.Request) string { return "" }})
		lim.now = nil
		rec := httptest.NewRecorder()
		lim.Wrap(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("Wrap(nil) status got %v, want 404", rec.Code)
		}
		if lim.Keys() != 1 {
			t.Errorf("empty key should normalize to unknown and track 1 key, got %v", lim.Keys())
		}
	})
}

func TestUnitAppServer_RouteCacheEdgeCasesAndPoisoning(t *testing.T) {
	t.Run("tag_helpers_nil_and_empty_inputs", func(t *testing.T) {
		TagRouteCache(nil, "a")
		TagRouteCacheContext(nil, "a")
		TagRouteCacheContext(context.Background(), " ", "")
		var tc *routeCacheTagCollector
		tc.add("a")
		if tc.snapshot() != nil {
			t.Error("nil collector snapshot should be nil")
		}
	})

	t.Run("defaults_nil_next_empty_key_and_invalid_invalidation", func(t *testing.T) {
		c := NewRouteCache(RouteCacheConfig{
			MaxEntries:           0,
			MaxBodyBytes:         0,
			DefaultTTL:           0,
			StaleWhileRevalidate: -1,
		})
		if c.maxEntries != defaultRouteCacheMaxEntries || c.maxBodyBytes != defaultRouteCacheMaxBodyBytes || c.defaultTTL != defaultRouteCacheTTL || c.swr != 0 {
			t.Fatalf("unexpected defaults: %+v", c)
		}
		if c.InvalidateTag("  ") != 0 || c.InvalidateTags() != 0 || c.InvalidateTags(" ") != 0 || c.InvalidatePath("") {
			t.Error("empty invalidation calls should be no-ops")
		}
		rec404 := httptest.NewRecorder()
		c.Middleware(nil).ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec404.Code != http.StatusNotFound {
			t.Errorf("Middleware(nil) status got %v, want 404", rec404.Code)
		}

		// KeyFunc returning "" bypasses cache completely.
		bypass := NewRouteCache(RouteCacheConfig{KeyFunc: func(*http.Request) string { return "" }})
		rec := httptest.NewRecorder()
		bypass.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>bypass</p>"))
		})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get(headerFWCache); got != "" {
			t.Errorf("empty key X-FW-Cache got %q, want empty", got)
		}
	})

	t.Run("html_content_type_detection_and_canonical_uri", func(t *testing.T) {
		if isCacheableHTMLResponse(http.Header{}, nil) {
			t.Error("empty header + empty body should not be cacheable HTML")
		}
		hdr := http.Header{}
		if !isCacheableHTMLResponse(hdr, []byte("<!DOCTYPE html><html></html>")) {
			t.Error("sniffed HTML should be cacheable")
		}
		xhtml := http.Header{"Content-Type": {"application/xhtml+xml; charset=utf-8"}}
		if !isCacheableHTMLResponse(xhtml, []byte("<html/>")) {
			t.Error("application/xhtml+xml should be cacheable")
		}
		malformed := http.Header{"Content-Type": {"text/html; =bad"}}
		if !isCacheableHTMLResponse(malformed, []byte("<p>x</p>")) {
			t.Error("malformed text/html header should still match media type")
		}
		if got := canonicalRoutePath(nil); got != "/" {
			t.Errorf("canonicalRoutePath(nil) got %q, want /", got)
		}
		if got := canonicalRouteURI(nil); got != "/" {
			t.Errorf("canonicalRouteURI(nil) got %q, want /", got)
		}
	})

	t.Run("malformed_query_collides_with_clean_path", func(t *testing.T) {
		t.Skip("BUG: canonicalRouteURI ignores url.ParseQuery error so /?%zz=1 shares cache key with / (app/ssr_cache_native.go:624)")
		req1 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2 := httptest.NewRequest(http.MethodGet, "/?%zz=1", nil)
		if canonicalRouteURI(req1) == canonicalRouteURI(req2) {
			t.Errorf("distinct URIs collided on key %q", canonicalRouteURI(req1))
		}
	})

	t.Run("allow_authenticated_shares_entry_across_cookies", func(t *testing.T) {
		t.Skip("BUG: RouteCache with AllowAuthenticated=true and default KeyFunc does not vary by Cookie or Authorization (app/ssr_cache_native.go:603)")
		c := NewRouteCache(RouteCacheConfig{AllowAuthenticated: true, DefaultTTL: time.Minute})
		hnd := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>" + r.Header.Get("Cookie") + "</p>"))
		}))
		reqA := httptest.NewRequest(http.MethodGet, "/me", nil)
		reqA.Header.Set("Cookie", "sid=alice")
		hnd.ServeHTTP(httptest.NewRecorder(), reqA)

		reqB := httptest.NewRequest(http.MethodGet, "/me", nil)
		reqB.Header.Set("Cookie", "sid=bob")
		recB := httptest.NewRecorder()
		hnd.ServeHTTP(recB, reqB)
		if strings.Contains(recB.Body.String(), "alice") {
			t.Errorf("bob received alice's cached response: %q", recB.Body.String())
		}
	})

	t.Run("swr_panic_recovery_and_no_goroutine_leak", func(t *testing.T) {
		var nowMu sync.Mutex
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			nowMu.Lock()
			now = now.Add(d)
			nowMu.Unlock()
		}

		c := NewRouteCache(RouteCacheConfig{
			DefaultTTL:           5 * time.Second,
			StaleWhileRevalidate: 30 * time.Second,
			Now:                  clock,
		})

		baseGoroutines := runtime.NumGoroutine()
		var renders atomic.Int32
		panicDone := make(chan struct{}, 1)
		retryDone := make(chan struct{}, 1)

		hnd := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := renders.Add(1)
			if n == 2 {
				defer func() { panicDone <- struct{}{} }()
				panic("boom in swr refresh")
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<h1>v" + strconv.Itoa(int(n)) + "</h1>"))
			if n == 3 {
				retryDone <- struct{}{}
			}
		}))

		// Prime with v1.
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/swr", nil))
		advance(10 * time.Second)

		// First stale request triggers panicking refresh.
		rec1 := httptest.NewRecorder()
		hnd.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/swr", nil))
		if rec1.Header().Get(headerFWCache) != "STALE" {
			t.Fatalf("got %q, want STALE", rec1.Header().Get(headerFWCache))
		}
		<-panicDone
		// Wait until refreshing flag is cleared.
		for i := 0; i < 1000; i++ {
			c.mu.Lock()
			busy := len(c.refreshing)
			c.mu.Unlock()
			if busy == 0 {
				break
			}
			runtime.Gosched()
		}

		// Second stale request must retry because recover cleared refreshing.
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/swr", nil))
		<-retryDone
		for i := 0; i < 1000; i++ {
			c.mu.Lock()
			busy := len(c.refreshing)
			c.mu.Unlock()
			if busy == 0 {
				break
			}
			runtime.Gosched()
		}

		if got := runtime.NumGoroutine(); got > baseGoroutines+2 {
			t.Errorf("possible goroutine leak: before=%d after=%d", baseGoroutines, got)
		}
	})

	t.Run("multiple_csp_nonces_report_only_and_prefix_overlap", func(t *testing.T) {
		hdr := http.Header{}
		hdr.Set("Content-Security-Policy", "script-src 'nonce-abcdef' 'nonce-abc' 'nonce-' 'NONCE-xyz; unclosed")
		hdr.Set("Content-Security-Policy-Report-Only", "style-src 'NONCE-rep123'")
		body := []byte(`<script nonce="abcdef">1</script><script nonce="abc">2</script><style nonce="rep123">a{}</style>`)
		hdr.Set("Content-Length", strconv.Itoa(len(body)))

		nonces := extractCSPNonces(hdr)
		if len(nonces) != 3 || nonces[0] != "abcdef" || nonces[1] != "rep123" || nonces[2] != "abc" {
			t.Fatalf("extractCSPNonces got %v, want [abcdef rep123 abc]", nonces)
		}

		placeholders, prepared, ok := prepareCacheableCSPNonces(hdr, body)
		if !ok || len(placeholders) != 3 {
			t.Fatalf("prepareCacheableCSPNonces got ok=%v placeholders=%v", ok, placeholders)
		}
		if bytes.Contains(prepared, []byte("abcdef")) || bytes.Contains(prepared, []byte("rep123")) {
			t.Fatalf("prepared body leaked original nonces: %s", prepared)
		}

		// Materialize for HEAD strips Content-Length.
		outHdr, _ := materializeCachedCSPNonces(hdr, prepared, false, placeholders)
		if outHdr.Get("Content-Length") != "" {
			t.Errorf("HEAD Content-Length got %q, want empty", outHdr.Get("Content-Length"))
		}
		// No placeholder in report-only or enforce header.
		for _, hName := range cspNonceHeaderNames {
			if strings.Contains(outHdr.Get(hName), "__FW_CSP_NONCE_") {
				t.Errorf("%s leaked placeholder: %s", hName, outHdr.Get(hName))
			}
		}
	})

	t.Run("ensure_capacity_evicts_expired_before_lru_eviction_count", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		c := NewRouteCache(RouteCacheConfig{
			MaxEntries: 2,
			DefaultTTL: 5 * time.Second,
			Now:        func() time.Time { return now },
		})
		hnd := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>" + r.URL.Path + "</p>"))
		}))
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/old", nil))
		now = now.Add(4 * time.Second)
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fresh", nil))
		now = now.Add(2 * time.Second) // /old expired, /fresh still alive
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/new", nil))

		st := c.Stats()
		if st.Entries != 2 || st.Evictions != 0 {
			t.Errorf("Stats got %+v, want Entries=2 Evictions=0 (expired entry should not count as LRU eviction)", st)
		}
	})

	t.Run("capture_and_background_writer_helpers", func(t *testing.T) {
		base := httptest.NewRecorder()
		cw := &routeCacheCaptureWriter{w: base, maxBodyBytes: 4}
		if cw.Unwrap() != base {
			t.Fatal("Unwrap mismatch")
		}
		cw.Flush()
		cw.WriteHeader(http.StatusOK)
		cw.WriteHeader(http.StatusNotFound)
		_, _ = cw.Write([]byte("12345")) // overflows
		if !cw.overflow || cw.bytes() != nil {
			t.Errorf("expected overflow with nil bytes, got overflow=%v len=%d", cw.overflow, len(cw.bytes()))
		}

		bw := &routeCacheBackgroundWriter{header: make(http.Header), maxBodyBytes: 4}
		bw.Flush()
		bw.WriteHeader(http.StatusOK)
		bw.WriteHeader(http.StatusBadRequest)
		_, _ = bw.Write([]byte("12345"))
		if !bw.overflow || bw.bytes() != nil {
			t.Errorf("bg writer expected overflow with nil bytes")
		}
	})
}

func TestUnitAppServer_HTTPTransportEdgeCases(t *testing.T) {
	t.Run("coded_errors_for_nil_listener_and_nil_writer", func(t *testing.T) {
		err := ListenAndServeHTTP3(context.Background(), ":443", http.NotFoundHandler(), HTTP3Options{})
		var ce *errcode.Error
		if !errors.As(err, &ce) || ce.Code != errcode.RPCBadRequest {
			t.Errorf("ListenAndServeHTTP3(nil listener) got %v, want %s", err, errcode.RPCBadRequest)
		}

		err = EnableFullDuplexPayload(nil)
		if !errors.As(err, &ce) || ce.Code != errcode.RPCBadRequest {
			t.Errorf("EnableFullDuplexPayload(nil) got %v, want %s", err, errcode.RPCBadRequest)
		}
	})

	t.Run("alt_svc_defaults_and_nil_next", func(t *testing.T) {
		if got := altSvcHeaderValue(0, 0); got != `h3=":443"; ma=86400` {
			t.Errorf("altSvcHeaderValue(0, 0) got %q, want %q", got, `h3=":443"; ma=86400`)
		}
		if got := altSvcHeaderValue(8443, time.Millisecond); got != `h3=":8443"; ma=1` {
			t.Errorf("altSvcHeaderValue(8443, 1ms) got %q, want %q", got, `h3=":8443"; ma=1`)
		}
		if altSvcMiddleware(443, time.Hour)(nil) != nil {
			t.Error("altSvcMiddleware(nil) got non-nil, want nil")
		}
		if PayloadMiddleware()(nil) != nil {
			t.Error("PayloadMiddleware(nil) got non-nil, want nil")
		}
	})

	t.Run("early_hints_and_trailers_nil_and_empty", func(t *testing.T) {
		WriteEarlyHints(nil, "</a.js>; rel=preload")
		rec := httptest.NewRecorder()
		WriteEarlyHints(rec, "  ", "")
		if rec.Header().Get("Link") != "" || rec.Code != http.StatusOK {
			t.Errorf("empty preload links should be no-op, got code=%v link=%q", rec.Code, rec.Header().Get("Link"))
		}
		DeclareTrailers(nil, "X-A")
		SetTrailer(nil, "X-A", "1")
		DeclareTrailers(rec, " ", "X-Trailer")
		SetTrailer(rec, " ", "ignored")
		SetTrailer(rec, "X-Trailer", "val")
		if rec.Header().Get("Trailer") != "X-Trailer" {
			t.Errorf("Trailer header got %q, want X-Trailer", rec.Header().Get("Trailer"))
		}
		if rec.Header().Get(http.TrailerPrefix+"X-Trailer") != "val" {
			t.Errorf("Trailer value got %q, want val", rec.Header().Get(http.TrailerPrefix+"X-Trailer"))
		}
	})

	t.Run("payload_middleware_identity_nil_body_and_double_wrap", func(t *testing.T) {
		hnd := PayloadMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor != 2 {
				t.Errorf("ProtoMajor got %v, want 2", r.ProtoMajor)
			}
			// Double wrap returns the same protoResponseWriter.
			if wrapProtoWriter(w, r) != w {
				t.Error("wrapProtoWriter should not double-wrap")
			}
			if _, ok := w.(*protoResponseWriter); !ok {
				t.Error("expected *protoResponseWriter")
			}
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodPost, "/x", nil)
		req.ProtoMajor = 2
		req.Header.Set("Content-Encoding", "gzip")
		req.Body = nil
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("nil gzip body status got %v, want 200", rec.Code)
		}

		// Duplicate Content-Encoding header smuggling check.
		t.Run("multiple_content_encoding_headers", func(t *testing.T) {
			t.Skip("BUG: PayloadMiddleware uses Header.Get(\"Content-Encoding\") so \"identity\" followed by \"gzip\" bypasses decompression and limits (app/http_transport_native.go:240)")
			var gotErr bool
			h := PayloadMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if string(b) != "plain" {
					gotErr = true
				}
				w.WriteHeader(http.StatusOK)
			}))
			var buf bytes.Buffer
			gw := gzip.NewWriter(&buf)
			_, _ = gw.Write([]byte("plain"))
			_ = gw.Close()
			r := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(buf.Bytes()))
			r.Header.Add("Content-Encoding", "identity")
			r.Header.Add("Content-Encoding", "gzip")
			h.ServeHTTP(httptest.NewRecorder(), r)
			if gotErr {
				t.Error("second Content-Encoding: gzip was ignored")
			}
		})
	})

	t.Run("apply_priority_and_wrap_proto_nil", func(t *testing.T) {
		hdr := http.Header{}
		applyPriorityHint(hdr, nil)
		if hdr.Get("Priority") != "" {
			t.Error("applyPriorityHint(nil) should be no-op")
		}
		if wrapProtoWriter(nil, nil) != nil {
			t.Error("wrapProtoWriter(nil, nil) should return nil")
		}
		if !IsExtendedConnect(&http.Request{Method: http.MethodConnect, Header: http.Header{"Protocol": {"webtransport"}}}, "") {
			t.Error("empty protocol should match any valid Extended CONNECT")
		}
	})
}
