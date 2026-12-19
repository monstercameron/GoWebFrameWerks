//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestAfterRunsAfterResponseAndDrainWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := NewAfterRunner(4)
		release := make(chan struct{})
		var started atomic.Bool
		var finished atomic.Bool
		var detachedErr atomic.Value

		handler := runner.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			After(r.Context(), func(ctx context.Context) {
				started.Store(true)
				if err := ctx.Err(); err != nil {
					detachedErr.Store(err)
				}
				<-release
				finished.Store(true)
			})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))

		reqCtx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(reqCtx)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		// Cancel original request context immediately after response completes.
		cancel()

		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("unexpected response: %d %q", rec.Code, rec.Body.String())
		}
		if finished.Load() {
			t.Fatalf("expected slow After task to still be running after response returned")
		}

		// Wait until the background task begins.
		deadline := time.Now().Add(2 * time.Second)
		for !started.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if !started.Load() {
			t.Fatalf("After task never started")
		}
		if err := detachedErr.Load(); err != nil {
			t.Fatalf("After task received cancelled request context: %v", err)
		}

		// Short Drain must time out while task is still blocked.
		shortCtx, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer shortCancel()
		if err := runner.Drain(shortCtx); err == nil {
			t.Fatalf("expected Drain to time out while task is still blocked")
		}

		close(release)
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer drainCancel()
		if err := runner.Drain(drainCtx); err != nil {
			t.Fatalf("Drain failed: %v", err)
		}
		if !finished.Load() {
			t.Fatalf("expected After task to be finished after Drain returned nil")
		}
	})
}

func TestAfterPanicRecovery(t *testing.T) {
	runner := NewAfterRunner(2)
	var recovered atomic.Value
	runner.OnPanic = func(_ context.Context, rec any) {
		recovered.Store(rec)
	}

	handler := runner.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		After(r.Context(), func(_ context.Context) {
			panic("boom")
		})
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodPost, "/event", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := runner.Drain(ctx); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if got := recovered.Load(); got != "boom" {
		t.Fatalf("expected OnPanic to receive %q, got %v", "boom", got)
	}
}

func TestAfterBoundedConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const limit = 2
		const total = 8
		runner := NewAfterRunner(limit)

		var current atomic.Int64
		var maxSeen atomic.Int64

		handler := runner.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for i := 0; i < total; i++ {
				After(r.Context(), func(_ context.Context) {
					cur := current.Add(1)
					for {
						prev := maxSeen.Load()
						if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
							break
						}
					}
					time.Sleep(25 * time.Millisecond)
					current.Add(-1)
				})
			}
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/batch", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := runner.Drain(ctx); err != nil {
			t.Fatalf("Drain failed: %v", err)
		}
		if got := maxSeen.Load(); got > limit {
			t.Fatalf("concurrency limit exceeded: maxSeen=%d limit=%d", got, limit)
		}
	})
}

func TestAfterWithoutMiddlewareFallback(t *testing.T) {
	done := make(chan struct{})
	After(context.Background(), func(_ context.Context) {
		close(done)
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("After fallback without middleware did not execute")
	}
}
