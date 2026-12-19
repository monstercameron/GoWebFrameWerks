//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestUnitAppSSRComponentCacheEdgesAndBoundaries(t *testing.T) {
	t.Run("nil_receivers_and_nil_contexts", func(t *testing.T) {
		var nilCache *ComponentCache
		if got := nilCache.RevalidateTag("a"); got != 0 {
			t.Errorf("nil RevalidateTag got %d, want 0", got)
		}
		nilCache.Purge()
		if st := nilCache.Stats(); st != (ComponentCacheStats{}) {
			t.Errorf("nil Stats got %+v, want zero", st)
		}
		if got := RevalidateTag(context.Background(), "a"); got != 0 {
			t.Errorf("RevalidateTag without cache got %d, want 0", got)
		}
		if got := RevalidateTag(nil, "a"); got != 0 {
			t.Errorf("RevalidateTag(nil) got %d, want 0", got)
		}
		if _, ok := CacheScopeFromContext(nil); ok {
			t.Errorf("CacheScopeFromContext(nil) got ok=true, want false")
		}
		if _, ok := ComponentCacheFromContext(nil); ok {
			t.Errorf("ComponentCacheFromContext(nil) got ok=true, want false")
		}
		if _, ok := ComponentCacheFromContext(WithComponentCache(context.Background(), nil)); ok {
			t.Errorf("ComponentCacheFromContext(nil cache) got ok=true, want false")
		}
		if isInsideComponentCache(nil) {
			t.Errorf("isInsideComponentCache(nil) got true, want false")
		}
		ctx := WithCacheScope(nil, "  tenant-1  ")
		if scope, ok := CacheScopeFromContext(ctx); !ok || scope != "tenant-1" {
			t.Errorf("WithCacheScope(nil) got (%q, %v), want (\"tenant-1\", true)", scope, ok)
		}
		cache := NewComponentCache(0)
		if cache.maxEntries != defaultComponentCacheMaxEntries {
			t.Errorf("NewComponentCache(0) maxEntries got %d, want %d", cache.maxEntries, defaultComponentCacheMaxEntries)
		}
		cacheNeg := NewComponentCache(-5)
		if cacheNeg.maxEntries != defaultComponentCacheMaxEntries {
			t.Errorf("NewComponentCache(-5) maxEntries got %d, want %d", cacheNeg.maxEntries, defaultComponentCacheMaxEntries)
		}
		if out := RenderNodeSSR(nil, CacheComponent(nil, "k", nil), nil, nil, nil); out != "" {
			t.Errorf("CacheComponent nil render got %q, want empty", out)
		}
	})

	t.Run("exact_ttl_boundary_and_expired_eviction_before_lru", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		cache := NewComponentCache(2)
		cache.now = func() time.Time { return now }
		ctx := WithCacheScope(WithComponentCache(context.Background(), cache), "u1")

		// Non-positive TTL defaults to 60s.
		RenderNodeSSR(ctx, CacheComponent(ctx, "def", func(context.Context) h.Node { return h.T("d1") }, nil, CacheTTL(0), CacheTTL(-1*time.Second)), nil, nil, nil)
		now = now.Add(60*time.Second - time.Nanosecond)
		if got := RenderNodeSSR(ctx, CacheComponent(ctx, "def", func(context.Context) h.Node { return h.T("d2") }), nil, nil, nil); got != "d1" {
			t.Errorf("at TTL-1ns got %q, want %q", got, "d1")
		}
		now = now.Add(time.Nanosecond)
		if got := RenderNodeSSR(ctx, CacheComponent(ctx, "def", func(context.Context) h.Node { return h.T("d2") }), nil, nil, nil); got != "d2" {
			t.Errorf("at exact TTL got %q, want %q", got, "d2")
		}

		// Fill capacity with one short TTL entry (k1) and one long TTL entry (k2).
		cache.Purge()
		RenderNodeSSR(ctx, CacheComponent(ctx, "k1", func(context.Context) h.Node { return h.T("v1") }, CacheTTL(5*time.Second)), nil, nil, nil)
		RenderNodeSSR(ctx, CacheComponent(ctx, "k2", func(context.Context) h.Node { return h.T("v2") }, CacheTTL(30*time.Second)), nil, nil, nil)
		// Expire k1; inserting k3 must purge expired k1 without incrementing Evictions or dropping live k2.
		now = now.Add(5 * time.Second)
		RenderNodeSSR(ctx, CacheComponent(ctx, "k3", func(context.Context) h.Node { return h.T("v3") }, CacheTTL(30*time.Second)), nil, nil, nil)
		if st := cache.Stats(); st.Evictions != 0 || st.Entries != 2 {
			t.Errorf("expected expired-before-LRU eviction (Evictions=0, Entries=2), got %+v", st)
		}
		if got := RenderNodeSSR(ctx, CacheComponent(ctx, "k2", func(context.Context) h.Node { return h.T("v2-new") }), nil, nil, nil); got != "v2" {
			t.Errorf("live k2 should survive expired k1 cleanup, got %q", got)
		}
	})

	t.Run("tag_overwrite_cleanup_whitespace_and_purge", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		cache := NewComponentCache(8)
		cache.now = func() time.Time { return now }
		ctx := WithCacheScope(WithComponentCache(context.Background(), cache), "u1")

		// Seed k with tag "old".
		RenderNodeSSR(ctx, CacheComponent(ctx, "k", func(context.Context) h.Node { return h.T("v1") }, CacheTTL(10*time.Second), CacheTags("old", "", "   ")), nil, nil, nil)
		// Expire k and overwrite with tag "new".
		now = now.Add(11 * time.Second)
		RenderNodeSSR(ctx, CacheComponent(ctx, "k", func(context.Context) h.Node { return h.T("v2") }, CacheTTL(10*time.Second), CacheTags(" new ", "new")), nil, nil, nil)
		// Revalidating "old" must not remove anything.
		if removed := cache.RevalidateTag("old", "", "   ", "unknown"); removed != 0 {
			t.Errorf("RevalidateTag(old) got %d, want 0", removed)
		}
		// Empty RevalidateTag call returns 0.
		if removed := cache.RevalidateTag(); removed != 0 {
			t.Errorf("RevalidateTag() got %d, want 0", removed)
		}
		// Duplicate tags in single call count distinct entries once.
		if removed := cache.RevalidateTag("new", "new"); removed != 1 {
			t.Errorf("RevalidateTag(new, new) got %d, want 1", removed)
		}
		// Verify Purge clears entries and tagIndex.
		RenderNodeSSR(ctx, CacheComponent(ctx, "p", func(context.Context) h.Node { return h.T("vp") }, CachePublic(), CacheTags("t1")), nil, nil, nil)
		cache.Purge()
		if st := cache.Stats(); st.Entries != 0 {
			t.Errorf("after Purge Entries got %d, want 0", st.Entries)
		}
		if removed := cache.RevalidateTag("t1"); removed != 0 {
			t.Errorf("after Purge RevalidateTag got %d, want 0", removed)
		}
	})

	t.Run("cache_hole_nil_render_and_nil_fallback", func(t *testing.T) {
		cache := NewComponentCache(4)
		ctx := WithComponentCache(context.Background(), cache)

		// Outside cache with nil render falls back to fallback node.
		if got := RenderNodeSSR(ctx, CacheHole("h", h.Span(h.T("fb")), nil), nil, nil, nil); got != "<!--$aw::0--><span>fb</span><!--/$aw::0-->" {
			t.Errorf("CacheHole nil render got %q, want %q", got, "<!--$aw::0--><span>fb</span><!--/$aw::0-->")
		}
		// Inside cache with nil fallback emits empty markers.
		shell := CacheComponent(ctx, "shell", func(context.Context) h.Node {
			return CacheHole("empty", nil, func(context.Context) h.Node { return h.T("live") })
		}, CachePublic())
		want := `<!--$aw::0--><!--fw:ppr:hole name="empty"--><!--/fw:ppr:hole--><!--/$aw::0-->`
		if got := RenderNodeSSR(ctx, shell, nil, nil, nil); got != want {
			t.Errorf("CacheHole nil fallback got %q, want %q", got, want)
		}
	})

	t.Run("cache_public_then_private_option_and_empty_cached_output", func(t *testing.T) {
		cache := NewComponentCache(4)
		ctx := WithComponentCache(context.Background(), cache)
		var calls atomic.Int32
		// CachePublic followed by CachePrivate enforces private bypass when unscoped.
		_ = RenderNodeSSR(ctx, CacheComponent(ctx, "k", func(context.Context) h.Node {
			calls.Add(1)
			return h.None()
		}, CachePublic(), CachePrivate()), nil, nil, nil)
		if st := cache.Stats(); st.BypassedUnscoped != 1 || st.Entries != 0 {
			t.Errorf("CachePrivate override expected bypass, got %+v", st)
		}

		// Empty output cached cleanly on hit.
		scoped := WithCacheScope(ctx, "u1")
		_ = RenderNodeSSR(scoped, CacheComponent(scoped, "empty", func(context.Context) h.Node {
			calls.Add(1)
			return h.None()
		}), nil, nil, nil)
		out := RenderNodeSSR(scoped, CacheComponent(scoped, "empty", func(context.Context) h.Node {
			calls.Add(1)
			return h.T("should-not-render")
		}), nil, nil, nil)
		if out != "" || calls.Load() != 2 {
			t.Errorf("empty cached hit got (%q, calls=%d), want (\"\", 2)", out, calls.Load())
		}
	})

	t.Run("concurrent_access_and_invalidation", func(t *testing.T) {
		cache := NewComponentCache(16)
		const workers = 16
		const iters = 40
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			w := w
			go func() {
				defer wg.Done()
				scope := "user-" + strconv.Itoa(w%4)
				ctx := WithCacheScope(WithComponentCache(context.Background(), cache), scope)
				for i := 0; i < iters; i++ {
					key := "item-" + strconv.Itoa(i%8)
					want := scope + ":" + key
					node := CacheComponent(ctx, key, func(context.Context) h.Node {
						return h.T(want)
					}, CacheTags("grp-"+strconv.Itoa(i%3)))
					got := RenderNodeSSR(ctx, node, nil, nil, nil)
					if got != want {
						t.Errorf("cross-scope corruption: got %q, want %q", got, want)
					}
					if i%11 == 0 {
						cache.RevalidateTag("grp-" + strconv.Itoa(i%3))
					}
					if i%19 == 0 {
						_ = cache.Stats()
					}
				}
			}()
		}
		wg.Wait()
	})
}

