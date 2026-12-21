//go:build !js || !wasm

package grpcws

import (
	"context"
	"sync"
	"time"
)

// defaultDeliveryBound limits one delivery check when WithDeliveryCheck is
// given no positive bound.
const defaultDeliveryBound = 5 * time.Second

// DeliveryCheckFunc decides whether the next queued message of one stream may
// be delivered. info names the method. The context carries the stream's
// deadline and incoming metadata, and is canceled when the stream ends or the
// configured bound elapses; a check that ignores it is abandoned and counted
// as a denial. A non-nil error denies this stream only.
type DeliveryCheckFunc func(ctx context.Context, info *StreamInfo) error

type deliveryConfig struct {
	check DeliveryCheckFunc
	bound time.Duration
}

// WithDeliveryCheck makes Server consult fn before each queued request message
// is handed to a handler and before each response message is sent. Denial, a
// panic in fn, cancellation and a check that runs longer than bound (default
// 5s) all end that stream with PermissionDenied, drop its queued request
// messages and release their QueueBudget credits. Other streams and the
// connection are unaffected. An application that rotates or expires sessions
// can deny the streams of the ended session through this check. UpstreamProxy
// consults it as well: before each request message is read toward upstream and
// before each response message is sent to the client. A denial there also
// cancels the upstream request.
func WithDeliveryCheck(fn DeliveryCheckFunc, bound time.Duration) ServerOption {
	return func(c *serverConfig) {
		c.delivery = deliveryConfig{check: fn, bound: bound}
	}
}

// deliveryGuard is the per-stream check state. A nil guard allows everything.
type deliveryGuard struct {
	check DeliveryCheckFunc
	bound time.Duration
	info  StreamInfo
}

func (c deliveryConfig) guard(info StreamInfo) *deliveryGuard {
	if c.check == nil {
		return nil
	}
	g := &deliveryGuard{check: c.check, bound: c.bound, info: info}
	if g.bound <= 0 {
		g.bound = defaultDeliveryBound
	}
	return g
}

// allow runs the check on its own goroutine so the bound and cancellation hold
// even when the check ignores its context; that goroutine ends when the check
// returns. A panic counts as a denial.
func (g *deliveryGuard) allow(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, g.bound)
	defer cancel()
	info := g.info
	res := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				res <- NewStatus(PermissionDenied, "delivery check panicked")
			}
		}()
		res <- g.check(cctx, &info)
	}()
	select {
	case err := <-res:
		return err == nil
	case <-cctx.Done():
		return false
	}
}

// checkDelivery returns nil when the next message may move. On denial it
// aborts the stream: the terminal status is PermissionDenied, queued request
// messages are dropped and their budget credits released. A canceled stream
// reports its own cancellation instead.
func (s *serverStream) checkDelivery() error {
	if s.delivery == nil || s.delivery.allow(s.ctx) {
		return nil
	}
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	st := NewStatus(PermissionDenied, "stream delivery denied")
	s.mu.Lock()
	if s.abortErr == nil {
		s.abortErr = st
	}
	if s.termErr == nil {
		s.termErr = st
	}
	s.mu.Unlock()
	s.releaseQueue()
	s.cancel()
	if s.onDeliveryDenied != nil {
		s.onDeliveryDenied()
	}
	s.notify()
	return st
}

// retireOnDenial returns the callback a stream runs after a delivery denial, or
// nil when the option is off. The callback cancels the connection and closes
// the WebSocket with 1008 exactly once however many streams are denied. It is
// called with no stream or connection lock held; closing may wait for an
// in-flight write, which the socket's write timeout bounds.
func retireOnDenial(enabled bool, cancel context.CancelFunc, ws wsConn) func() {
	if !enabled {
		return nil
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// Close the socket before cancelling: a cancel first lets the other
			// handlers return context.Canceled and send a Canceled trailer that can
			// beat the close frame, so a peer stream would see Canceled instead of
			// the Unavailable that a closed socket must give. A closed socket
			// rejects every later write.
			closeWS(ws, 1008, "session no longer authorized")
			cancel()
		})
	}
}
