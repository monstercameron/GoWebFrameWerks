//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestResolvedPeerKeyFunc(t *testing.T) {
	keyFunc := ResolvedPeerKeyFunc()

	for _, tc := range []struct {
		name string
		peer string
		want string
	}{
		{name: "resolved client", peer: "203.0.113.9", want: "203.0.113.9"},
		{name: "resolved ipv6 client", peer: "2001:db8:1:2::9", want: "2001:db8:1:2::/64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = "192.0.2.1:443"
			a, err := netip.ParseAddr(tc.peer)
			if err != nil {
				t.Fatal(err)
			}
			r = r.WithContext(context.WithValue(r.Context(), peerContextKey{}, Peer{Client: a}))
			if got := keyFunc(r); got != tc.want {
				t.Fatalf("keyFunc(r) = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("falls back without resolved peer", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "198.51.100.11:443"
		if got, want := keyFunc(r), ClientIPKey(r); got != want {
			t.Fatalf("keyFunc(r) = %q, want %q", got, want)
		}
	})
}

func TestConcurrencyGate_AllowsQueuesAndSheds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := NewConcurrencyGate(ConcurrencyGateConfig{
			MaxInFlight:   2,
			MaxQueue:      1,
			QueueTimeout:  2 * time.Second,
			RetryAfterSec: 7,
		})

		started := make(chan struct{}, 4)
		release := make(chan struct{})
		var maxObserved atomic.Int32
		var active atomic.Int32

		handler := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cur := active.Add(1)
			for {
				prev := maxObserved.Load()
				if cur <= prev || maxObserved.CompareAndSwap(prev, cur) {
					break
				}
			}
			started <- struct{}{}
			<-release
			active.Add(-1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))

		// Start 2 in-flight requests filling MaxInFlight.
		var wg sync.WaitGroup
		rec1 := httptest.NewRecorder()
		rec2 := httptest.NewRecorder()
		wg.Add(2)
		go func() {
			defer wg.Done()
			handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/ssr", nil))
		}()
		go func() {
			defer wg.Done()
			handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/ssr", nil))
		}()

		<-started
		<-started

		if got := gate.InFlight(); got != 2 {
			t.Fatalf("InFlight() = %d, want 2", got)
		}

		// Start 3rd request which must enter the queue (MaxQueue = 1).
		recQueued := httptest.NewRecorder()
		wg.Add(1)
		go func() {
			defer wg.Done()
			handler.ServeHTTP(recQueued, httptest.NewRequest(http.MethodGet, "/ssr", nil))
		}()

		// Wait briefly until the 3rd request is queued.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			gate.mu.Lock()
			qLen := len(gate.waiters)
			gate.mu.Unlock()
			if qLen == 1 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}

		// 4th request exceeds MaxInFlight + MaxQueue -> shed immediately with 503 + Retry-After.
		recShed := httptest.NewRecorder()
		handler.ServeHTTP(recShed, httptest.NewRequest(http.MethodGet, "/ssr", nil))
		if recShed.Code != http.StatusServiceUnavailable {
			t.Fatalf("shed status = %d, want %d", recShed.Code, http.StatusServiceUnavailable)
		}
		if got := recShed.Header().Get("Retry-After"); got != "7" {
			t.Fatalf("shed Retry-After = %q, want %q", got, "7")
		}
		if got := gate.ShedCount(); got != 1 {
			t.Fatalf("ShedCount() = %d, want 1", got)
		}

		// Release all blocked handlers; queued request should then execute and succeed.
		close(release)
		wg.Wait()

		if rec1.Code != http.StatusOK || rec2.Code != http.StatusOK || recQueued.Code != http.StatusOK {
			t.Fatalf("unexpected statuses: rec1=%d rec2=%d recQueued=%d", rec1.Code, rec2.Code, recQueued.Code)
		}
		if got := maxObserved.Load(); got > 2 {
			t.Fatalf("max concurrent executions = %d, want <= 2", got)
		}
		if got := gate.InFlight(); got != 0 {
			t.Fatalf("final InFlight() = %d, want 0", got)
		}
	})
}

