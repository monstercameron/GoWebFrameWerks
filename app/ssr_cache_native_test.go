//go:build !js || !wasm

package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRouteCacheHitMissSortedQueryAndHead(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewRouteCache(RouteCacheConfig{
		DefaultTTL: 30 * time.Second,
		Now:        func() time.Time { return now },
	})

	var renders atomic.Int32
	h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := renders.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Custom", "ok")
		_, _ = fmt.Fprintf(w, "<html>render-%d</html>", n)
	}))

	// 1. First GET is MISS.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/articles?b=2&a=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("X-FW-Cache=%q, want MISS", got)
	}
	if got := rec.Body.String(); got != "<html>render-1</html>" {
		t.Fatalf("body=%q, want render-1", got)
	}

	// 2. Reordered query string hits same cache entry.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/articles?a=1&b=2", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("X-FW-Cache=%q, want HIT", got)
	}
	if got := rec.Header().Get("X-Custom"); got != "ok" {
		t.Fatalf("X-Custom=%q, want ok", got)
	}
	if got := rec.Body.String(); got != "<html>render-1</html>" {
		t.Fatalf("body=%q, want cached render-1", got)
	}
	if renders.Load() != 1 {
		t.Fatalf("renders=%d, want 1", renders.Load())
	}

	// 3. HEAD hits GET entry without body.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/articles?a=1&b=2", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("HEAD X-FW-Cache=%q, want HIT", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD body len=%d, want 0", rec.Body.Len())
	}

	// 4. HEAD first does not poison subsequent GET with empty body.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/head-first", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("HEAD first X-FW-Cache=%q, want MISS", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/head-first", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("HEAD second X-FW-Cache=%q, want HIT", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/head-first", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("GET after HEAD X-FW-Cache=%q, want MISS", got)
	}
	if !strings.Contains(rec.Body.String(), "<html>render-") {
		t.Fatalf("GET after HEAD body=%q, want full HTML", rec.Body.String())
	}
}

func TestRouteCacheTagAndPathInvalidation(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewRouteCache(RouteCacheConfig{
		DefaultTTL: time.Minute,
		Now:        func() time.Time { return now },
	})

	var renders atomic.Int32
	h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := renders.Add(1)
		switch r.URL.Path {
		case "/posts/1":
			TagRouteCache(r, "posts", "post:1")
		case "/posts/2":
			TagRouteCache(r, "posts", "post:2")
		case "/about":
			TagRouteCacheContext(r.Context(), "static", "about")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<p>%s#%d</p>", r.URL.Path, n)
	}))

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	_ = get("/posts/1")
	_ = get("/posts/2")
	_ = get("/about")
	if got := cache.Stats().Entries; got != 3 {
		t.Fatalf("entries=%d, want 3", got)
	}

	// InvalidateTag removes only matching tag entries.
	if removed := cache.InvalidateTag("post:1"); removed != 1 {
		t.Fatalf("InvalidateTag(post:1)=%d, want 1", removed)
	}
	if got := get("/posts/1").Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("/posts/1 after invalidation=%q, want MISS", got)
	}
	if got := get("/posts/2").Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("/posts/2 unaffected=%q, want HIT", got)
	}

	// InvalidateTags removes union of tags counting each entry once.
	if removed := cache.InvalidateTags("posts", "post:2", "missing"); removed != 2 {
		t.Fatalf("InvalidateTags=%d, want 2", removed)
	}
	if got := cache.Stats().Entries; got != 1 {
		t.Fatalf("entries after InvalidateTags=%d, want 1", got)
	}

	// InvalidatePath removes /about and reports false when absent.
	if !cache.InvalidatePath("/about") {
		t.Fatal("InvalidatePath(/about) got false, want true")
	}
	if cache.InvalidatePath("/about") {
		t.Fatal("second InvalidatePath(/about) got true, want false")
	}

	// Purge clears all entries.
	_ = get("/posts/1")
	_ = get("/about")
	cache.Purge()
	if got := cache.Stats().Entries; got != 0 {
		t.Fatalf("entries after Purge=%d, want 0", got)
	}
}

