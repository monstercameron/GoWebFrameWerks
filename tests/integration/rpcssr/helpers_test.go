//go:build !js || !wasm

package rpcssr

import (
	"bytes"
	"net/http"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"
)

const waitTimeout = 3 * time.Second

// assertNoGoroutineLeaks checks pprof's goroutineleak profile (when available)
// after yielding briefly so just-cancelled goroutines can return.
func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		return
	}
	deadline := time.Now().Add(waitTimeout)
	for prof.Count() > 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if prof.Count() > 0 {
		var buf bytes.Buffer
		_ = prof.WriteTo(&buf, 2)
		t.Fatalf("detected %d leaked goroutine(s):\n%s", prof.Count(), buf.String())
	}
}

// waitFor polls cond while yielding the scheduler until it returns true or
// timeout expires. It never uses time.Sleep.
func waitFor(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	timer := time.NewTimer(waitTimeout)
	defer timer.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", desc)
		default:
			runtime.Gosched()
		}
	}
}

// waitChan waits for ch to deliver a value or close before timeout expires.
func waitChan[T any](t *testing.T, ch <-chan T, desc string) T {
	t.Helper()
	timer := time.NewTimer(waitTimeout)
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		var zero T
		t.Fatalf("timed out waiting for %s", desc)
		return zero
	}
}

// flushChunk records one flushed write sequence from RenderToStream.
type flushChunk struct {
	seq  int
	data string
}

// flushRecorder is a thread-safe http.ResponseWriter + http.Flusher that
// publishes each flushed delta onto chunks so tests can synchronize directly
// on real streaming flushes without time.Sleep.
type flushRecorder struct {
	mu      sync.Mutex
	header  http.Header
	code    int
	buf     strings.Builder
	flushed int
	seq     int
	chunks  chan flushChunk
}

func newFlushRecorder() *flushRecorder {
	return &flushRecorder{
		header: make(http.Header),
		chunks: make(chan flushChunk, 32),
	}
}

func (r *flushRecorder) Header() http.Header {
	return r.header
}

func (r *flushRecorder) WriteHeader(statusCode int) {
	r.mu.Lock()
	if r.code == 0 {
		r.code = statusCode
	}
	r.mu.Unlock()
}

func (r *flushRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	if r.code == 0 {
		r.code = http.StatusOK
	}
	n, err := r.buf.Write(p)
	r.mu.Unlock()
	return n, err
}

func (r *flushRecorder) Flush() {
	r.mu.Lock()
	full := r.buf.String()
	delta := full[r.flushed:]
	r.flushed = len(full)
	var chunk flushChunk
	hasDelta := delta != ""
	if hasDelta {
		r.seq++
		chunk = flushChunk{seq: r.seq, data: delta}
	}
	r.mu.Unlock()
	if hasDelta {
		r.chunks <- chunk
	}
}

func (r *flushRecorder) status() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

func (r *flushRecorder) body() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

// headerInjectingTransport wraps an http.RoundTripper to set or override
// request headers on outgoing rpc client HTTP calls.
type headerInjectingTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (tr *headerInjectingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range tr.headers {
		if v == "" {
			clone.Header.Del(k)
		} else {
			clone.Header.Set(k, v)
		}
	}
	base := tr.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func newHTTPClientWithHeaders(base *http.Client, headers map[string]string) *http.Client {
	var rt http.RoundTripper
	if base != nil {
		rt = base.Transport
	}
	cp := make(map[string]string, len(headers))
	for k, v := range headers {
		cp[k] = v
	}
	return &http.Client{
		Transport: &headerInjectingTransport{
			base:    rt,
			headers: cp,
		},
	}
}
