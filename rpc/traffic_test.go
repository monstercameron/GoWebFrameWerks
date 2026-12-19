//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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

func TestRateLimiterTokenBucketAndHeaders(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(RateLimitConfig{
		RatePerSec:    2,
		Burst:         2,
		MaxKeys:       100,
		RetryAfterSec: 3,
	})
	rl.now = func() time.Time { return now }

	if ok, d := rl.Allow("10.0.0.1"); !ok || d != 0 {
		t.Fatalf("first allow: got (%v, %v), want (true, 0)", ok, d)
	}
	if ok, d := rl.Allow("10.0.0.1"); !ok || d != 0 {
		t.Fatalf("second allow: got (%v, %v), want (true, 0)", ok, d)
	}
	if ok, d := rl.Allow("10.0.0.1"); ok || d != 3*time.Second {
		t.Fatalf("third allow: got (%v, %v), want (false, 3s)", ok, d)
	}

	// Advance 500ms -> 1 token refilled at 2 req/s.
	now = now.Add(500 * time.Millisecond)
	if ok, d := rl.Allow("10.0.0.1"); !ok || d != 0 {
		t.Fatalf("post-refill allow: got (%v, %v), want (true, 0)", ok, d)
	}

	// ClientIPKey must use RemoteAddr host and ignore spoofed X-Forwarded-For.
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/test", nil)
	req.RemoteAddr = "203.0.113.5:54321"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ClientIPKey(req); got != "203.0.113.5" {
		t.Fatalf("ClientIPKey: got %q, want %q", got, "203.0.113.5")
	}

	// HTTP Wrap returns 429 + Retry-After + JSON StatusError.
	rlHTTP := NewRateLimiter(RateLimitConfig{
		RatePerSec:    1,
		Burst:         1,
		RetryAfterSec: 5,
	})
	h := rlHTTP.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	rec1 := httptest.NewRecorder()
	r1 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	r1.RemoteAddr = "198.51.100.10:1234"
	h.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first HTTP request: got %d, want 200", rec1.Code)
	}

	rec2 := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	r2.RemoteAddr = "198.51.100.10:5678"
	r2.Header.Set("X-Forwarded-For", "9.9.9.9") // Must not bypass same RemoteAddr IP
	h.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second HTTP request: got %d, want 429", rec2.Code)
	}
	if got := rec2.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After: got %q, want %q", got, "5")
	}
	var se StatusError
	if err := json.Unmarshal(rec2.Body.Bytes(), &se); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if se.Status != http.StatusTooManyRequests {
		t.Fatalf("StatusError.Status: got %d, want 429", se.Status)
	}
}

func TestRateLimiterMaxKeysEvictionAndMiddleware(t *testing.T) {
	rl := NewRateLimiter(RateLimitConfig{
		RatePerSec: 1,
		Burst:      1,
		MaxKeys:    3,
	})

	// Touch k1, k2, k3; then refresh k1 so k2 is stalest; inserting k4 evicts k2.
	rl.Allow("k1")
	rl.Allow("k2")
	rl.Allow("k3")
	rl.Allow("k1") // refreshes k1 in LRU (even though denied)
	rl.Allow("k4")

	if got := rl.Len(); got != 3 {
		t.Fatalf("Len() = %d, want 3 (bounded by MaxKeys)", got)
	}
	// k2 was evicted, so k2 gets a fresh burst token immediately.
	if ok, _ := rl.Allow("k2"); !ok {
		t.Fatal("expected evicted key k2 to receive fresh burst token")
	}
	if got := rl.Len(); got != 3 {
		t.Fatalf("Len() after re-insert = %d, want 3", got)
	}

	// Verify Middleware integration with rpc.Registry + rpc.WithMiddleware.
	reg := NewRegistry()
	q := Query[string, string](reg, "rl.echo")
	Handle(reg, q, func(_ context.Context, in string) (string, error) {
		return in, nil
	})
	mwRL := NewRateLimiter(RateLimitConfig{RatePerSec: 0.1, Burst: 1})
	WithMiddleware(reg, mwRL.Middleware())
	handler := reg.HTTPHandler()

	doReq := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/rl.echo", strings.NewReader(`"hi"`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.0.2.44:1000"
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := doReq(); rec.Code != http.StatusOK {
		t.Fatalf("middleware first call: got %d, want 200", rec.Code)
	}
	if rec := doReq(); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("middleware second call: got %d, want 429", rec.Code)
	}

	// Race test.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				rl.Allow("k" + strconv.Itoa((id+j)%6))
			}
		}(i)
	}
	wg.Wait()
}