func TestRouteCacheSWRSingleFlightAndInvalidationRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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

		cache := NewRouteCache(RouteCacheConfig{
			DefaultTTL:           10 * time.Second,
			StaleWhileRevalidate: 30 * time.Second,
			Now:                  clock,
		})

		var renders atomic.Int32
		refreshStarted := make(chan struct{}, 10)
		allowRefreshFinish := make(chan struct{})
		refreshDone := make(chan struct{}, 10)

		h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := renders.Add(1)
			TagRouteCache(r, "home")
			if n >= 2 {
				select {
				case refreshStarted <- struct{}{}:
				default:
				}
				<-allowRefreshFinish
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, "<h1>v%d</h1>", n)
			if n >= 2 {
				select {
				case refreshDone <- struct{}{}:
				default:
				}
			}
		}))

		// Prime cache with v1.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Body.String() != "<h1>v1</h1>" || rec.Header().Get("X-FW-Cache") != "MISS" {
			t.Fatalf("prime failed: cache=%q body=%q", rec.Header().Get("X-FW-Cache"), rec.Body.String())
		}

		// Move into SWR window (15s > 10s TTL, < 40s TTL+SWR).
		advance(15 * time.Second)

		// Fire 8 concurrent stale requests; all must receive STALE v1 immediately,
		// and background refresh must be coalesced to exactly 1 handler call.
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := httptest.NewRecorder()
				h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/", nil))
				if r.Header().Get("X-FW-Cache") != "STALE" {
					t.Errorf("concurrent stale X-FW-Cache=%q, want STALE", r.Header().Get("X-FW-Cache"))
				}
				if r.Body.String() != "<h1>v1</h1>" {
					t.Errorf("concurrent stale body=%q, want <h1>v1</h1>", r.Body.String())
				}
			}()
		}
		wg.Wait()
		if got := cache.Stats().StaleHits; got != 8 {
			t.Fatalf("StaleHits right after concurrent burst=%d, want 8", got)
		}

		// Wait for background refresh to begin, confirm single-flight (renders == 2).
		select {
		case <-refreshStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for background SWR refresh to start")
		}
		if got := renders.Load(); got != 2 {
			t.Fatalf("renders during single-flight SWR=%d, want 2", got)
		}

		// Release background refresh and wait for it to store v2.
		close(allowRefreshFinish)
		select {
		case <-refreshDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for background SWR refresh to finish")
		}

		// Poll briefly for background store to commit.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			r := httptest.NewRecorder()
			h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/", nil))
			if r.Header().Get("X-FW-Cache") == "HIT" && r.Body.String() == "<h1>v2</h1>" {
				goto updatedOK
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("expected cache to serve fresh HIT with v2 after background SWR refresh")

	updatedOK:
		st := cache.Stats()
		if st.StaleHits < 8 {
			t.Fatalf("StaleHits=%d, want >= 8", st.StaleHits)
		}
		if st.Hits < 1 {
			t.Fatalf("Hits=%d, want >= 1", st.Hits)
		}

		// Past full TTL + SWR window -> MISS.
		advance(50 * time.Second)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Header().Get("X-FW-Cache") != "MISS" {
			t.Fatalf("after SWR expiry X-FW-Cache=%q, want MISS", rec.Header().Get("X-FW-Cache"))
		}
	})
}

func TestRouteCacheSWRDoesNotResurrectInvalidatedEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var nowMu sync.Mutex
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		}
		cache := NewRouteCache(RouteCacheConfig{
			DefaultTTL:           5 * time.Second,
			StaleWhileRevalidate: 30 * time.Second,
			Now:                  clock,
		})

		var renders atomic.Int32
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := renders.Add(1)
			TagRouteCache(r, "item:42")
			if n == 2 {
				started <- struct{}{}
				<-release
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, "<div>v%d</div>", n)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/item/42", nil))

		nowMu.Lock()
		now = now.Add(10 * time.Second)
		nowMu.Unlock()

		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/item/42", nil))
		if rec.Header().Get("X-FW-Cache") != "STALE" {
			t.Fatalf("want STALE, got %q", rec.Header().Get("X-FW-Cache"))
		}
		<-started

		// Invalidate tag while background refresh is in flight.
		if removed := cache.InvalidateTag("item:42"); removed != 1 {
			t.Fatalf("InvalidateTag=%d, want 1", removed)
		}
		close(release)
		time.Sleep(25 * time.Millisecond)

		if got := cache.Stats().Entries; got != 0 {
			t.Fatalf("entries=%d, want 0 (in-flight refresh must not resurrect invalidated entry)", got)
		}
	})
}

