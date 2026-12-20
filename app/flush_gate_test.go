//go:build !js || !wasm

package app

import (
	"context"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"
)

// flushGate is a recorder that opens its gate on the first Flush, which the
// streaming renderer issues once the shell is written. Resource fetchers that
// wait on the gate therefore stay pending for the whole first SSR pass and
// resolve only after the shell is on the wire, without any timing assumption.
type flushGate struct {
	*httptest.ResponseRecorder
	mu   sync.Mutex
	once *sync.Once
	open chan struct{}
}

func newFlushGate() *flushGate {
	return &flushGate{ResponseRecorder: httptest.NewRecorder(), once: new(sync.Once), open: make(chan struct{})}
}

// Flush forwards to the recorder and opens the gate.
func (g *flushGate) Flush() {
	g.ResponseRecorder.Flush()
	g.release()
}

func (g *flushGate) release() {
	g.mu.Lock()
	once, open := g.once, g.open
	g.mu.Unlock()
	once.Do(func() { close(open) })
}

// reset closes the gate again and starts a fresh recorder, so one handler can
// serve several sequential requests that each need a pending first pass.
func (g *flushGate) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ResponseRecorder = httptest.NewRecorder()
	g.once = new(sync.Once)
	g.open = make(chan struct{})
}

// wait blocks until the gate opens or ctx ends.
func (g *flushGate) wait(ctx context.Context) {
	g.mu.Lock()
	open := g.open
	g.mu.Unlock()
	select {
	case <-open:
	case <-ctx.Done():
	}
}

// gatedFetch returns a resource fetcher that waits for the gate, then yields v and err.
func gatedFetch[T any](g *flushGate, v T, err error) func(context.Context) (T, error) {
	return func(ctx context.Context) (T, error) {
		g.wait(ctx)
		return v, err
	}
}

// waitUntil yields to other goroutines until cond holds, failing the test at a
// generous deadline. It is for conditions that only a background goroutine can
// make true and that expose no signal to wait on.
func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached before deadline")
		}
		runtime.Gosched()
	}
}