func TestConcurrencyGate_QueueTimeoutAndClientCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := NewConcurrencyGate(ConcurrencyGateConfig{
			MaxInFlight:   1,
			MaxQueue:      2,
			QueueTimeout:  40 * time.Millisecond,
			RetryAfterSec: 3,
		})

		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32

		handler := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				close(started)
				<-release
			}
			w.WriteHeader(http.StatusOK)
		}))

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow", nil))
		}()
		<-started

		// Client-cancelled queued request should unblock promptly without calling next.
		ctx, cancel := context.WithCancel(context.Background())
		reqCancel := httptest.NewRequest(http.MethodGet, "/cancel", nil).WithContext(ctx)
		recCancel := httptest.NewRecorder()
		cancelDone := make(chan struct{})
		go func() {
			defer close(cancelDone)
			handler.ServeHTTP(recCancel, reqCancel)
		}()

		// Wait until queued, then cancel.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			gate.mu.Lock()
			qLen := len(gate.waiters)
			gate.mu.Unlock()
			if qLen == 1 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		cancel()

		select {
		case <-cancelDone:
		case <-time.After(time.Second):
			t.Fatal("cancelled queued request did not unblock promptly")
		}
		if recCancel.Code != http.StatusServiceUnavailable {
			t.Fatalf("cancelled status = %d, want %d", recCancel.Code, http.StatusServiceUnavailable)
		}

		// Queue timeout sheds with 503 + Retry-After and increments ShedCount.
		recTimeout := httptest.NewRecorder()
		handler.ServeHTTP(recTimeout, httptest.NewRequest(http.MethodGet, "/timeout", nil))
		if recTimeout.Code != http.StatusServiceUnavailable {
			t.Fatalf("timeout status = %d, want %d", recTimeout.Code, http.StatusServiceUnavailable)
		}
		if got := recTimeout.Header().Get("Retry-After"); got != "3" {
			t.Fatalf("timeout Retry-After = %q, want %q", got, "3")
		}
		if got := gate.ShedCount(); got != 1 {
			t.Fatalf("ShedCount() = %d, want 1", got)
		}

		close(release)
		wg.Wait()

		if calls.Load() != 1 {
			t.Fatalf("handler calls = %d, want 1 (neither cancelled nor timed-out request should run)", calls.Load())
		}
		if got := gate.InFlight(); got != 0 {
			t.Fatalf("InFlight() = %d, want 0", got)
		}
	})
}

func TestConcurrencyGate_ConcurrentRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := NewConcurrencyGate(ConcurrencyGateConfig{
			MaxInFlight:   4,
			MaxQueue:      4,
			QueueTimeout:  20 * time.Millisecond,
			RetryAfterSec: 1,
		})

		handler := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(5 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))

		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
			}()
		}
		wg.Wait()

		if got := gate.InFlight(); got != 0 {
			t.Fatalf("InFlight() = %d, want 0", got)
		}
	})
}

