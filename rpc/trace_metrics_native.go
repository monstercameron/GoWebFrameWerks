//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TraceMiddleware parses incoming W3C traceparent headers (or continues an
// existing context TraceContext), starts a child span, writes the traceparent
// response header, and propagates the TraceContext via ctx.
func TraceMiddleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			var tc TraceContext
			if existing, ok := TraceFromContext(ctx); ok {
				tc = existing.ChildSpan()
			} else if call != nil && call.Headers != nil {
				if parsed, ok := ParseTraceparent(call.Headers.Get(TraceparentHeader)); ok {
					parsed.TraceState = strings.TrimSpace(call.Headers.Get(TracestateHeader))
					tc = parsed.ChildSpan()
				} else {
					tc = NewTraceContext()
				}
			} else {
				tc = NewTraceContext()
			}

			ctx = WithTraceContext(ctx, tc)
			if tp := FormatTraceparent(tc); tp != "" {
				_ = ResponseHeader(ctx, TraceparentHeader, tp)
			}
			if tc.TraceState != "" {
				_ = ResponseHeader(ctx, TracestateHeader, tc.TraceState)
			}
			return next(ctx, call, in)
		}
	}
}

// WrapTraceHTTP wraps an http.Handler with W3C traceparent parsing, child-span
// creation, response header emission, and context propagation.
func WrapTraceHTTP(next http.Handler) http.Handler {
	if next == nil {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var tc TraceContext
		if parsed, ok := ParseTraceparent(r.Header.Get(TraceparentHeader)); ok {
			parsed.TraceState = strings.TrimSpace(r.Header.Get(TracestateHeader))
			tc = parsed.ChildSpan()
		} else {
			tc = NewTraceContext()
		}

		if tp := FormatTraceparent(tc); tp != "" {
			w.Header().Set(TraceparentHeader, tp)
		}
		if tc.TraceState != "" {
			w.Header().Set(TracestateHeader, tc.TraceState)
		}
		next.ServeHTTP(w, r.WithContext(WithTraceContext(r.Context(), tc)))
	})
}

const maxDeadlineBudgetMs = math.MaxInt64 / int64(time.Millisecond)

func parseDeadlineBudget(headerVal string, maxTimeout time.Duration) (budget time.Duration, hasBudget bool, expired bool) {
	raw := strings.TrimSpace(headerVal)
	if raw != "" {
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err == nil || errors.Is(err, strconv.ErrRange) {
			if ms <= 0 {
				return 0, true, true
			}
			// Clamp huge millisecond values instead of overflowing into a
			// negative or wrapped duration that would bypass maxTimeout.
			if errors.Is(err, strconv.ErrRange) || ms > maxDeadlineBudgetMs {
				budget = time.Duration(math.MaxInt64)
			} else {
				budget = time.Duration(ms) * time.Millisecond
			}
			hasBudget = true
		}
	}
	if maxTimeout > 0 {
		if !hasBudget || budget > maxTimeout {
			budget = maxTimeout
			hasBudget = true
		}
	}
	return budget, hasBudget, false
}

// DeadlineMiddleware parses X-FW-Deadline-Ms from incoming RPC headers and
// clamps the execution context deadline to min(clientBudget, maxTimeout).
func DeadlineMiddleware(maxTimeout time.Duration) Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			var raw string
			if call != nil && call.Headers != nil {
				raw = call.Headers.Get(DeadlineHeader)
			}
			budget, hasBudget, expired := parseDeadlineBudget(raw, maxTimeout)
			if expired {
				return nil, context.DeadlineExceeded
			}
			if hasBudget {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, budget)
				defer cancel()
			}
			return next(ctx, call, in)
		}
	}
}

