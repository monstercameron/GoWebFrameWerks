//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"time"
)

// deadlineSlack is how close to its deadline a stream must be for an upstream
// failure to count as the deadline expiring. The upstream enforces the
// forwarded grpc-timeout on its own clock and can reset the stream a moment
// before the proxy's timer fires.
const deadlineSlack = 50 * time.Millisecond

// contextTrailers reports the status for a stream whose own context has ended
// or whose deadline is about to. When the client's deadline expires or the
// stream is canceled, the upstream call fails in a transport-dependent way (a
// wrapped context error, a reset stream, a closed response body), so the error
// alone cannot say why. The stream context can: a spent deadline is
// DeadlineExceeded and a cancel is Canceled, never Unavailable or Internal.
// ok is false while the context is live and the deadline is not near, so a
// genuine upstream failure keeps its own status. A nil err means the stream
// ended without a transport error, so only a finished context counts.
func (s *proxyStream) contextTrailers(err error) (tp TrailersPayload, ok bool) {
	if cerr := s.ctx.Err(); cerr != nil {
		code := Canceled
		if errors.Is(cerr, context.DeadlineExceeded) {
			code = DeadlineExceeded
		}
		return TrailersPayload{Code: code, Message: sanitizedStatusMessage(code)}, true
	}
	if err == nil {
		return TrailersPayload{}, false
	}
	if dl, has := s.ctx.Deadline(); has && time.Until(dl) <= deadlineSlack {
		return TrailersPayload{Code: DeadlineExceeded, Message: sanitizedStatusMessage(DeadlineExceeded)}, true
	}
	return TrailersPayload{}, false
}
