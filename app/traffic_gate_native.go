//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// Wrap returns an http.Handler protected by the ConcurrencyGate. Requests that
// the Exempt hook accepts skip the gate. A rejected request gets Retry-After
// (unless its client already went away) and Cache-Control: no-store, so a shared
// cache never keeps the busy response. Then OnShedFunc runs, and OnShed (or the
// plain-text 503) writes the response. The hooks run after the gate has released
// its lock and any slot it took, so a slow hook never holds up other requests.
func (g *ConcurrencyGate) Wrap(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.exempt != nil && g.exempt(r) {
			next.ServeHTTP(w, r)
			return
		}
		acquired, cancelled := g.acquire(r.Context())
		if !acquired {
			if !cancelled {
				w.Header().Set("Retry-After", strconv.Itoa(g.retryAfterSec))
			}
			w.Header().Set("Cache-Control", "no-store")
			if g.onShedFunc != nil {
				g.onShedFunc(r)
			}
			if g.onShed != nil {
				g.onShed.ServeHTTP(w, r)
				return
			}
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		defer g.release()
		next.ServeHTTP(w, r)
	})
}

func (g *ConcurrencyGate) acquire(ctx context.Context) (acquired bool, cancelled bool) {
	if ctx != nil && ctx.Err() != nil {
		return false, true
	}

	g.mu.Lock()
	if g.inFlight < g.maxInFlight && len(g.waiters) == 0 {
		g.inFlight++
		g.mu.Unlock()
		return true, false
	}
	if len(g.waiters) >= g.maxQueue {
		g.shedCount++
		g.mu.Unlock()
		return false, false
	}
	waiter := &gateWaiter{ch: make(chan struct{})}
	g.waiters = append(g.waiters, waiter)
	g.mu.Unlock()

	timer := time.NewTimer(g.queueTimeout)
	defer timer.Stop()

	var done <-chan struct{}
	if ctx != nil {
		done = ctx.Done()
	}

	select {
	case <-waiter.ch:
		if ctx != nil && ctx.Err() != nil {
			g.release()
			return false, true
		}
		return true, false
	case <-done:
		g.mu.Lock()
		if waiter.granted {
			g.releaseLocked()
			g.mu.Unlock()
			return false, true
		}
		g.removeWaiterLocked(waiter)
		g.mu.Unlock()
		return false, true
	case <-timer.C:
		g.mu.Lock()
		if waiter.granted {
			if ctx != nil && ctx.Err() != nil {
				g.releaseLocked()
				g.mu.Unlock()
				return false, true
			}
			g.mu.Unlock()
			return true, false
		}
		g.removeWaiterLocked(waiter)
		g.shedCount++
		g.mu.Unlock()
		return false, false
	}
}

func (g *ConcurrencyGate) release() {
	g.mu.Lock()
	g.releaseLocked()
	g.mu.Unlock()
}

func (g *ConcurrencyGate) releaseLocked() {
	if len(g.waiters) > 0 {
		nextWaiter := g.waiters[0]
		g.waiters[0] = nil
		g.waiters = g.waiters[1:]
		if len(g.waiters) == 0 && cap(g.waiters) > 64 {
			g.waiters = nil
		}
		nextWaiter.granted = true
		close(nextWaiter.ch)
		return
	}
	if g.inFlight > 0 {
		g.inFlight--
	}
}

func (g *ConcurrencyGate) removeWaiterLocked(target *gateWaiter) {
	for i, w := range g.waiters {
		if w == target {
			copy(g.waiters[i:], g.waiters[i+1:])
			g.waiters[len(g.waiters)-1] = nil
			g.waiters = g.waiters[:len(g.waiters)-1]
			if len(g.waiters) == 0 && cap(g.waiters) > 64 {
				g.waiters = nil
			}
			return
		}
	}
}
