//go:build fwdev

package devhook

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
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

// AssertNotInEventDispatch panics with FW-APP-BLOCKING-HANDLER if ctx belongs
// to a dispatch scope with a synchronous DOM event handler running. The check
// is per context: work the framework starts through app.Go, rx.Action or
// rx.Resource runs on a stripped context and is not affected by a handler that
// is blocked elsewhere. A context that is not derived from the handler's
// cannot be recognised.
func AssertNotInEventDispatch(ctx context.Context, op string) {
	if !jsutil.InEventDispatch(ctx) {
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
