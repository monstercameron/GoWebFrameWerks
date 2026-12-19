//go:build !js || !wasm

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestISRMisHitStaleAndBackgroundRegen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		}

		reg := NewISRRegistry()
		reg.now = clock

		var renders atomic.Int64
		regenDone := make(chan struct{}, 4)

		reg.Static("/blog/{slug}", func(_ context.Context, r *http.Request) (h.Node, error) {
			n := renders.Add(1)
			if n >= 2 {
				regenDone <- struct{}{}
			}
			return h.Article(h.T(fmt.Sprintf("%s-v%d", r.PathValue("slug"), n))), nil
		}, ISRRevalidate(10*time.Second), ISRStaleWhileRevalidate(30*time.Second), ISRTags("blog"))

		handler := reg.Handler()

		// 1. Cold MISS
		rec1 := httptest.NewRecorder()
		handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/blog/hello", nil))
		if rec1.Header().Get("X-FW-Cache") != "MISS" || rec1.Body.String() != "<article>hello-v1</article>" {
			t.Fatalf("expected MISS v1, got cache=%q body=%q", rec1.Header().Get("X-FW-Cache"), rec1.Body.String())
		}

		// 2. Fresh HIT
		advance(5 * time.Second)
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/blog/hello", nil))
		if rec2.Header().Get("X-FW-Cache") != "HIT" || rec2.Body.String() != "<article>hello-v1</article>" {
			t.Fatalf("expected HIT v1, got cache=%q body=%q", rec2.Header().Get("X-FW-Cache"), rec2.Body.String())
		}

		// 3. Stale window -> serves STALE immediately and regenerates in background.
		advance(10 * time.Second)
		rec3 := httptest.NewRecorder()
		handler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/blog/hello", nil))
		if rec3.Header().Get("X-FW-Cache") != "STALE" || rec3.Body.String() != "<article>hello-v1</article>" {
			t.Fatalf("expected STALE v1, got cache=%q body=%q", rec3.Header().Get("X-FW-Cache"), rec3.Body.String())
		}

		select {
		case <-regenDone:
		case <-time.After(2 * time.Second):
			t.Fatalf("background regeneration did not complete")
		}

		// Wait briefly for store after regenDone signal.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			rec4 := httptest.NewRecorder()
			handler.ServeHTTP(rec4, httptest.NewRequest(http.MethodGet, "/blog/hello", nil))
			if rec4.Header().Get("X-FW-Cache") == "HIT" && rec4.Body.String() == "<article>hello-v2</article>" {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("expected fresh HIT v2 after background regen")
	})
}

func TestISRSingleflightDeduplicationOnStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}

		reg := NewISRRegistry()
		reg.now = clock

		var renders atomic.Int64
		gate := make(chan struct{})
		regenStarted := make(chan struct{}, 1)

		reg.Static("/news", func(_ context.Context, _ *http.Request) (h.Node, error) {
			n := renders.Add(1)
			if n > 1 {
				select {
				case regenStarted <- struct{}{}:
				default:
				}
				<-gate
			}
			return h.P(h.T(fmt.Sprintf("v%d", n))), nil
		}, ISRRevalidate(5*time.Second), ISRStaleWhileRevalidate(60*time.Second))

		handler := reg.Handler()

		// Seed v1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news", nil))
		if rec.Header().Get("X-FW-Cache") != "MISS" {
			t.Fatalf("expected MISS, got %q", rec.Header().Get("X-FW-Cache"))
		}

		mu.Lock()
		now = now.Add(10 * time.Second)
		mu.Unlock()

		// Burst 10 concurrent stale requests; only 1 background rebuild may start.
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := httptest.NewRecorder()
				handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/news", nil))
				if r.Header().Get("X-FW-Cache") != "STALE" {
					t.Errorf("expected STALE, got %q", r.Header().Get("X-FW-Cache"))
				}
			}()
		}
		wg.Wait()

		<-regenStarted
		time.Sleep(20 * time.Millisecond)
		close(gate)

		if got := renders.Load(); got != 2 {
			t.Fatalf("expected exactly 2 total renders (1 seed + 1 singleflight regen), got %d", got)
		}
	})
}

func TestISRRevalidateTagPathAndAuthBypass(t *testing.T) {
	reg := NewISRRegistry()
	var renders atomic.Int64

	reg.Static("/pricing", func(_ context.Context, r *http.Request) (h.Node, error) {
		n := renders.Add(1)
		who := r.Header.Get("Authorization")
		if who == "" {
			who = "anon"
		}
		return h.Div(h.T(fmt.Sprintf("%s-%d", who, n))), nil
	}, ISRRevalidate(time.Minute), ISRTags("marketing", "pricing"))

	handler := reg.Handler()

	// Seed anonymous entry
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/pricing", nil))
	if rec1.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("expected MISS, got %q", rec1.Header().Get("X-FW-Cache"))
	}

	// Authorization header must bypass cache (SEC-5 safe default)
	authReq := httptest.NewRequest(http.MethodGet, "/pricing", nil)
	authReq.Header.Set("Authorization", "Bearer tok")
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authReq)
	if authRec.Header().Get("X-FW-Cache") != "BYPASS" {
		t.Fatalf("expected BYPASS with Authorization header, got %q", authRec.Header().Get("X-FW-Cache"))
	}
	if !strings.Contains(authRec.Body.String(), "Bearer tok") {
		t.Fatalf("expected personalized response on bypass, got %q", authRec.Body.String())
	}

	// Cookie header must bypass cache
	cookieReq := httptest.NewRequest(http.MethodGet, "/pricing", nil)
	cookieReq.Header.Set("Cookie", "sid=abc")
	cookieRec := httptest.NewRecorder()
	handler.ServeHTTP(cookieRec, cookieReq)
	if cookieRec.Header().Get("X-FW-Cache") != "BYPASS" {
		t.Fatalf("expected BYPASS with Cookie header, got %q", cookieRec.Header().Get("X-FW-Cache"))
	}

	// RevalidateTag evicts cached entry
	if removed := reg.RevalidateTag("pricing"); removed != 1 {
		t.Fatalf("expected 1 entry evicted by RevalidateTag, got %d", removed)
	}
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/pricing", nil))
	if rec2.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("expected MISS after RevalidateTag, got %q", rec2.Header().Get("X-FW-Cache"))
	}

	// RevalidatePath evicts cached entry
	if !reg.RevalidatePath("/pricing") {
		t.Fatalf("expected RevalidatePath to report removal")
	}
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/pricing", nil))
	if rec3.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("expected MISS after RevalidatePath, got %q", rec3.Header().Get("X-FW-Cache"))
	}
}