func TestConcurrencyLimiterLoadSheddingAndQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 1. Immediate load shedding when MaxQueue == 0.
		lim := NewConcurrencyLimiter(ConcurrencyConfig{
			MaxInFlight:   2,
			MaxQueue:      0,
			RetryAfterSec: 4,
		})
		rel1, err := lim.Acquire(context.Background())
		if err != nil {
			t.Fatalf("acquire 1: %v", err)
		}
		rel2, err := lim.Acquire(context.Background())
		if err != nil {
			t.Fatalf("acquire 2: %v", err)
		}
		if got := lim.InFlight(); got != 2 {
			t.Fatalf("InFlight: got %d, want 2", got)
		}

		if _, err := lim.Acquire(context.Background()); err == nil {
			t.Fatal("acquire 3: expected 503 overload error")
		} else {
			var se *StatusError
			if !errors.As(err, &se) || se.Status != http.StatusServiceUnavailable {
				t.Fatalf("acquire 3 err: got %v, want StatusError 503", err)
			}
		}

		// HTTP Wrap returns 503 + Retry-After.
		h := lim.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("Wrap overloaded status: got %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "4" {
			t.Fatalf("Wrap Retry-After: got %q, want %q", got, "4")
		}

		// Double release must be idempotent.
		rel1()
		rel1()
		if got := lim.InFlight(); got != 1 {
			t.Fatalf("InFlight after double release: got %d, want 1", got)
		}
		rel2()
		if got := lim.InFlight(); got != 0 {
			t.Fatalf("InFlight after all released: got %d, want 0", got)
		}

		// 2. Bounded queue wait + timeout.
		qLim := NewConcurrencyLimiter(ConcurrencyConfig{
			MaxInFlight:   1,
			MaxQueue:      1,
			QueueTimeout:  80 * time.Millisecond,
			RetryAfterSec: 2,
		})
		hold, err := qLim.Acquire(context.Background())
		if err != nil {
			t.Fatalf("hold acquire: %v", err)
		}

		// Start one waiter that will wait in queue until hold releases.
		waitDone := make(chan error, 1)
		go func() {
			rel, err := qLim.Acquire(context.Background())
			if err == nil {
				rel()
			}
			waitDone <- err
		}()

		// Give goroutine a brief moment to occupy the 1 queue slot, then release.
		time.Sleep(15 * time.Millisecond)
		hold()
		if err := <-waitDone; err != nil {
			t.Fatalf("queued waiter should have succeeded after release, got %v", err)
		}

		// Now test QueueTimeout expiration.
		hold2, err := qLim.Acquire(context.Background())
		if err != nil {
			t.Fatalf("hold2 acquire: %v", err)
		}
		defer hold2()

		start := time.Now()
		_, err = qLim.Acquire(context.Background())
		elapsed := time.Since(start)
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusServiceUnavailable {
			t.Fatalf("queue timeout err: got %v, want 503 StatusError", err)
		}
		if elapsed < 50*time.Millisecond {
			t.Fatalf("queue timeout returned too early: %v", elapsed)
		}

		// 3. Middleware integration.
		reg := NewRegistry()
		// Buffered: the handler signals with a non-blocking send, which would be
		// dropped (and the test would wait forever) if it ran before the receive.
		started := make(chan struct{}, 1)
		unblock := make(chan struct{})
		q := Query[string, string](reg, "ls.work")
		Handle(reg, q, func(_ context.Context, in string) (string, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-unblock
			return in, nil
		})
		mwLim := NewConcurrencyLimiter(ConcurrencyConfig{MaxInFlight: 1, MaxQueue: 0})
		WithMiddleware(reg, mwLim.Middleware())
		handler := reg.HTTPHandler()

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ls.work", strings.NewReader(`"a"`))
			r.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(httptest.NewRecorder(), r)
		}()
		<-started

		rec503 := httptest.NewRecorder()
		r2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/ls.work", strings.NewReader(`"b"`))
		r2.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec503, r2)
		if rec503.Code != http.StatusServiceUnavailable {
			t.Fatalf("middleware overloaded status: got %d, want 503", rec503.Code)
		}
		close(unblock)
		wg.Wait()
	})
}