func TestMicroCache_AnonymousHitMissAndBypasses(t *testing.T) {
	cache := NewMicroCache(MicroCacheConfig{
		TTL:          time.Minute,
		MaxEntries:   16,
		MaxBodyBytes: 64,
		VaryHeaders:  []string{"Accept-Language"},
	})

	var calls atomic.Int32
	handler := cache.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Render-Count", strconv.Itoa(int(n)))
		_, _ = w.Write([]byte("<h1>page-" + strconv.Itoa(int(n)) + "</h1>"))
	}))

	// 1st anonymous GET -> MISS
	req1 := httptest.NewRequest(http.MethodGet, "/home", nil)
	req1.Header.Set("Accept-Language", "en")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec1.Code)
	}
	if got := rec1.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("1st X-FW-Cache = %q, want MISS", got)
	}
	if rec1.Body.String() != "<h1>page-1</h1>" {
		t.Fatalf("1st body = %q, want <h1>page-1</h1>", rec1.Body.String())
	}

	// 2nd anonymous GET -> HIT
	req2 := httptest.NewRequest(http.MethodGet, "/home", nil)
	req2.Header.Set("Accept-Language", "en")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if got := rec2.Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("2nd X-FW-Cache = %q, want HIT", got)
	}
	if rec2.Body.String() != "<h1>page-1</h1>" {
		t.Fatalf("2nd body = %q, want cached <h1>page-1</h1>", rec2.Body.String())
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// Different Vary header -> MISS and distinct cache entry
	reqFR := httptest.NewRequest(http.MethodGet, "/home", nil)
	reqFR.Header.Set("Accept-Language", "fr")
	recFR := httptest.NewRecorder()
	handler.ServeHTTP(recFR, reqFR)
	if got := recFR.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Fatalf("fr X-FW-Cache = %q, want MISS", got)
	}
	if recFR.Body.String() != "<h1>page-2</h1>" {
		t.Fatalf("fr body = %q, want <h1>page-2</h1>", recFR.Body.String())
	}

	// Cookie bypasses cache even when anonymous entry exists
	reqCookie := httptest.NewRequest(http.MethodGet, "/home", nil)
	reqCookie.Header.Set("Accept-Language", "en")
	reqCookie.Header.Set("Cookie", "session=secret")
	recCookie := httptest.NewRecorder()
	handler.ServeHTTP(recCookie, reqCookie)
	if got := recCookie.Header().Get("X-FW-Cache"); got == "HIT" {
		t.Fatalf("cookie request must bypass cache, got X-FW-Cache=%q", got)
	}
	if recCookie.Body.String() != "<h1>page-3</h1>" {
		t.Fatalf("cookie body = %q, want fresh <h1>page-3</h1>", recCookie.Body.String())
	}

	// Authorization bypasses cache
	reqAuth := httptest.NewRequest(http.MethodGet, "/home", nil)
	reqAuth.Header.Set("Accept-Language", "en")
	reqAuth.Header.Set("Authorization", "Bearer token123")
	recAuth := httptest.NewRecorder()
	handler.ServeHTTP(recAuth, reqAuth)
	if got := recAuth.Header().Get("X-FW-Cache"); got == "HIT" {
		t.Fatalf("authorization request must bypass cache, got X-FW-Cache=%q", got)
	}
	if recAuth.Body.String() != "<h1>page-4</h1>" {
		t.Fatalf("auth body = %q, want fresh <h1>page-4</h1>", recAuth.Body.String())
	}

	// Non-GET/HEAD (POST) bypasses cache
	reqPost := httptest.NewRequest(http.MethodPost, "/home", nil)
	recPost := httptest.NewRecorder()
	handler.ServeHTTP(recPost, reqPost)
	if got := recPost.Header().Get("X-FW-Cache"); got == "HIT" {
		t.Fatalf("POST request must bypass cache")
	}
	if calls.Load() != 5 {
		t.Fatalf("calls = %d, want 5", calls.Load())
	}
}

func TestMicroCache_UncacheableResponses(t *testing.T) {
	tests := []struct {
		name  string
		serve func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "Set-Cookie",
			serve: func(w http.ResponseWriter, r *http.Request) {
				http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc"})
				_, _ = w.Write([]byte("session"))
			},
		},
		{
			name: "Cache-Control no-store",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "public, no-store")
				_, _ = w.Write([]byte("nostore"))
			},
		},
		{
			name: "Cache-Control private",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "Private, max-age=60")
				_, _ = w.Write([]byte("private"))
			},
		},
		{
			name: "non-200 status",
			serve: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("missing"))
			},
		},
		{
			name: "exceeds MaxBodyBytes",
			serve: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(bytes.Repeat([]byte("x"), 65))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cache := NewMicroCache(MicroCacheConfig{
				TTL:          time.Minute,
				MaxEntries:   16,
				MaxBodyBytes: 64,
			})
			var calls atomic.Int32
			h := cache.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				tc.serve(w, r)
			}))

			for i := 0; i < 2; i++ {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
				if got := rec.Header().Get("X-FW-Cache"); got != "MISS" {
					t.Fatalf("attempt %d: X-FW-Cache = %q, want MISS", i+1, got)
				}
			}
			if calls.Load() != 2 {
				t.Fatalf("calls = %d, want 2 (response must not be cached)", calls.Load())
			}
		})
	}
}

