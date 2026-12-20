//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadinessChecksCacheDrainAndIsolation(t *testing.T) {
	var calls atomic.Int32
	var broken atomic.Bool
	var draining atomic.Bool
	var observed ReadinessSnapshot
	app := New(nil)
	h := app.Handler(WithHealthChecks("/live", "/ready"), WithReadinessChecks(
		ReadinessCheck{Name: "db", Required: true, Check: func(context.Context) error {
			calls.Add(1)
			if broken.Load() {
				return errors.New("private")
			}
			return nil
		}},
		ReadinessCheck{Name: "cache", Check: func(context.Context) error { return errors.New("private") }},
	), WithDraining(draining.Load), WithReadinessObserver(func(s ReadinessSnapshot) { observed = s }))
	probe := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	if got := probe("/ready").Code; got != http.StatusOK {
		t.Fatalf("ready status got %v, want 200", got)
	}
	if calls.Load() != 1 || len(observed.Results) != 2 || observed.Results[1].Ready {
		t.Fatalf("snapshot/calls got %v/%+v", calls.Load(), observed)
	}
	if got := probe("/live").Code; got != http.StatusOK {
		t.Fatalf("live status got %v, want 200", got)
	}
	broken.Store(true)
	// A second handler has independent readiness state, even on the same App.
	h2 := app.Handler(WithHealthChecks("/live", "/ready"), WithReadinessChecks(ReadinessCheck{Name: "db", Required: true, Check: func(context.Context) error { return errors.New("private") }}))
	w := httptest.NewRecorder()
	h2.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if w.Code != http.StatusServiceUnavailable || w.Body.String() != `{"status":"not_ready"}` {
		t.Fatalf("failed readiness got %d %q", w.Code, w.Body.String())
	}
	if got := probe("/ready").Code; got != http.StatusOK {
		t.Fatalf("first handler cache got %v, want 200", got)
	}
	draining.Store(true)
	if got := probe("/ready").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("draining status got %v, want 503", got)
	}
}

func TestReadinessTimeoutCancellationRecoveryAndStaleCache(t *testing.T) {
	state := &readinessState{}
	entered := make(chan struct{}, 1)
	check := ReadinessCheck{Name: "db", Required: true, Check: func(ctx context.Context) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	cfg := handlerConfig{readinessChecks: []ReadinessCheck{check}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	snapshot := state.snapshot(cfg, ctx)
	if len(snapshot.Results) != 1 || snapshot.Results[0].Ready {
		t.Fatalf("canceled check snapshot got %+v, want failed result", snapshot)
	}
	// Expire the cached result and verify an uncooperative check cannot block a probe indefinitely.
	state.mu.Lock()
	state.checked = time.Time{}
	state.mu.Unlock()
	started := time.Now()
	// The first check may still be running after snapshot returns, so the
	// second one signals on its own channel instead of reassigning entered.
	entered2 := make(chan struct{}, 1)
	state.snapshot(handlerConfig{readinessChecks: []ReadinessCheck{{Name: "db", Required: true, Check: func(ctx context.Context) error {
		entered2 <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}}}}, context.Background())
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("timed-out probe took %v, want <= 1s", elapsed)
	}
	select {
	case <-entered2:
	default:
		t.Fatal("timed-out check was not invoked")
	}

	state.mu.Lock()
	state.checked = time.Time{}
	state.mu.Unlock()
	recovered := state.snapshot(handlerConfig{readinessChecks: []ReadinessCheck{{Name: "db", Required: true, Check: func(context.Context) error { return nil }}}}, context.Background())
	if !recovered.Results[0].Ready {
		t.Fatalf("recovery result got %+v, want ready", recovered.Results[0])
	}
}