// WrapDeadlineHTTP parses X-FW-Deadline-Ms on incoming HTTP requests and clamps
// r.Context() to min(clientBudget, maxTimeout), immediately returning HTTP 504
// when the client's remaining deadline is already exhausted.
func WrapDeadlineHTTP(next http.Handler, maxTimeout time.Duration) http.Handler {
	if next == nil {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		budget, hasBudget, expired := parseDeadlineBudget(r.Header.Get(DeadlineHeader), maxTimeout)
		if expired {
			writeJSONError(w, http.StatusGatewayTimeout, &StatusError{
				Status:  http.StatusGatewayTimeout,
				Code:    string(errcode.RPCTimeout),
				Message: "deadline exceeded",
			})
			return
		}
		if hasBudget {
			ctx, cancel := context.WithTimeout(r.Context(), budget)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// ProcedureMetrics is a point-in-time metrics snapshot for a single RPC procedure.
type ProcedureMetrics struct {
	Procedure       string  `json:"procedure"`
	Requests        int64   `json:"requests"`
	Errors          int64   `json:"errors"`
	InFlight        int64   `json:"in_flight"`
	TotalDurationMs float64 `json:"total_duration_ms"`
	MaxDurationMs   float64 `json:"max_duration_ms"`
}

type procCounters struct {
	requests        atomic.Int64
	errors          atomic.Int64
	inFlight        atomic.Int64
	totalDurationNs atomic.Int64
	maxDurationNs   atomic.Int64
}

func (c *procCounters) recordMaxNs(ns int64) {
	for {
		cur := c.maxDurationNs.Load()
		if ns <= cur {
			return
		}
		if c.maxDurationNs.CompareAndSwap(cur, ns) {
			return
		}
	}
}

// MetricsRegistry tracks lock-free per-procedure RPC request, error, in-flight,
// and latency metrics and exposes them as snapshots or Prometheus text format.
type MetricsRegistry struct {
	mu    sync.RWMutex
	procs map[string]*procCounters
}

// NewMetricsRegistry creates an empty MetricsRegistry.
func NewMetricsRegistry() *MetricsRegistry {
	return &MetricsRegistry{
		procs: make(map[string]*procCounters),
	}
}

func (m *MetricsRegistry) getOrCreate(proc string) *procCounters {
	if proc == "" {
		proc = "unknown"
	}
	m.mu.RLock()
	c := m.procs[proc]
	m.mu.RUnlock()
	if c != nil {
		return c
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if c = m.procs[proc]; c != nil {
		return c
	}
	c = &procCounters{}
	m.procs[proc] = c
	return c
}

// Middleware returns an rpc.Middleware that records per-procedure counts,
// errors, in-flight gauges, and execution durations into m.
func (m *MetricsRegistry) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if m == nil {
				return next(ctx, call, in)
			}
			procName := "unknown"
			if call != nil && call.Name != "" {
				procName = call.Name
			}
			c := m.getOrCreate(procName)
			c.inFlight.Add(1)
			start := time.Now()

			out, err := next(ctx, call, in)

			elapsedNs := time.Since(start).Nanoseconds()
			if elapsedNs < 0 {
				elapsedNs = 0
			}
			c.inFlight.Add(-1)
			c.requests.Add(1)
			if err != nil {
				c.errors.Add(1)
			}
			c.totalDurationNs.Add(elapsedNs)
			c.recordMaxNs(elapsedNs)
			return out, err
		}
	}
}

// Snapshot returns a deterministic, procedure-sorted slice of ProcedureMetrics.
func (m *MetricsRegistry) Snapshot() []ProcedureMetrics {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	names := make([]string, 0, len(m.procs))
	for name := range m.procs {
		names = append(names, name)
	}
	slices.Sort(names)

	out := make([]ProcedureMetrics, 0, len(names))
	for _, name := range names {
		c := m.procs[name]
		out = append(out, ProcedureMetrics{
			Procedure:       name,
			Requests:        c.requests.Load(),
			Errors:          c.errors.Load(),
			InFlight:        c.inFlight.Load(),
			TotalDurationMs: float64(c.totalDurationNs.Load()) / float64(time.Millisecond),
			MaxDurationMs:   float64(c.maxDurationNs.Load()) / float64(time.Millisecond),
		})
	}
	m.mu.RUnlock()
	return out
}

func escapePromLabel(v string) string {
	var b strings.Builder
	b.Grow(len(v))
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

// PrometheusHandler returns an http.Handler serving per-procedure metrics in
// Prometheus text exposition format (text/plain; version=0.0.4).
func (m *MetricsRegistry) PrometheusHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap := m.Snapshot()
		var b strings.Builder

		b.WriteString("# HELP rpc_requests_total Total number of completed RPC requests.\n")
		b.WriteString("# TYPE rpc_requests_total counter\n")
		for _, pm := range snap {
			b.WriteString(`rpc_requests_total{procedure="`)
			b.WriteString(escapePromLabel(pm.Procedure))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatInt(pm.Requests, 10))
			b.WriteByte('\n')
		}

		b.WriteString("# HELP rpc_errors_total Total number of failed RPC requests.\n")
		b.WriteString("# TYPE rpc_errors_total counter\n")
		for _, pm := range snap {
			b.WriteString(`rpc_errors_total{procedure="`)
			b.WriteString(escapePromLabel(pm.Procedure))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatInt(pm.Errors, 10))
			b.WriteByte('\n')
		}

		b.WriteString("# HELP rpc_in_flight Current number of in-flight RPC requests.\n")
		b.WriteString("# TYPE rpc_in_flight gauge\n")
		for _, pm := range snap {
			b.WriteString(`rpc_in_flight{procedure="`)
			b.WriteString(escapePromLabel(pm.Procedure))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatInt(pm.InFlight, 10))
			b.WriteByte('\n')
		}

		b.WriteString("# HELP rpc_duration_ms_total Cumulative RPC execution duration in milliseconds.\n")
		b.WriteString("# TYPE rpc_duration_ms_total counter\n")
		for _, pm := range snap {
			b.WriteString(`rpc_duration_ms_total{procedure="`)
			b.WriteString(escapePromLabel(pm.Procedure))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatFloat(pm.TotalDurationMs, 'f', 3, 64))
			b.WriteByte('\n')
		}

		b.WriteString("# HELP rpc_duration_ms_max Maximum observed RPC execution duration in milliseconds.\n")
		b.WriteString("# TYPE rpc_duration_ms_max gauge\n")
		for _, pm := range snap {
			b.WriteString(`rpc_duration_ms_max{procedure="`)
			b.WriteString(escapePromLabel(pm.Procedure))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatFloat(pm.MaxDurationMs, 'f', 3, 64))
			b.WriteByte('\n')
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
	})
}
