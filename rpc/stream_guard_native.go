//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// defaultStreamDeliveryBound limits one delivery check when
// WithStreamDeliveryCheck is given no positive bound.
const defaultStreamDeliveryBound = 5 * time.Second

// ErrStreamDenied is the cause recorded on an SSE stream that its delivery
// check denied, or whose check ran past its bound.
var ErrStreamDenied = errors.New("rpc: stream delivery denied")

// StreamAdmitFunc decides whether an SSE stream may start. It runs before the
// response status or any header is written, so a non-nil error becomes a
// normal HTTP error response. A *StatusError chooses the status and body;
// any other error becomes a 500 with a sanitized body. The context ends when
// the request is canceled or the procedure timeout elapses.
type StreamAdmitFunc func(ctx context.Context, call *Call) error

// StreamDeliveryFunc decides whether one queued SSE frame may be delivered.
// A non-nil error denies this stream only: the queued output is dropped, the
// client receives a terminal error event, and the stream ends. The context is
// canceled when the client goes away or the configured bound elapses; a check
// that ignores it is abandoned and counted as a denial. The call is a
// snapshot taken before the middleware chain runs.
type StreamDeliveryFunc func(ctx context.Context, call *Call) error

type streamGuardConfig struct {
	admit   StreamAdmitFunc
	deliver StreamDeliveryFunc
	bound   time.Duration
}

// WithStreamAdmission installs a pre-header admission check for SSE streams.
// It does not run for queries or actions, and it runs before the middleware
// chain, so a rejection is a coded 4xx or 5xx response, never a 200 followed
// by an error event.
func WithStreamAdmission(fn StreamAdmitFunc) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.streamGuard.admit = fn
	}
}

// WithStreamDeliveryCheck consults fn before each queued SSE frame, pings
// included, is written. Denial, panic, cancellation and a check that runs
// longer than bound (default 5s) all end that stream with a terminal error
// event and release its queued frames; other streams are unaffected. An
// application that rotates or expires sessions can deny every stream of the
// ended session through this check.
func WithStreamDeliveryCheck(fn StreamDeliveryFunc, bound time.Duration) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.streamGuard.deliver = fn
		c.streamGuard.bound = bound
	}
}

// admitStream runs the admission hook and writes the rejection itself. It
// reports whether serving may continue.
func admitStream(w http.ResponseWriter, req *http.Request, m *procMeta, call *Call, cfg *httpHandlerConfig) bool {
	fn := cfg.streamGuard.admit
	if fn == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(req.Context(), m.timeout)
	defer cancel()
	snap := *call
	snap.Headers = call.Headers.Clone()
	err := callGuarded(ctx, func(ctx context.Context) error { return fn(ctx, &snap) })
	if err == nil {
		return true
	}
	var se *StatusError
	if errors.As(err, &se) && se != nil {
		status := se.Status
		if status < 400 || status > 599 {
			status = http.StatusForbidden
		}
		logStatusError(req.Context(), cfg.logger, se, status, m.name, call.RequestID)
		writeJSONError(w, status, se)
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeSanitizedError(w, http.StatusGatewayTimeout, "stream_admission_timeout", call.RequestID)
		return false
	}
	logInternalRPCError(req.Context(), cfg.logger, m.name, call.RequestID, err)
	if cfg.errorLogger != nil {
		cfg.errorLogger(call.RequestID, err)
	}
	writeSanitizedError(w, http.StatusInternalServerError, "internal_error", call.RequestID)
	return false
}

// callGuarded runs fn on its own goroutine so ctx expiry bounds the caller
// even when fn ignores ctx; such a goroutine ends when fn returns. A panic in
// fn becomes ErrStreamDenied.
func callGuarded(ctx context.Context, fn func(context.Context) error) error {
	res := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				res <- ErrStreamDenied
			}
		}()
		res <- fn(ctx)
	}()
	select {
	case err := <-res:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// streamGuard is the per-stream delivery check state. A nil guard allows
// everything.
type streamGuard struct {
	call    Call
	deliver StreamDeliveryFunc
	bound   time.Duration
}

// delivery returns the guard for one stream, or nil when no check is set.
func (c streamGuardConfig) delivery(call *Call) *streamGuard {
	if c.deliver == nil {
		return nil
	}
	g := &streamGuard{call: *call, deliver: c.deliver, bound: c.bound}
	g.call.Headers = call.Headers.Clone()
	if g.bound <= 0 {
		g.bound = defaultStreamDeliveryBound
	}
	return g
}

// allow reports whether the next queued frame may be delivered.
func (g *streamGuard) allow(ctx context.Context) bool {
	if g == nil {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, g.bound)
	defer cancel()
	call := g.call
	call.Headers = g.call.Headers.Clone()
	return callGuarded(cctx, func(c context.Context) error { return g.deliver(c, &call) }) == nil
}

// denyDelivery ends a stream whose check denied. It fails the session first,
// so a producer blocked on the full queue returns instead of refilling it,
// then drops every queued frame and sends one terminal error event unless the
// client is already gone.
func (s *sseStreamSession) denyDelivery(write func([]byte) bool) {
	clientGone := s.ctx.Err() != nil
	if clientGone {
		s.fail(s.ctx.Err())
	} else {
		s.fail(ErrStreamDenied)
	}
	for {
		select {
		case <-s.queue:
			continue
		default:
		}
		break
	}
	if clientGone {
		return
	}
	write([]byte("event: error\ndata: {\"status\":403,\"code\":\"stream_denied\",\"message\":\"stream delivery denied\"}\n\n"))
}