func TestRouteCacheBypassRulesAndLRUEviction(t *testing.T) {
	cache := NewRouteCache(RouteCacheConfig{
		MaxEntries:   2,
		MaxBodyBytes: 64,
		DefaultTTL:   time.Minute,
	})

	h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cookie":
			w.Header().Set("Set-Cookie", "sid=1")
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>cookie</p>"))
		case "/nostore":
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>no-store</p>"))
		case "/private":
			w.Header().Set("Cache-Control", "private, max-age=10")
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>private</p>"))
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/big":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(strings.Repeat("a", 128)))
		case "/error":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("<p>err</p>"))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, "<p>%s</p>", r.URL.Path)
		}
	}))

	// POST bypasses cache entirely (no X-FW-Cache header).
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/p1", nil))
	if got := rec.Header().Get("X-FW-Cache"); got != "" {
		t.Fatalf("POST X-FW-Cache=%q, want empty", got)
	}

	// Authenticated request with Cookie or Authorization bypasses by default.
	req := httptest.NewRequest(http.MethodGet, "/p1", nil)
	req.Header.Set("Cookie", "session=abc")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-FW-Cache"); got != "" {
		t.Fatalf("Cookie request X-FW-Cache=%q, want empty", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/p1", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-FW-Cache"); got != "" {
		t.Fatalf("Authorization request X-FW-Cache=%q, want empty", got)
	}

	// Uncacheable responses are never stored.
	for _, p := range []string{"/cookie", "/nostore", "/private", "/json", "/big", "/error"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if got := cache.Stats().Entries; got != 0 {
			t.Fatalf("path %s should not be cached, entries=%d", p, got)
		}
	}

	// LRU eviction with MaxEntries=2.
	for _, p := range []string{"/a", "/b"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
	}
	// Touch /a so /b becomes LRU.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/a", nil))
	if rec.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("expected /a HIT, got %q", rec.Header().Get("X-FW-Cache"))
	}
	// Insert /c -> evicts /b.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/c", nil))
	st := cache.Stats()
	if st.Entries != 2 || st.Evictions != 1 {
		t.Fatalf("Stats=%+v, want Entries=2 Evictions=1", st)
	}
	// /b must be MISS now.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/b", nil))
	if rec.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("expected evicted /b to be MISS, got %q", rec.Header().Get("X-FW-Cache"))
	}
}

func TestRouteCacheAllowAuthenticatedAndCustomKeyFunc(t *testing.T) {
	authCache := NewRouteCache(RouteCacheConfig{
		AllowAuthenticated: true,
		DefaultTTL:         time.Minute,
	})
	h := authCache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<p>ok</p>"))
	}))

	req := httptest.NewRequest(http.MethodGet, "/dash", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("first AllowAuthenticated=%q, want MISS", rec.Header().Get("X-FW-Cache"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("second AllowAuthenticated=%q, want HIT", rec.Header().Get("X-FW-Cache"))
	}

	customCache := NewRouteCache(RouteCacheConfig{
		KeyFunc: func(r *http.Request) string {
			return r.Header.Get("X-Tenant") + ":" + r.URL.Path
		},
	})
	ch := customCache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<p>%s</p>", r.Header.Get("X-Tenant"))
	}))

	reqA := httptest.NewRequest(http.MethodGet, "/home", nil)
	reqA.Header.Set("X-Tenant", "acme")
	reqB := httptest.NewRequest(http.MethodGet, "/home", nil)
	reqB.Header.Set("X-Tenant", "globex")

	recA := httptest.NewRecorder()
	ch.ServeHTTP(recA, reqA)
	recB := httptest.NewRecorder()
	ch.ServeHTTP(recB, reqB)
	if recB.Body.String() != "<p>globex</p>" {
		t.Fatalf("tenant isolation failed: got %q", recB.Body.String())
	}
}