func TestCircuitBreakerTransitions(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(BreakerConfig{
		FailureThreshold: 3,
		ResetTimeout:     10 * time.Second,
		HalfOpenMax:      2,
	})
	cb.now = func() time.Time { return now }

	if cb.State() != BreakerClosed {
		t.Fatalf("initial state: got %v, want closed", cb.State())
	}
	if ErrCircuitOpen == nil {
		t.Fatal("ErrCircuitOpen must be non-nil")
	}

	// 2 failures -> still closed; 1 success resets consecutive failures.
	cb.RecordFailure()
	cb.RecordFailure()
	if cb.State() != BreakerClosed {
		t.Fatalf("after 2 failures: got %v, want closed", cb.State())
	}
	cb.RecordSuccess()

	// 3 consecutive failures -> trips open.
	cb.RecordFailure()
	cb.RecordFailure()
	cb.RecordFailure()
	if cb.State() != BreakerOpen {
		t.Fatalf("after 3 failures: got %v, want open", cb.State())
	}
	if cb.Allow() {
		t.Fatal("expected Allow() == false while open")
	}

	// Advance past ResetTimeout -> half-open, permits up to HalfOpenMax (2) probes.
	now = now.Add(10 * time.Second)
	if cb.State() != BreakerHalfOpen {
		t.Fatalf("after ResetTimeout: got %v, want half-open", cb.State())
	}
	if !cb.Allow() {
		t.Fatal("half-open probe 1 should be allowed")
	}
	if !cb.Allow() {
		t.Fatal("half-open probe 2 should be allowed")
	}
	if cb.Allow() {
		t.Fatal("half-open probe 3 should be denied (HalfOpenMax=2)")
	}

	// Failure in half-open immediately re-opens breaker.
	cb.RecordFailure()
	if cb.State() != BreakerOpen {
		t.Fatalf("after half-open failure: got %v, want open", cb.State())
	}
	if cb.Allow() {
		t.Fatal("should be denied immediately after re-opening")
	}

	// Advance past ResetTimeout again and succeed HalfOpenMax times -> closes.
	now = now.Add(10 * time.Second)
	if !cb.Allow() {
		t.Fatal("probe 1 after reopen should be allowed")
	}
	cb.RecordSuccess()
	if cb.State() != BreakerHalfOpen {
		t.Fatalf("after 1/2 half-open successes: got %v, want half-open", cb.State())
	}
	if !cb.Allow() {
		t.Fatal("probe 2 after reopen should be allowed")
	}
	cb.RecordSuccess()
	if cb.State() != BreakerClosed {
		t.Fatalf("after 2/2 half-open successes: got %v, want closed", cb.State())
	}
}

