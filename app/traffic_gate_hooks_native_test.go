//go:build !js || !wasm

package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// saturatedGate returns a gate with one slot whose holder is parked until the
// returned release function is called. entered is closed once the holder owns
// the slot, so the caller knows the gate is full without sleeping.
func saturatedGate(t *testing.T, cfg ConcurrencyGateConfig, opts ...GateOption) *ConcurrencyGate {
	t.Helper()
	cfg.MaxInFlight = 1
	cfg.MaxQueue = 0
	g := NewConcurrencyGateWith(cfg, opts...)
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	holder := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(enteredCh)
		<-releaseCh
	}))
	done := make(chan struct{})
	go func() {
		holder.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/busy", nil))
		close(done)
	}()
	<-enteredCh
	t.Cleanup(func() {
		close(releaseCh)
		<-done
	})
	return g
}

func TestConcurrencyGateExemptBypassesGate(t *testing.T) {
	g := saturatedGate(t, ConcurrencyGateConfig{}, GateExempt(func(r *http.Request) bool {
		return r.URL.Path == "/readyz" || strings.HasPrefix(r.URL.Path, "/_fw/")
	}))
	ok := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, path := range []string{"/readyz", "/_fw/assets/app.js"} {
		rec := httptest.NewRecorder()
		ok.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("exempt %s status = %d while saturated, want 200", path, rec.Code)
		}
	}
	if n := g.ShedCount(); n != 0 {
		t.Errorf("ShedCount = %d after exempt requests, want 0", n)
	}
	rec := httptest.NewRecorder()
	ok.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/page", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("non-exempt status = %d, want 503", rec.Code)
	}
}

func TestConcurrencyGateDefault503IsNoStore(t *testing.T) {
	g := saturatedGate(t, ConcurrencyGateConfig{RetryAfterSec: 7})
	rec := httptest.NewRecorder()
	g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/page", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Errorf("Retry-After = %q, want 7", got)
	}
}

func TestConcurrencyGateOnShedFuncRunsOutsideLocks(t *testing.T) {
	var gate *ConcurrencyGate
	var calls int
	var pathSeen string
	var inFlightSeen int
	var shedSeen int64
	gate = saturatedGate(t, ConcurrencyGateConfig{}, GateOnShedFunc(func(r *http.Request) {
		calls++
		pathSeen = r.URL.Path
		// InFlight and ShedCount take the gate lock. The hook would deadlock
		// here if acquire were still holding it.
		inFlightSeen = gate.InFlight()
		shedSeen = gate.ShedCount()
	}))
	rec := httptest.NewRecorder()
	gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/page", nil))
	if calls != 1 {
		t.Fatalf("OnShedFunc calls = %d, want 1", calls)
	}
	if pathSeen != "/page" {
		t.Errorf("OnShedFunc saw path %q, want /page", pathSeen)
	}
	if inFlightSeen != 1 {
		t.Errorf("InFlight inside hook = %d, want 1 (only the holder)", inFlightSeen)
	}
	if shedSeen != 1 {
		t.Errorf("ShedCount inside hook = %d, want 1", shedSeen)
	}
}

func TestConcurrencyGateOnShedHandlerReplacesDefault(t *testing.T) {
	var shedCalls int
	busy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shedCalls++
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("<p>busy</p>"))
	})
	g := saturatedGate(t, ConcurrencyGateConfig{}, GateOnShed(busy))
	rec := httptest.NewRecorder()
	g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/page", nil))
	if shedCalls != 1 {
		t.Fatalf("OnShed calls = %d, want 1", shedCalls)
	}
	if body := rec.Body.String(); body != "<p>busy</p>" {
		t.Errorf("body = %q, want the OnShed page", body)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want the OnShed page's type", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store before OnShed runs", got)
	}
}