func TestRouteCacheRotatesCSPNoncePerHit(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewRouteCache(RouteCacheConfig{
		DefaultTTL:           30 * time.Second,
		StaleWhileRevalidate: 30 * time.Second,
		Now:                  func() time.Time { return now },
	})

	var renders atomic.Int32
	h := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		renders.Add(1)
		nonce := defaultCSPNonce(r)
		applySecurityHeaders(w.Header(), nonce, false, COEPCredentialless)
		body := fmt.Sprintf(
			`<!DOCTYPE html><html><head><style nonce="%s">body{color:red}</style></head><body><script nonce="%s">console.log("ok")</script></body></html>`,
			nonce, nonce,
		)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("ETag", `"static-v1"`)
		_, _ = w.Write([]byte(body))
	}))

	extractSingleNonce := func(t *testing.T, rec *httptest.ResponseRecorder) string {
		t.Helper()
		nonces := extractCSPNonces(rec.Header())
		if len(nonces) != 1 {
			t.Fatalf("expected 1 CSP nonce in header %q, got %v", rec.Header().Get("Content-Security-Policy"), nonces)
		}
		return nonces[0]
	}

	// Request 1: MISS
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/landing", nil))
	if rec1.Code != http.StatusOK || rec1.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("req1 status=%d cache=%q", rec1.Code, rec1.Header().Get("X-FW-Cache"))
	}
	nonce1 := extractSingleNonce(t, rec1)
	body1 := rec1.Body.String()
	if !strings.Contains(body1, `<script nonce="`+nonce1+`">`) || !strings.Contains(body1, `<style nonce="`+nonce1+`">`) {
		t.Fatalf("req1 body missing nonce1 %q: %s", nonce1, body1)
	}

	// Request 2: HIT -> fresh nonce2 != nonce1, matching both CSP header and body, nonce1 absent.
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/landing", nil))
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("req2 status=%d cache=%q, want 200 HIT", rec2.Code, rec2.Header().Get("X-FW-Cache"))
	}
	if renders.Load() != 1 {
		t.Fatalf("renders = %d, want 1 (2nd request must be cache HIT)", renders.Load())
	}
	nonce2 := extractSingleNonce(t, rec2)
	if nonce2 == nonce1 {
		t.Fatalf("cache HIT replayed CSP nonce %q", nonce1)
	}
	body2 := rec2.Body.String()
	if !strings.Contains(body2, `<script nonce="`+nonce2+`">`) || !strings.Contains(body2, `<style nonce="`+nonce2+`">`) {
		t.Fatalf("req2 body missing fresh nonce2 %q: %s", nonce2, body2)
	}
	if strings.Contains(body2, nonce1) || strings.Contains(rec2.Header().Get("Content-Security-Policy"), nonce1) {
		t.Fatalf("req2 leaked previous nonce1 %q", nonce1)
	}
	if strings.Contains(body2, "__FW_CSP_NONCE_") || strings.Contains(rec2.Header().Get("Content-Security-Policy"), "__FW_CSP_NONCE_") {
		t.Fatalf("req2 leaked internal nonce placeholder")
	}
	if cl := rec2.Header().Get("Content-Length"); cl != strconv.Itoa(len(body2)) {
		t.Fatalf("req2 Content-Length = %q, want %d", cl, len(body2))
	}
	if etag := rec2.Header().Get("ETag"); etag != "" {
		t.Fatalf("req2 should strip stale ETag for nonce-rotated body, got %q", etag)
	}

	// Request 3: Concurrent HITs must each receive unique nonces without data races.
	const workers = 12
	gotNonces := make([]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := httptest.NewRecorder()
			h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/landing", nil))
			if r.Header().Get("X-FW-Cache") != "HIT" {
				t.Errorf("worker %d expected HIT, got %q", idx, r.Header().Get("X-FW-Cache"))
				return
			}
			n := extractSingleNonce(t, r)
			b := r.Body.String()
			if !strings.Contains(b, `<script nonce="`+n+`">`) {
				t.Errorf("worker %d body missing its own nonce %q", idx, n)
			}
			if strings.Contains(b, nonce1) {
				t.Errorf("worker %d leaked nonce1", idx)
			}
			gotNonces[idx] = n
		}(i)
	}
	wg.Wait()

	seen := map[string]bool{nonce1: true, nonce2: true}
	for i, n := range gotNonces {
		if n == "" || seen[n] {
			t.Fatalf("worker %d received duplicate or empty nonce %q", i, n)
		}
		seen[n] = true
	}

	// Precompressed response with CSP nonce must NOT be cached (cannot safely rotate compressed bytes).
	gzHandler := cache.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := defaultCSPNonce(r)
		applySecurityHeaders(w.Header(), nonce, false, COEPCredentialless)
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write([]byte("compressed-bytes"))
	}))
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		gzHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/compressed", nil))
		if rec.Header().Get("X-FW-Cache") != "MISS" {
			t.Fatalf("compressed nonce response attempt %d: got %q, want MISS", i+1, rec.Header().Get("X-FW-Cache"))
		}
	}
}