func TestMicroCache_TTLExpiryEvictionInvalidateAndClear(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewMicroCache(MicroCacheConfig{
		TTL:          5 * time.Second,
		MaxEntries:   2,
		MaxBodyBytes: 1024,
	})
	cache.now = func() time.Time { return now }

	var calls atomic.Int32
	h := cache.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		_, _ = w.Write([]byte(r.URL.Path + ":" + strconv.Itoa(int(n))))
	}))

	// Populate /a and /b (fills MaxEntries=2).
	recA1 := httptest.NewRecorder()
	h.ServeHTTP(recA1, httptest.NewRequest(http.MethodGet, "/a", nil))
	recB1 := httptest.NewRecorder()
	h.ServeHTTP(recB1, httptest.NewRequest(http.MethodGet, "/b", nil))

	// Populate /c -> should evict oldest (/a).
	recC1 := httptest.NewRecorder()
	h.ServeHTTP(recC1, httptest.NewRequest(http.MethodGet, "/c", nil))

	// /b and /c should HIT; /a should MISS.
	recB2 := httptest.NewRecorder()
	h.ServeHTTP(recB2, httptest.NewRequest(http.MethodGet, "/b", nil))
	if recB2.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("/b should be HIT, got %q", recB2.Header().Get("X-FW-Cache"))
	}

	recC2 := httptest.NewRecorder()
	h.ServeHTTP(recC2, httptest.NewRequest(http.MethodGet, "/c", nil))
	if recC2.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("/c should be HIT, got %q", recC2.Header().Get("X-FW-Cache"))
	}

	// Invalidate /b -> /b should MISS, /c still HIT.
	cache.Invalidate("/b")
	recB3 := httptest.NewRecorder()
	h.ServeHTTP(recB3, httptest.NewRequest(http.MethodGet, "/b", nil))
	if recB3.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("/b after Invalidate should be MISS, got %q", recB3.Header().Get("X-FW-Cache"))
	}
	recC3 := httptest.NewRecorder()
	h.ServeHTTP(recC3, httptest.NewRequest(http.MethodGet, "/c", nil))
	if recC3.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("/c should still be HIT, got %q", recC3.Header().Get("X-FW-Cache"))
	}

	// Advance clock past TTL -> /c expires and becomes MISS.
	now = now.Add(6 * time.Second)
	recC4 := httptest.NewRecorder()
	h.ServeHTTP(recC4, httptest.NewRequest(http.MethodGet, "/c", nil))
	if recC4.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("/c after TTL should be MISS, got %q", recC4.Header().Get("X-FW-Cache"))
	}

	// Clear removes all entries.
	cache.Clear()
	recC5 := httptest.NewRecorder()
	h.ServeHTTP(recC5, httptest.NewRequest(http.MethodGet, "/c", nil))
	if recC5.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("/c after Clear should be MISS, got %q", recC5.Header().Get("X-FW-Cache"))
	}
}

func TestGzipMiddleware_CompressesLargePayloads(t *testing.T) {
	mw := NewGzipMiddleware(128)
	payload := strings.Repeat(`{"hello":"world","framework":"GoWebFrameWerks"}`, 10)

	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write([]byte(payload))
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/data", nil)
	req.Header.Set("Accept-Encoding", "deflate, gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Fatalf("Content-Length should be stripped when compressing, got %q", got)
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("Vary header missing Accept-Encoding: %v", rec.Header().Values("Vary"))
	}

	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip.NewReader failed: %v", err)
	}
	defer gr.Close()
	decoded, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("gzip decode failed: %v", err)
	}
	if string(decoded) != payload {
		t.Fatalf("decoded payload mismatch: got %d bytes, want %d bytes", len(decoded), len(payload))
	}
}