func TestRetryBudgetStormPrevention(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	rb := NewRetryBudget(BudgetConfig{
		Window:           time.Second,
		MinRetriesPerSec: 0,
		RetryRatio:       0.2,
	})
	rb.now = func() time.Time { return now }

	// 10 normal requests -> budget allows 2 retries (20%).
	for i := 0; i < 10; i++ {
		rb.RecordRequest()
	}
	if !rb.AllowRetry() {
		t.Fatal("retry 1 should be allowed")
	}
	if !rb.AllowRetry() {
		t.Fatal("retry 2 should be allowed")
	}
	if rb.AllowRetry() {
		t.Fatal("retry 3 should be denied to prevent retry storm")
	}

	// Advance past full window -> old retries expire; test MinRetriesPerSec floor.
	rbFloor := NewRetryBudget(BudgetConfig{
		Window:           time.Second,
		MinRetriesPerSec: 2,
		RetryRatio:       0.1,
	})
	rbFloor.now = func() time.Time { return now }
	if !rbFloor.AllowRetry() || !rbFloor.AllowRetry() {
		t.Fatal("expected MinRetriesPerSec floor to allow 2 retries with 0 requests")
	}
	if rbFloor.AllowRetry() {
		t.Fatal("3rd retry should exceed MinRetriesPerSec floor")
	}
	now = now.Add(2 * time.Second)
	if !rbFloor.AllowRetry() {
		t.Fatal("retry after window expiry should be allowed again")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		val    string
		want   time.Duration
		wantOK bool
	}{
		{"delta zero", "0", 0, true},
		{"delta seconds", "120", 120 * time.Second, true},
		{"delta with spaces", " 42 ", 42 * time.Second, true},
		{"delta negative", "-5", 0, false},
		{"http date future", "Fri, 18 Dec 2026 12:01:30 GMT", 90 * time.Second, true},
		{"http date past clamped", "Fri, 18 Dec 2026 11:59:00 GMT", 0, true},
		{"rfc850 date", "Friday, 18-Dec-26 12:00:15 GMT", 15 * time.Second, true},
		{"ansic date", "Fri Dec 18 12:00:10 2026", 10 * time.Second, true},
		{"empty", "", 0, false},
		{"garbage", "not-a-date", 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseRetryAfter(tc.val, now)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ParseRetryAfter(%q) = (%v, %v), want (%v, %v)", tc.val, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestTraceContextAndDeadlinePropagation(t *testing.T) {
	root := NewTraceContext()
	if !root.Valid() || !root.Sampled {
		t.Fatalf("NewTraceContext invalid: %+v", root)
	}
	formatted := FormatTraceparent(root)
	parsed, ok := ParseTraceparent(formatted)
	if !ok {
		t.Fatalf("ParseTraceparent(%q) failed", formatted)
	}
	if parsed.TraceID != root.TraceID || parsed.SpanID != root.SpanID || parsed.Sampled != root.Sampled {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", parsed, root)
	}

	child := root.ChildSpan()
	if child.TraceID != root.TraceID || child.SpanID == root.SpanID {
		t.Fatalf("ChildSpan invalid: root=%+v child=%+v", root, child)
	}

	// Reject malformed / invalid W3C traceparent headers.
	badHeaders := []string{
		"",
		"ff-" + root.TraceID + "-" + root.SpanID + "-01",
		"00-00000000000000000000000000000000-" + root.SpanID + "-01",
		"00-" + root.TraceID + "-0000000000000000-01",
		"00-" + strings.ToUpper(root.TraceID) + "-" + root.SpanID + "-01",
		"00-short-span-01",
	}
	for _, h := range badHeaders {
		if _, ok := ParseTraceparent(h); ok {
			t.Fatalf("ParseTraceparent(%q) unexpectedly succeeded", h)
		}
	}

	// WrapTraceHTTP parses incoming traceparent, starts child span, sets response header.
	var observed TraceContext
	traceHandler := WrapTraceHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		observed, ok = TraceFromContext(r.Context())
		if !ok {
			t.Error("TraceFromContext missing in wrapped handler")
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(TraceparentHeader, formatted)
	req.Header.Set(TracestateHeader, "vendor=abc")
	rec := httptest.NewRecorder()
	traceHandler.ServeHTTP(rec, req)

	if observed.TraceID != root.TraceID || observed.SpanID == root.SpanID || observed.TraceState != "vendor=abc" {
		t.Fatalf("WrapTraceHTTP observed invalid child span: %+v", observed)
	}
	respTP := rec.Header().Get(TraceparentHeader)
	if respTP != FormatTraceparent(observed) {
		t.Fatalf("response traceparent: got %q, want %q", respTP, FormatTraceparent(observed))
	}

	// TraceMiddleware + DeadlineMiddleware on rpc.Registry.
	reg := NewRegistry()
	q := Query[string, string](reg, "obs.check")
	var mwTrace TraceContext
	var mwRem time.Duration
	Handle(reg, q, func(ctx context.Context, in string) (string, error) {
		mwTrace, _ = TraceFromContext(ctx)
		mwRem, _ = DeadlineRemaining(ctx)
		return in, nil
	})
	WithMiddleware(reg, TraceMiddleware(), DeadlineMiddleware(500*time.Millisecond))
	h := reg.HTTPHandler()

	// Client sends 150ms deadline (< 500ms server max) -> clamped to ~150ms.
	r1 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/obs.check", strings.NewReader(`"ok"`))
	r1.Header.Set("Content-Type", "application/json")
	r1.Header.Set(TraceparentHeader, formatted)
	r1.Header.Set(DeadlineHeader, "150")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("obs.check status: got %d, want 200", rec1.Code)
	}
	if mwTrace.TraceID != root.TraceID || mwTrace.SpanID == root.SpanID {
		t.Fatalf("TraceMiddleware span invalid: %+v", mwTrace)
	}
	if got := rec1.Header().Get(TraceparentHeader); got != FormatTraceparent(mwTrace) {
		t.Fatalf("TraceMiddleware response header: got %q, want %q", got, FormatTraceparent(mwTrace))
	}
	if mwRem <= 0 || mwRem > 160*time.Millisecond {
		t.Fatalf("DeadlineMiddleware remaining = %v, want (0, 160ms]", mwRem)
	}

	// Client sends 5000ms (> 500ms server max) -> clamped to <= 500ms.
	r2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/obs.check", strings.NewReader(`"ok"`))
	r2.Header.Set("Content-Type", "application/json")
	r2.Header.Set(DeadlineHeader, "5000")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, r2)
	if mwRem <= 0 || mwRem > 510*time.Millisecond {
		t.Fatalf("DeadlineMiddleware maxTimeout clamp = %v, want <= 510ms", mwRem)
	}

	// WrapDeadlineHTTP returns 504 immediately on 0ms deadline.
	dlHTTP := WrapDeadlineHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not execute when deadline is 0")
	}), time.Second)
	rExp := httptest.NewRequest(http.MethodGet, "/", nil)
	rExp.Header.Set(DeadlineHeader, "0")
	recExp := httptest.NewRecorder()
	dlHTTP.ServeHTTP(recExp, rExp)
	if recExp.Code != http.StatusGatewayTimeout {
		t.Fatalf("expired deadline HTTP status: got %d, want 504", recExp.Code)
	}
}

