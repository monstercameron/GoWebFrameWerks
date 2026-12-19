//go:build fwdev

package devhook

import (
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// RecordCausal appends ev to the causal ring buffer.
func RecordCausal(ev CausalEvent) {
	mu.Lock()
	ring[ringHead] = ev
	ringHead = (ringHead + 1) % causalRingSize
	if ringLen < causalRingSize {
		ringLen++
	}
	mu.Unlock()
}

// CausalSnapshot returns a copy of the recorded causal events.
func CausalSnapshot() []CausalEvent {
	mu.RLock()
	defer mu.RUnlock()
	if ringLen == 0 {
		return nil
	}
	out := make([]CausalEvent, 0, ringLen)
	start := (ringHead - ringLen + causalRingSize) % causalRingSize
	for i := 0; i < ringLen; i++ {
		out = append(out, ring[(start+i)%causalRingSize])
	}
	return out
}

// ResetCausal clears the causal ring buffer.
func ResetCausal() {
	mu.Lock()
	ringHead = 0
	ringLen = 0
	mu.Unlock()
}

// EnterEventDispatch increments the active synchronous event-dispatch nesting depth.
func EnterEventDispatch() {
	eventDispatchDepth.Add(1)
}

// LeaveEventDispatch decrements the active synchronous event-dispatch nesting depth, clamped at 0.
func LeaveEventDispatch() {
	for {
		cur := eventDispatchDepth.Load()
		if cur <= 0 {
			return
		}
		if eventDispatchDepth.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// InEventDispatch reports whether code is currently executing inside a synchronous DOM event handler.
func InEventDispatch() bool {
	return eventDispatchDepth.Load() > 0
}

// AssertNotInEventDispatch panics with FW-APP-BLOCKING-HANDLER if called inside a synchronous DOM event handler.
func AssertNotInEventDispatch(op string) {
	if !InEventDispatch() {
		return
	}
	msg := "blocking operation inside synchronous DOM event handler"
	if op != "" {
		msg = op + " called synchronously inside DOM event handler; wrap in app.Go or rx.Action"
	}
	panic(errcode.New(errcode.Code("FW-APP-BLOCKING-HANDLER"), msg, nil))
}

// NowMs returns a monotonic millisecond timestamp from nowMsHook if registered,
// or elapsed milliseconds since package initialization.
func NowMs() float64 {
	mu.RLock()
	fn := nowMsHook
	mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return float64(time.Since(bootTime).Nanoseconds()) / 1e6
}

// SetNowMsHook registers a platform clock hook for NowMs.
func SetNowMsHook(fn func() float64) {
	mu.Lock()
	nowMsHook = fn
	mu.Unlock()
}
