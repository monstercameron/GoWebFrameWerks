package rpc

import (
	"context"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// defaultSSERetry is the reconnection delay used until the server sends a
// retry: field, matching the delay browsers use for EventSource.
const defaultSSERetry = 3 * time.Second

const (
	// minSSERetry floors the reconnection delay so a server that sends
	// retry: 0 and closes cannot make the client reconnect in a tight loop.
	minSSERetry = 100 * time.Millisecond
	// maxSSEBackoff caps the exponential backoff after connections that
	// delivered no event.
	maxSSEBackoff = 30 * time.Second
	// maxSSEEmptyConns is how many consecutive connections may end without
	// delivering an event before the subscription gives up.
	maxSSEEmptyConns = 8
)

// sseCursor is the SSE state one subscription keeps across reconnects: the
// last id: field seen (sent back as Last-Event-ID) and the reconnection delay
// from the last retry: field. Only the subscription's goroutine touches it.
type sseCursor struct {
	lastID string
	retry  time.Duration
	// delivered reports whether the current connection delivered an event;
	// lastErr is why the current connection ended without an end event.
	delivered bool
	lastErr   error
	// st reports the subscription's terminal outcome; nil in tests.
	st *streamState
}

// sseReconnectDelay returns how long to wait before reconnecting after a
// connection that ended with empty consecutive event-less connections so far
// (counting that one). The wait starts at the retry delay, floored at
// minSSERetry, doubles for each further empty connection and is capped at
// maxSSEBackoff.
func sseReconnectDelay(retry time.Duration, empty int) time.Duration {
	d := max(retry, minSSERetry)
	for i := 1; i < empty && d < maxSSEBackoff; i++ {
		d *= 2
	}
	return min(d, maxSSEBackoff)
}

// runSSE drives reconnects: attempt opens one connection and reports whether
// to reconnect; sleep waits and reports false when ctx ended. After
// maxSSEEmptyConns consecutive connections that delivered nothing it stops and
// reports the last error through onErr.
func runSSE(ctx context.Context, cur *sseCursor, attempt func() bool, sleep func(context.Context, time.Duration) bool, onErr func(error)) {
	empty := 0
	for {
		cur.delivered = false
		cur.lastErr = nil
		if !attempt() {
			return
		}
		if cur.st.singleAttempt() {
			// Why: non-resumable work must not start a second generation.
			if ctx.Err() == nil && onErr != nil && cur.st.remoteErr() == nil {
				onErr(cur.lastErrOrClosed())
			}
			cur.st.truncated(ctx, cur.lastErr)
			return
		}
		if cur.delivered {
			empty = 0
		} else {
			empty++
			if empty >= maxSSEEmptyConns {
				if ctx.Err() == nil && onErr != nil {
					err := cur.lastErr
					if err == nil {
						err = errcode.New(errcode.RPCInternal, "rpc stream closed without delivering events", nil)
					}
					onErr(err)
				}
				cur.st.truncated(ctx, cur.lastErrOrClosed())
				return
			}
		}
		if !sleep(ctx, sseReconnectDelay(cur.retry, empty)) {
			return
		}
	}
}

// parseSSERetry parses a retry: value, which must be all ASCII digits, into a
// delay. Anything else is ignored, as the EventSource algorithm requires.
func parseSSERetry(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms > int64(time.Hour/time.Millisecond) {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// lastErrOrClosed returns why the connection ended, or a generic closed error
// when it ended cleanly at the transport level but without an end event.
func (c *sseCursor) lastErrOrClosed() error {
	if c.lastErr != nil {
		return c.lastErr
	}
	return errcode.New(errcode.RPCInternal, "rpc stream closed before the end event", nil)
}