func TestMetricsRegistryAndPrometheusExposition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		metrics := NewMetricsRegistry()

		okProc := Query[string, string](reg, "metrics.ok")
		failProc := Query[string, string](reg, "metrics.fail")
		Handle(reg, okProc, func(_ context.Context, in string) (string, error) {
			time.Sleep(2 * time.Millisecond)
			return in, nil
		})
		Handle(reg, failProc, func(_ context.Context, _ string) (string, error) {
			return "", Error(http.StatusBadRequest, "bad_input", "nope")
		})

		WithMiddleware(reg, metrics.Middleware())
		h := reg.HTTPHandler()

		// Run concurrent calls to exercise race-freedom.
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := httptest.NewRequest(http.MethodPost, "/_fw/rpc/metrics.ok", strings.NewReader(`"x"`))
				r.Header.Set("Content-Type", "application/json")
				h.ServeHTTP(httptest.NewRecorder(), r)
			}()
		}
		wg.Wait()

		rFail := httptest.NewRequest(http.MethodPost, "/_fw/rpc/metrics.fail", strings.NewReader(`"x"`))
		rFail.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(httptest.NewRecorder(), rFail)

		snap := metrics.Snapshot()
		if len(snap) != 2 {
			t.Fatalf("Snapshot len = %d, want 2", len(snap))
		}
		if snap[0].Procedure != "metrics.fail" || snap[0].Requests != 1 || snap[0].Errors != 1 || snap[0].InFlight != 0 {
			t.Fatalf("metrics.fail snapshot unexpected: %+v", snap[0])
		}
		if snap[1].Procedure != "metrics.ok" || snap[1].Requests != 4 || snap[1].Errors != 0 || snap[1].InFlight != 0 || snap[1].TotalDurationMs <= 0 || snap[1].MaxDurationMs <= 0 {
			t.Fatalf("metrics.ok snapshot unexpected: %+v", snap[1])
		}

		promRec := httptest.NewRecorder()
		metrics.PrometheusHandler().ServeHTTP(promRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if promRec.Code != http.StatusOK {
			t.Fatalf("PrometheusHandler status = %d, want 200", promRec.Code)
		}
		if ct := promRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain; version=0.0.4") {
			t.Fatalf("PrometheusHandler Content-Type = %q", ct)
		}
		body := promRec.Body.String()
		for _, want := range []string{
			"# TYPE rpc_requests_total counter",
			`rpc_requests_total{procedure="metrics.ok"} 4`,
			`rpc_errors_total{procedure="metrics.fail"} 1`,
			`rpc_in_flight{procedure="metrics.ok"} 0`,
			`rpc_duration_ms_total{procedure="metrics.ok"}`,
			`rpc_duration_ms_max{procedure="metrics.ok"}`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("Prometheus output missing %q:\n%s", want, body)
			}
		}
	})
}