func TestGzipMiddleware_SkipsSmallSSEEncodedAndNoBody(t *testing.T) {
	mw := NewGzipMiddleware(256)

	t.Run("small payload", func(t *testing.T) {
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>tiny</p>"))
		}))
		req := httptest.NewRequest(http.MethodGet, "/tiny", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("Content-Encoding = %q, want empty for small payload", got)
		}
		if rec.Body.String() != "<p>tiny</p>" {
			t.Fatalf("body = %q, want <p>tiny</p>", rec.Body.String())
		}
		if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Fatalf("Vary missing Accept-Encoding")
		}
	})

	t.Run("SSE text/event-stream", func(t *testing.T) {
		ssePayload := strings.Repeat("data: event-payload-line\n\n", 20)
		var flushed bool
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = w.Write([]byte(ssePayload))
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
				flushed = true
			}
		}))
		req := httptest.NewRequest(http.MethodGet, "/events", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("SSE must not be gzip-encoded, got %q", got)
		}
		if !flushed || !rec.Flushed {
			t.Fatalf("SSE Flusher was not preserved (flushed=%v rec.Flushed=%v)", flushed, rec.Flushed)
		}
		if rec.Body.String() != ssePayload {
			t.Fatalf("SSE body altered")
		}
	})

	t.Run("already encoded asset", func(t *testing.T) {
		rawAsset := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, 200)
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "br")
			w.Header().Set("Content-Type", "application/wasm")
			_, _ = w.Write(rawAsset)
		}))
		req := httptest.NewRequest(http.MethodGet, "/app.wasm", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Encoding"); got != "br" {
			t.Fatalf("Content-Encoding = %q, want br", got)
		}
		if !bytes.Equal(rec.Body.Bytes(), rawAsset) {
			t.Fatalf("already-encoded body was modified")
		}
	})

	t.Run("204 304 and HEAD", func(t *testing.T) {
		for _, tc := range []struct {
			method string
			status int
		}{
			{http.MethodGet, http.StatusNoContent},
			{http.MethodGet, http.StatusNotModified},
			{http.MethodHead, http.StatusOK},
		} {
			h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			req := httptest.NewRequest(tc.method, "/check", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.status {
				t.Fatalf("%s status = %d, want %d", tc.method, rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("%s %d should not set Content-Encoding, got %q", tc.method, tc.status, got)
			}
		}
	})

	t.Run("Flusher preserved while compressing", func(t *testing.T) {
		chunk1 := strings.Repeat("A", 300)
		chunk2 := strings.Repeat("B", 300)
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(chunk1))
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(chunk2))
		}))
		req := httptest.NewRequest(http.MethodGet, "/stream-html", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if !rec.Flushed {
			t.Fatalf("expected underlying Flusher to be flushed")
		}
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", got)
		}
		gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gzip.NewReader failed: %v", err)
		}
		defer gr.Close()
		out, err := io.ReadAll(gr)
		if err != nil {
			t.Fatalf("gzip read failed: %v", err)
		}
		if string(out) != chunk1+chunk2 {
			t.Fatalf("decoded flushed gzip mismatch: got len %d, want %d", len(out), len(chunk1)+len(chunk2))
		}
	})
}

func TestHTTPRateLimiter_BurstRefillAndMaxKeys(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	limiter := NewHTTPRateLimiter(HTTPRateLimitConfig{
		RatePerSec: 2,
		Burst:      2,
		MaxKeys:    3,
	})
	limiter.now = func() time.Time { return now }

	h := limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 2 requests from same IP succeed (Burst=2).
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api", nil)
		req.RemoteAddr = "203.0.113.10:12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("req %d status = %d, want 200", i+1, rec.Code)
		}
	}

	// 3rd immediate request -> 429 Too Many Requests + Retry-After.
	req3 := httptest.NewRequest(http.MethodGet, "/api", nil)
	req3.RemoteAddr = "203.0.113.10:54321"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd req status = %d, want 429", rec3.Code)
	}
	retryAfter, err := strconv.Atoi(rec3.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After = %q, want integer >= 1", rec3.Header().Get("Retry-After"))
	}

	// Advance clock by 600ms -> at 2 req/s, 1.2 tokens refill -> request succeeds again.
	now = now.Add(600 * time.Millisecond)
	req4 := httptest.NewRequest(http.MethodGet, "/api", nil)
	req4.RemoteAddr = "203.0.113.10:9999"
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("post-refill req status = %d, want 200", rec4.Code)
	}

	// Bounded MaxKeys eviction: send requests from 10 distinct IPs, Keys() must stay <= 3.
	for i := 1; i <= 10; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api", nil)
		req.RemoteAddr = "198.51.100." + strconv.Itoa(i) + ":4000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("ip %d status = %d, want 200", i, rec.Code)
		}
		if got := limiter.Keys(); got > 3 {
			t.Fatalf("Keys() = %d, exceeds MaxKeys=3", got)
		}
	}
	if got := limiter.Keys(); got != 3 {
		t.Fatalf("final Keys() = %d, want 3", got)
	}
}