func TestUnitAppSSRISREdgesAndWindows(t *testing.T) {
	t.Run("nil_receiver_and_invalid_static_args", func(t *testing.T) {
		var nilReg *ISRRegistry
		nilReg.Static("/a", func(context.Context, *http.Request) (h.Node, error) { return h.T("x"), nil })
		if got := nilReg.RevalidateTag("t"); got != 0 {
			t.Errorf("nil RevalidateTag got %d, want 0", got)
		}
		if nilReg.RevalidatePath("/a") {
			t.Errorf("nil RevalidatePath got true, want false")
		}
		rec := httptest.NewRecorder()
		nilReg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("nil Handler status got %d, want 404", rec.Code)
		}

		reg := NewISRRegistry()
		reg.Static("", func(context.Context, *http.Request) (h.Node, error) { return h.T("x"), nil })
		reg.Static("/nil-render", nil)
		reg.Static("/ok", func(context.Context, *http.Request) (h.Node, error) { return h.T("ok"), nil }, nil, ISRRevalidate(0), ISRStaleWhileRevalidate(-1*time.Second), ISRTags("", "  "))
		recOK := httptest.NewRecorder()
		reg.Handler().ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/ok", nil))
		if recOK.Code != http.StatusOK || recOK.Body.String() != "ok" {
			t.Errorf("GET /ok got (%d, %q), want (200, \"ok\")", recOK.Code, recOK.Body.String())
		}
	})

	t.Run("exact_fresh_stale_and_expired_boundaries", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		setNow := func(ts time.Time) {
			mu.Lock()
			now = ts
			mu.Unlock()
		}

		reg := NewISRRegistry()
		reg.now = clock
		var version atomic.Int64
		regenDone := make(chan struct{}, 2)

		reg.Static("/p", func(context.Context, *http.Request) (h.Node, error) {
			n := version.Add(1)
			if n >= 2 {
				regenDone <- struct{}{}
			}
			return h.T("v" + strconv.FormatInt(n, 10)), nil
		}, ISRRevalidate(10*time.Second), ISRStaleWhileRevalidate(20*time.Second))

		hnd := reg.Handler()
		doGet := func() (string, string) {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p", nil))
			return rec.Header().Get("X-FW-Cache"), rec.Body.String()
		}

		t0 := now
		if st, body := doGet(); st != "MISS" || body != "v1" {
			t.Fatalf("t0 got (%q, %q), want (\"MISS\", \"v1\")", st, body)
		}
		// freshUntil - 1ns -> HIT
		setNow(t0.Add(10*time.Second - time.Nanosecond))
		if st, body := doGet(); st != "HIT" || body != "v1" {
			t.Fatalf("fresh-1ns got (%q, %q), want (\"HIT\", \"v1\")", st, body)
		}
		// Past staleUntil -> MISS immediately (skips stale window)
		setNow(t0.Add(30 * time.Second))
		if st, body := doGet(); st != "MISS" || body != "v2" {
			t.Fatalf("exact staleUntil got (%q, %q), want (\"MISS\", \"v2\")", st, body)
		}
		<-regenDone
		// Zero SWR window expires immediately at exact freshUntil.
		reg0 := NewISRRegistry()
		reg0.now = clock
		var v0 atomic.Int64
		reg0.Static("/noswr", func(context.Context, *http.Request) (h.Node, error) {
			return h.T("z" + strconv.FormatInt(v0.Add(1), 10)), nil
		}, ISRRevalidate(5*time.Second))
		t1 := clock()
		rec1 := httptest.NewRecorder()
		reg0.Handler().ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/noswr", nil))
		setNow(t1.Add(5 * time.Second))
		rec2 := httptest.NewRecorder()
		reg0.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/noswr", nil))
		if rec2.Header().Get("X-FW-Cache") != "MISS" || rec2.Body.String() != "z2" {
			t.Fatalf("swr=0 at exact freshUntil got (%q, %q), want (\"MISS\", \"z2\")", rec2.Header().Get("X-FW-Cache"), rec2.Body.String())
		}
	})

	t.Run("allow_cookies_head_and_non_get_bypass", func(t *testing.T) {
		reg := NewISRRegistry()
		var renders atomic.Int64
		reg.Static("/shared", func(context.Context, *http.Request) (h.Node, error) {
			return h.T("r" + strconv.FormatInt(renders.Add(1), 10)), nil
		}, ISRRevalidate(time.Minute), ISRAllowCookies(true))

		hnd := reg.Handler()
		headRec := httptest.NewRecorder()
		hnd.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/shared", nil))
		if headRec.Code != http.StatusOK || headRec.Header().Get("X-FW-Cache") != "MISS" || headRec.Body.Len() != 0 {
			t.Fatalf("HEAD MISS got code=%d cache=%q bodyLen=%d", headRec.Code, headRec.Header().Get("X-FW-Cache"), headRec.Body.Len())
		}
		cookieReq := httptest.NewRequest(http.MethodGet, "/shared", nil)
		cookieReq.Header.Set("Cookie", "sid=1")
		cookieRec := httptest.NewRecorder()
		hnd.ServeHTTP(cookieRec, cookieReq)
		if cookieRec.Header().Get("X-FW-Cache") != "HIT" || cookieRec.Body.String() != "r1" {
			t.Fatalf("ISRAllowCookies(true) got (%q, %q), want (\"HIT\", \"r1\")", cookieRec.Header().Get("X-FW-Cache"), cookieRec.Body.String())
		}
		postRec := httptest.NewRecorder()
		hnd.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/shared", nil))
		if postRec.Header().Get("X-FW-Cache") != "BYPASS" || postRec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("POST bypass got cache=%q cc=%q", postRec.Header().Get("X-FW-Cache"), postRec.Header().Get("Cache-Control"))
		}
	})

	t.Run("render_error_not_cached_and_bg_error_and_panic_retry", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}

		reg := NewISRRegistry()
		reg.now = clock
		var mode atomic.Int32
		bgFinished := make(chan struct{}, 4)

		reg.Static("/flaky", func(context.Context, *http.Request) (h.Node, error) {
			switch mode.Load() {
			case 0:
				return nil, errors.New("cold fail")
			case 1:
				return h.T("good-v1"), nil
			case 2:
				bgFinished <- struct{}{}
				return nil, errors.New("bg fail")
			case 3:
				bgFinished <- struct{}{}
				panic("bg panic")
			default:
				bgFinished <- struct{}{}
				return h.T("recovered-v2"), nil
			}
		}, ISRRevalidate(5*time.Second), ISRStaleWhileRevalidate(60*time.Second))

		hnd := reg.Handler()
		// Cold error -> 500, not cached.
		recErr := httptest.NewRecorder()
		hnd.ServeHTTP(recErr, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		if recErr.Code != http.StatusInternalServerError {
			t.Fatalf("cold error status got %d, want 500", recErr.Code)
		}
		// Bypass error -> 500.
		recBypassErr := httptest.NewRecorder()
		hnd.ServeHTTP(recBypassErr, httptest.NewRequest(http.MethodPost, "/flaky", nil))
		if recBypassErr.Code != http.StatusInternalServerError {
			t.Fatalf("bypass error status got %d, want 500", recBypassErr.Code)
		}

		// Seed good-v1.
		mode.Store(1)
		recOK := httptest.NewRecorder()
		hnd.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		if recOK.Header().Get("X-FW-Cache") != "MISS" || recOK.Body.String() != "good-v1" {
			t.Fatalf("seed got (%q, %q)", recOK.Header().Get("X-FW-Cache"), recOK.Body.String())
		}

		// Advance into stale window; bg fail keeps good-v1 and releases refreshing lock.
		mu.Lock()
		now = now.Add(10 * time.Second)
		mu.Unlock()
		mode.Store(2)
		recS1 := httptest.NewRecorder()
		hnd.ServeHTTP(recS1, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		if recS1.Header().Get("X-FW-Cache") != "STALE" || recS1.Body.String() != "good-v1" {
			t.Fatalf("stale 1 got (%q, %q)", recS1.Header().Get("X-FW-Cache"), recS1.Body.String())
		}
		<-bgFinished
		waitRefreshingClear(t, reg, "/flaky")

		// Next stale request triggers bg panic; still serves good-v1 and releases refreshing lock.
		mode.Store(3)
		recS2 := httptest.NewRecorder()
		hnd.ServeHTTP(recS2, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		if recS2.Header().Get("X-FW-Cache") != "STALE" || recS2.Body.String() != "good-v1" {
			t.Fatalf("stale 2 got (%q, %q)", recS2.Header().Get("X-FW-Cache"), recS2.Body.String())
		}
		<-bgFinished
		waitRefreshingClear(t, reg, "/flaky")

		// Next stale request succeeds and refreshes cache.
		mode.Store(4)
		recS3 := httptest.NewRecorder()
		hnd.ServeHTTP(recS3, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		<-bgFinished
		waitRefreshingClear(t, reg, "/flaky")

		recHit := httptest.NewRecorder()
		hnd.ServeHTTP(recHit, httptest.NewRequest(http.MethodGet, "/flaky", nil))
		if recHit.Header().Get("X-FW-Cache") != "HIT" || recHit.Body.String() != "recovered-v2" {
			t.Fatalf("post-recovery got (%q, %q), want (\"HIT\", \"recovered-v2\")", recHit.Header().Get("X-FW-Cache"), recHit.Body.String())
		}
	})

	t.Run("invalidated_entry_not_resurrected_by_inflight_rebuild", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}

		reg := NewISRRegistry()
		reg.now = clock
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		var calls atomic.Int32

		reg.Static("/race", func(context.Context, *http.Request) (h.Node, error) {
			n := calls.Add(1)
			if n == 2 {
				started <- struct{}{}
				<-release
			}
			return h.T("v" + strconv.Itoa(int(n))), nil
		}, ISRRevalidate(5*time.Second), ISRStaleWhileRevalidate(60*time.Second), ISRTags("race"))

		hnd := reg.Handler()
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/race", nil))
		mu.Lock()
		now = now.Add(10 * time.Second)
		mu.Unlock()
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/race", nil))

		<-started
		// Invalidate while rebuild v2 is still in flight.
		if removed := reg.RevalidateTag("race"); removed != 1 {
			t.Fatalf("expected 1 invalidated entry, got %d", removed)
		}
		close(release)
		waitRefreshingClear(t, reg, "/race")

		// v2 must NOT have resurrected the entry.
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/race", nil))
		if rec.Header().Get("X-FW-Cache") != "MISS" || rec.Body.String() != "v3" {
			t.Fatalf("in-flight rebuild resurrected invalidated entry: cache=%q body=%q", rec.Header().Get("X-FW-Cache"), rec.Body.String())
		}
	})

	t.Run("revalidate_path_by_pattern_and_edges", func(t *testing.T) {
		reg := NewISRRegistry()
		reg.Static("/posts/{slug}", func(_ context.Context, r *http.Request) (h.Node, error) {
			return h.T(r.PathValue("slug")), nil
		}, ISRRevalidate(time.Minute), ISRTags("posts"))

		hnd := reg.Handler()
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/posts/a", nil))
		hnd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/posts/b?x=1", nil))

		if reg.RevalidatePath("") || reg.RevalidatePath("/nope") {
			t.Errorf("RevalidatePath empty/unknown should return false")
		}
		if reg.RevalidateTag() != 0 || reg.RevalidateTag("", "  ", "nope") != 0 {
			t.Errorf("RevalidateTag empty/unknown should return 0")
		}
		if !reg.RevalidatePath("/posts/b?x=1") {
			t.Errorf("RevalidatePath by full URI key should return true")
		}
		if !reg.RevalidatePath("/posts/{slug}") {
			t.Errorf("RevalidatePath by pattern should remove remaining /posts/a entry")
		}
		if reg.RevalidatePath("/posts/{slug}") {
			t.Errorf("second RevalidatePath on empty set should return false")
		}
	})
}

func waitRefreshingClear(t *testing.T, reg *ISRRegistry, key string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		reg.mu.Lock()
		_, busy := reg.refreshing[key]
		reg.mu.Unlock()
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for ISR refreshing flag to clear for %q", key)
		}
		runtime.Gosched()
	}
}