func TestBatchHandlerAndServerCache(t *testing.T) {
	reg := NewRegistry()
	var addCalls atomic.Int64

	type pair struct {
		A int `json:"a"`
		B int `json:"b"`
	}
	addQ := Query[pair, int](reg, "math.add")
	authQ := Query[struct{}, string](reg, "auth.whoami")
	failQ := Query[struct{}, string](reg, "fail.err")

	Handle(reg, addQ, func(_ context.Context, p pair) (int, error) {
		addCalls.Add(1)
		return p.A + p.B, nil
	})
	Handle(reg, authQ, func(ctx context.Context, _ struct{}) (string, error) {
		_ = SetCookie(ctx, &http.Cookie{Name: "batch_sess", Value: "ok"})
		return "alice", nil
	})
	Handle(reg, failQ, func(_ context.Context, _ struct{}) (string, error) {
		return "", Error(http.StatusUnauthorized, "unauthorized", "login required")
	})

	// Middleware that checks cookie propagation inside batch sub-requests.
	var seenCookies atomic.Int64
	WithMiddleware(reg, func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if call != nil && call.Headers != nil && strings.Contains(call.Headers.Get("Cookie"), "token=secret") {
				seenCookies.Add(1)
			}
			return next(ctx, call, in)
		}
	})

	// ServerCache with controllable clock.
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := NewServerCache(ServerCacheConfig{
		TTL:        5 * time.Second,
		MaxEntries: 2,
	})
	cache.now = func() time.Time { return now }
	WithMiddleware(reg, cache.Middleware())

	batch := BatchHandler(reg, BatchOptions{MaxBatchSize: 3})

	// 1. Unauthenticated batch execution of 3 requests (including cached repeat & error item).
	payload := []BatchRequest{
		{ID: "1", Procedure: "math.add", Input: json.RawMessage(`{"a":2,"b":3}`)},
		{ID: "2", Procedure: "math.add", Input: json.RawMessage(`{"a":2,"b":3}`)}, // cache hit!
		{ID: "3", Procedure: "fail.err", Input: json.RawMessage(`{}`)},
	}
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	batch.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("batch status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resps []BatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resps); err != nil {
		t.Fatalf("unmarshal batch responses: %v", err)
	}
	if len(resps) != 3 {
		t.Fatalf("responses len = %d, want 3", len(resps))
	}
	if resps[0].ID != "1" || resps[0].Status != 200 || string(resps[0].Body) != "5" {
		t.Fatalf("resp[0] unexpected: %+v", resps[0])
	}
	if resps[1].ID != "2" || resps[1].Status != 200 || string(resps[1].Body) != "5" {
		t.Fatalf("resp[1] unexpected: %+v", resps[1])
	}
	if resps[2].ID != "3" || resps[2].Status != 401 || !strings.Contains(resps[2].Error, "login required") {
		t.Fatalf("resp[2] unexpected: %+v", resps[2])
	}
	if addCalls.Load() != 1 {
		t.Fatalf("math.add executed %d times, want 1 (2nd call should hit ServerCache)", addCalls.Load())
	}

	// 1b. Cookie header propagates to all sub-requests and bypasses ServerCache by default.
	cookieReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", bytes.NewReader(raw))
	cookieReq.Header.Set("Content-Type", "application/json")
	cookieReq.Header.Set("Cookie", "token=secret")
	cookieRec := httptest.NewRecorder()
	batch.ServeHTTP(cookieRec, cookieReq)
	if cookieRec.Code != http.StatusOK {
		t.Fatalf("cookie batch status = %d, body = %s", cookieRec.Code, cookieRec.Body.String())
	}
	if seenCookies.Load() != 3 {
		t.Fatalf("middleware saw Cookie header %d times, want 3", seenCookies.Load())
	}
	if addCalls.Load() != 3 {
		t.Fatalf("math.add executed %d times, want 3 (authenticated batch must bypass ServerCache)", addCalls.Load())
	}

	// 2. Set-Cookie propagation through BatchHandler.
	authPayload, _ := json.Marshal([]BatchRequest{{ID: "a1", Procedure: "auth.whoami", Input: json.RawMessage(`{}`)}})
	authReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", bytes.NewReader(authPayload))
	authReq.Header.Set("Content-Type", "application/json")
	authReq.Host = "localhost:8080"
	authRec := httptest.NewRecorder()
	batch.ServeHTTP(authRec, authReq)
	if !strings.Contains(authRec.Header().Get("Set-Cookie"), "batch_sess=ok") {
		t.Fatalf("expected Set-Cookie to propagate, got %q", authRec.Header().Get("Set-Cookie"))
	}

	// 3. MaxBatchSize enforcement (>3 rejected with 400).
	overPayload, _ := json.Marshal([]BatchRequest{
		{ID: "1", Procedure: "math.add", Input: json.RawMessage(`{"a":1,"b":1}`)},
		{ID: "2", Procedure: "math.add", Input: json.RawMessage(`{"a":1,"b":2}`)},
		{ID: "3", Procedure: "math.add", Input: json.RawMessage(`{"a":1,"b":3}`)},
		{ID: "4", Procedure: "math.add", Input: json.RawMessage(`{"a":1,"b":4}`)},
	})
	overReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", bytes.NewReader(overPayload))
	overReq.Header.Set("Content-Type", "application/json")
	overRec := httptest.NewRecorder()
	batch.ServeHTTP(overRec, overReq)
	if overRec.Code != http.StatusBadRequest {
		t.Fatalf("over MaxBatchSize status = %d, want 400", overRec.Code)
	}

	// 4. CSRF protection on BatchHandler (cross-site POST blocked with 403).
	csrfReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/batch", strings.NewReader(`[]`))
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfRec := httptest.NewRecorder()
	batch.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("cross-site batch status = %d, want 403", csrfRec.Code)
	}

	// 5. ServerCache TTL expiry, Invalidate, and Clear.
	h := reg.HTTPHandler()
	invokeAdd := func(a, b int) int {
		body := `{"a":` + strconv.Itoa(a) + `,"b":` + strconv.Itoa(b) + `}`
		r := httptest.NewRequest(http.MethodPost, "/_fw/rpc/math.add", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		rawBytes, _ := io.ReadAll(rec.Body)
		var out int
		_ = json.Unmarshal(rawBytes, &out)
		return out
	}

	// Invalidate cached key for {"a":2,"b":3} -> forces recomputation.
	cache.Invalidate(`math.add:{"a":2,"b":3}`)
	if got := invokeAdd(2, 3); got != 5 {
		t.Fatalf("invokeAdd after Invalidate = %d, want 5", got)
	}
	if addCalls.Load() != 4 {
		t.Fatalf("addCalls after Invalidate = %d, want 4", addCalls.Load())
	}

	// Advance past TTL -> forces recomputation.
	now = now.Add(6 * time.Second)
	if got := invokeAdd(2, 3); got != 5 {
		t.Fatalf("invokeAdd after TTL = %d, want 5", got)
	}
	if addCalls.Load() != 5 {
		t.Fatalf("addCalls after TTL = %d, want 5", addCalls.Load())
	}

	// Clear removes all entries.
	cache.Clear()
	if cache.Len() != 0 {
		t.Fatalf("cache.Len() after Clear = %d, want 0", cache.Len())
	}
	if got := invokeAdd(2, 3); got != 5 {
		t.Fatalf("invokeAdd after Clear = %d, want 5", got)
	}
	if addCalls.Load() != 6 {
		t.Fatalf("addCalls after Clear = %d, want 6", addCalls.Load())
	}
}

