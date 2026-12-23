//go:build !js || !wasm

package testkit

import (
	"bytes"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// drawWaitLimit bounds the wait for a drawing on another goroutine. A drawing
// that itself waits for the test would otherwise stop both for good.
const drawWaitLimit = 2 * time.Second

// drawGate tells a test when the page is being drawn by another goroutine, such
// as one that delivers an answer. A browser has one thread, so there a drawing
// is always over before anybody can look or press. Flush, the queries and the
// actions wait at the gate to give a test the same view.
//
// It hears of drawings through rxinternal.SetFlushWatch, whose callback runs
// under the runtime's lock. The gate therefore never calls into package rx
// while it holds mu, and holds nothing at all while it waits.
type drawGate struct {
	mu  sync.Mutex
	cur *drawing
	// total counts the finished drawings, and byGoroutine those of each
	// goroutine, so a query can tell whether another one drew since.
	total       uint64
	byGoroutine map[uint64]uint64
}

type drawing struct {
	goroutine uint64
	done      chan struct{}
	// abandoned is set once somebody waited drawWaitLimit in vain, so that a
	// drawing that needs the test to go on holds it up only once.
	abandoned bool
}

// flushChanged is the rxinternal.SetFlushWatch callback.
func (g *drawGate) flushChanged(active bool) {
	id := goroutineID()
	g.mu.Lock()
	defer g.mu.Unlock()
	if active {
		g.cur = &drawing{goroutine: id, done: make(chan struct{})}
		return
	}
	if g.cur == nil {
		return
	}
	g.total++
	if g.byGoroutine == nil {
		g.byGoroutine = make(map[uint64]uint64)
	}
	g.byGoroutine[g.cur.goroutine]++
	close(g.cur.done)
	g.cur = nil
}

// wait returns once no other goroutine is drawing, or after limit. A drawing on
// the calling goroutine is never waited for: a handler or an effect may query
// the page it is part of.
func (g *drawGate) wait(limit time.Duration) {
	var self uint64
	var timer *time.Timer
	for {
		g.mu.Lock()
		cur := g.cur
		if cur != nil && self == 0 {
			self = goroutineID()
		}
		if cur == nil || cur.abandoned || cur.goroutine == self {
			g.mu.Unlock()
			return
		}
		g.mu.Unlock()
		if timer == nil {
			timer = time.NewTimer(limit)
			defer timer.Stop()
		}
		select {
		case <-cur.done:
		case <-timer.C:
			g.mu.Lock()
			cur.abandoned = true
			g.mu.Unlock()
			return
		}
	}
}

// foreignDrawings counts the finished drawings of all goroutines but the
// calling one.
func (g *drawGate) foreignDrawings() uint64 {
	id := goroutineID()
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.total - g.byGoroutine[id]
}

// goroutineID returns the ID of the calling goroutine.
func goroutineID() uint64 {
	var buf [64]byte
	b := bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	id, err := strconv.ParseUint(string(b), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