func TestHTTPRateLimiter_CustomKeyFuncAndRace(t *testing.T) {
	limiter := NewHTTPRateLimiter(HTTPRateLimitConfig{
		RatePerSec: 100,
		Burst:      5,
		MaxKeys:    8,
		KeyFunc: func(r *http.Request) string {
			return r.Header.Get("X-API-Key")
		},
	})
	h := limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		key := "tenant-" + strconv.Itoa(i%12)
		go func(k string) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-API-Key", k)
			h.ServeHTTP(httptest.NewRecorder(), req)
		}(key)
	}
	wg.Wait()

	if got := limiter.Keys(); got > 8 {
		t.Fatalf("Keys() = %d, exceeds MaxKeys=8", got)
	}
}

func TestHTTPRateLimiter_IPv6Slash64AndTrustedProxy(t *testing.T) {
	// Default KeyFunc groups IPv6 clients by /64 prefix.
	lim := NewHTTPRateLimiter(HTTPRateLimitConfig{RatePerSec: 0.1, Burst: 1})
	h := lim.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req1 := httptest.NewRequest(http.MethodGet, "/page", nil)
	req1.RemoteAddr = "[2001:db8:42:7::1]:1111"
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("ipv6 #1 status = %d, want 200", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/page", nil)
	req2.RemoteAddr = "[2001:db8:42:7:abcd::ef]:2222"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("ipv6 #2 in same /64 status = %d, want 429", rec2.Code)
	}

	// TrustedProxyKeyFunc ignores spoofed XFF from untrusted peers and extracts
	// the rightmost untrusted client IP when behind configured proxy CIDRs.
	proxyLim := NewHTTPRateLimiter(HTTPRateLimitConfig{
		RatePerSec: 0.1,
		Burst:      1,
		KeyFunc:    TrustedProxyKeyFunc("10.0.0.0/8"),
	})
	ph := proxyLim.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Untrusted peer spoofing X-Forwarded-For cannot bypass its own bucket.
	u1 := httptest.NewRequest(http.MethodGet, "/page", nil)
	u1.RemoteAddr = "203.0.113.15:1000"
	u1.Header.Set("X-Forwarded-For", "1.1.1.1")
	recU1 := httptest.NewRecorder()
	ph.ServeHTTP(recU1, u1)
	if recU1.Code != http.StatusOK {
		t.Fatalf("untrusted #1 status = %d, want 200", recU1.Code)
	}

	u2 := httptest.NewRequest(http.MethodGet, "/page", nil)
	u2.RemoteAddr = "203.0.113.15:2000"
	u2.Header.Set("X-Forwarded-For", "2.2.2.2")
	recU2 := httptest.NewRecorder()
	ph.ServeHTTP(recU2, u2)
	if recU2.Code != http.StatusTooManyRequests {
		t.Fatalf("untrusted #2 spoofed XFF status = %d, want 429", recU2.Code)
	}

	// Trusted proxy chain extracts real client IP (not spoofed leftmost entry).
	p1 := httptest.NewRequest(http.MethodGet, "/page", nil)
	p1.RemoteAddr = "10.1.0.5:8080"
	p1.Header.Set("X-Forwarded-For", "8.8.8.8, 198.51.100.33, 10.1.0.2")
	recP1 := httptest.NewRecorder()
	ph.ServeHTTP(recP1, p1)
	if recP1.Code != http.StatusOK {
		t.Fatalf("trusted proxy #1 status = %d, want 200", recP1.Code)
	}

	p2 := httptest.NewRequest(http.MethodGet, "/page", nil)
	p2.RemoteAddr = "10.1.0.6:8080"
	p2.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.33, 10.1.0.3")
	recP2 := httptest.NewRecorder()
	ph.ServeHTTP(recP2, p2)
	if recP2.Code != http.StatusTooManyRequests {
		t.Fatalf("trusted proxy #2 same client status = %d, want 429", recP2.Code)
	}
}