func TestServerCacheDoesNotLeakAuthenticatedData(t *testing.T) {
	type userCtxKey struct{}

	authMiddleware := func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			user := "anon"
			if call != nil && call.Headers != nil {
				if c := call.Headers.Get("Cookie"); strings.HasPrefix(c, "session=") {
					user = strings.TrimPrefix(c, "session=")
				} else if a := call.Headers.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
					user = strings.TrimPrefix(a, "Bearer ")
				}
			}
			return next(context.WithValue(ctx, userCtxKey{}, user), call, in)
		}
	}

	callProfile := func(t *testing.T, h http.Handler, cookie, authz string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/profile.secret", strings.NewReader(`"me"`))
		req.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var out string
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return out
	}

	t.Run("default_config_bypasses_cookie_and_authorization", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "profile.secret")
		var calls atomic.Int64
		Handle(reg, q, func(ctx context.Context, in string) (string, error) {
			calls.Add(1)
			u, _ := ctx.Value(userCtxKey{}).(string)
			return "secret:" + u + ":" + in, nil
		})
		cache := NewServerCache(ServerCacheConfig{TTL: time.Minute})
		WithMiddleware(reg, authMiddleware, cache.Middleware())
		h := reg.HTTPHandler()

		// Alice calls with Cookie -> must NOT be stored for Bob or anon.
		if got := callProfile(t, h, "session=alice", ""); got != "secret:alice:me" {
			t.Fatalf("alice cookie = %q, want secret:alice:me", got)
		}
		if cache.Len() != 0 {
			t.Fatalf("cache.Len() after alice cookie = %d, want 0", cache.Len())
		}

		// Bob calls with different Cookie -> must receive Bob's data, never Alice's.
		if got := callProfile(t, h, "session=bob", ""); got != "secret:bob:me" {
			t.Fatalf("bob cookie = %q, want secret:bob:me", got)
		}

		// Alice calls with Authorization -> must NOT leak to Bob or anon.
		if got := callProfile(t, h, "", "Bearer alice-token"); got != "secret:alice-token:me" {
			t.Fatalf("alice authz = %q, want secret:alice-token:me", got)
		}
		if got := callProfile(t, h, "", "Bearer bob-token"); got != "secret:bob-token:me" {
			t.Fatalf("bob authz = %q, want secret:bob-token:me", got)
		}

		// Anonymous caller -> must NOT receive Alice's or Bob's data, and IS cached for anon.
		if got := callProfile(t, h, "", ""); got != "secret:anon:me" {
			t.Fatalf("anon 1 = %q, want secret:anon:me", got)
		}
		if got := callProfile(t, h, "", ""); got != "secret:anon:me" {
			t.Fatalf("anon 2 = %q, want secret:anon:me", got)
		}
		if calls.Load() != 5 {
			t.Fatalf("calls = %d, want 5 (4 auth misses + 1 anon miss + 1 anon hit)", calls.Load())
		}

		// Once anon is cached, authenticated Alice MUST still bypass cache (not receive anon's cached data).
		if got := callProfile(t, h, "session=alice", ""); got != "secret:alice:me" {
			t.Fatalf("alice after anon cached = %q, want secret:alice:me", got)
		}
		if calls.Load() != 6 {
			t.Fatalf("calls after alice post-anon = %d, want 6", calls.Load())
		}
	})

	t.Run("allow_authenticated_without_custom_key_still_bypasses", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "profile.secret")
		Handle(reg, q, func(ctx context.Context, in string) (string, error) {
			u, _ := ctx.Value(userCtxKey{}).(string)
			return "secret:" + u, nil
		})
		cache := NewServerCache(ServerCacheConfig{
			TTL:                time.Minute,
			AllowAuthenticated: true,
		})
		WithMiddleware(reg, authMiddleware, cache.Middleware())
		h := reg.HTTPHandler()

		if got := callProfile(t, h, "session=alice", ""); got != "secret:alice" {
			t.Fatalf("alice = %q", got)
		}
		if got := callProfile(t, h, "session=bob", ""); got != "secret:bob" {
			t.Fatalf("bob = %q (leaked alice!)", got)
		}
	})

	t.Run("custom_key_without_allow_authenticated_bypasses", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "profile.secret")
		Handle(reg, q, func(ctx context.Context, in string) (string, error) {
			u, _ := ctx.Value(userCtxKey{}).(string)
			return "secret:" + u, nil
		})
		cache := NewServerCache(ServerCacheConfig{
			TTL: time.Minute,
			KeyFunc: func(_ context.Context, proc string, _ any) (string, bool) {
				// Unsafe key omitting user ID — must still bypass authenticated requests without AllowAuthenticated!
				return proc, true
			},
		})
		WithMiddleware(reg, authMiddleware, cache.Middleware())
		h := reg.HTTPHandler()

		if got := callProfile(t, h, "session=alice", ""); got != "secret:alice" {
			t.Fatalf("alice = %q", got)
		}
		if got := callProfile(t, h, "session=bob", ""); got != "secret:bob" {
			t.Fatalf("bob = %q (leaked alice!)", got)
		}
	})

	t.Run("user_scoped_custom_key_with_allow_authenticated_caches_per_user", func(t *testing.T) {
		reg := NewRegistry()
		q := Query[string, string](reg, "profile.secret")
		var calls atomic.Int64
		Handle(reg, q, func(ctx context.Context, in string) (string, error) {
			n := calls.Add(1)
			u, _ := ctx.Value(userCtxKey{}).(string)
			return "secret:" + u + "#" + strconv.FormatInt(n, 10), nil
		})
		cache := NewServerCache(ServerCacheConfig{
			TTL:                time.Minute,
			AllowAuthenticated: true,
			KeyFunc: func(ctx context.Context, proc string, in any) (string, bool) {
				u, _ := ctx.Value(userCtxKey{}).(string)
				if u == "" {
					return "", false
				}
				return proc + ":" + u + ":" + in.(string), true
			},
		})
		WithMiddleware(reg, authMiddleware, cache.Middleware())
		h := reg.HTTPHandler()

		alice1 := callProfile(t, h, "session=alice", "")
		alice2 := callProfile(t, h, "session=alice", "")
		bob1 := callProfile(t, h, "session=bob", "")
		bob2 := callProfile(t, h, "session=bob", "")

		if alice1 != "secret:alice#1" || alice2 != alice1 {
			t.Fatalf("alice caching failed: 1=%q 2=%q", alice1, alice2)
		}
		if bob1 != "secret:bob#2" || bob2 != bob1 {
			t.Fatalf("bob caching failed: 1=%q 2=%q", bob1, bob2)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d, want 2 (1 per user)", calls.Load())
		}
	})
}

func TestRateLimiterIPv6Slash64AndTrustedProxy(t *testing.T) {
	// Two distinct addresses in the same IPv6 /64 share one bucket.
	rl := NewRateLimiter(RateLimitConfig{RatePerSec: 0.1, Burst: 1})
	h := rl.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	r1 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	r1.RemoteAddr = "[2001:db8:cafe:1::1]:1111"
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("ipv6 #1 status = %d, want 200", rec1.Code)
	}

	r2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	r2.RemoteAddr = "[2001:db8:cafe:1::9999]:2222"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("ipv6 #2 in same /64 status = %d, want 429", rec2.Code)
	}

	// TrustedProxyKeyFunc trusts XFF only from configured proxy CIDRs.
	proxyRL := NewRateLimiter(RateLimitConfig{
		RatePerSec: 0.1,
		Burst:      1,
		KeyFunc:    TrustedProxyKeyFunc("10.0.0.0/8"),
	})
	ph := proxyRL.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Spoofed XFF from untrusted peer is ignored.
	spoof1 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	spoof1.RemoteAddr = "198.51.100.20:1000"
	spoof1.Header.Set("X-Forwarded-For", "1.1.1.1")
	recS1 := httptest.NewRecorder()
	ph.ServeHTTP(recS1, spoof1)
	if recS1.Code != http.StatusOK {
		t.Fatalf("spoof1 status = %d, want 200", recS1.Code)
	}

	spoof2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	spoof2.RemoteAddr = "198.51.100.20:2000"
	spoof2.Header.Set("X-Forwarded-For", "2.2.2.2")
	recS2 := httptest.NewRecorder()
	ph.ServeHTTP(recS2, spoof2)
	if recS2.Code != http.StatusTooManyRequests {
		t.Fatalf("spoof2 status = %d, want 429 (spoofed XFF must not bypass)", recS2.Code)
	}

	// Real XFF chain via trusted proxy uses rightmost untrusted client, ignoring spoofed leftmost.
	prox1 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	prox1.RemoteAddr = "10.0.0.5:3000"
	prox1.Header.Set("X-Forwarded-For", "5.5.5.5, 203.0.113.88, 10.0.0.2")
	recP1 := httptest.NewRecorder()
	ph.ServeHTTP(recP1, prox1)
	if recP1.Code != http.StatusOK {
		t.Fatalf("prox1 status = %d, want 200", recP1.Code)
	}

	prox2 := httptest.NewRequest(http.MethodPost, "/_fw/rpc/x", nil)
	prox2.RemoteAddr = "10.0.0.6:4000"
	prox2.Header.Set("X-Forwarded-For", "9.9.9.9, 203.0.113.88, 10.0.0.3")
	recP2 := httptest.NewRecorder()
	ph.ServeHTTP(recP2, prox2)
	if recP2.Code != http.StatusTooManyRequests {
		t.Fatalf("prox2 same real client status = %d, want 429", recP2.Code)
	}
}
