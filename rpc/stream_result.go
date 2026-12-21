package rpc

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// StreamOutcome says how one subscription ended.
type StreamOutcome uint8

const (
	// StreamCompleted means the server sent its end event and no error event.
	StreamCompleted StreamOutcome = iota + 1
	// StreamFailed means the server reported an error, either as an error event
	// or as a failed response or request.
	StreamFailed
	// StreamTruncated means the body ended or broke before the end event (an
	// unexpected EOF), or native reconnects were exhausted.
	StreamTruncated
	// StreamCanceled means the subscription's context was canceled.
	StreamCanceled
	// StreamDeadlineExceeded means the subscription's context deadline passed.
	StreamDeadlineExceeded
)

// String returns the lower-case outcome name.
func (o StreamOutcome) String() string {
	switch o {
	case StreamCompleted:
		return "completed"
	case StreamFailed:
		return "failed"
	case StreamTruncated:
		return "truncated"
	case StreamCanceled:
		return "canceled"
	case StreamDeadlineExceeded:
		return "deadline-exceeded"
	}
	return "unknown"
}

// StreamResult is the single terminal outcome of one subscription. Err is nil
// for StreamCompleted and carries the cause otherwise.
type StreamResult struct {
	Outcome StreamOutcome
	Err     error
}

// SubscribeOption configures StreamDef.SubscribeWith.
type SubscribeOption func(*subscribeConfig)

type subscribeConfig struct {
	single bool
	resume bool
	onDone func(StreamResult)
}

// SingleAttempt makes the subscription open exactly one connection. A
// connection that drops before the end event finishes the subscription as
// StreamTruncated instead of reconnecting with Last-Event-ID, which suits work
// that cannot resume. js/wasm never reconnects, so the option changes nothing
// there.
func SingleAttempt() SubscribeOption {
	return func(c *subscribeConfig) { c.single = true }
}

// ResumeFromCursor opts a native subscription into cursor-based resumption.
// The client remembers the last id: field it received and sends it as
// Last-Event-ID when it reconnects, and the procedure reads it with
// LastEventID to continue after that event. A server that replays events from
// before the cursor (at-least-once delivery) causes no duplicates: an event
// whose id the subscription already delivered is dropped. The last
// maxResumeIDs ids are remembered. Events without an id are always delivered.
// SingleAttempt wins over this option: it never reconnects. js/wasm never
// reconnects, so there the option only drops an event whose id the connection
// already delivered.
func ResumeFromCursor() SubscribeOption {
	return func(c *subscribeConfig) { c.resume = true }
}

// OnDone registers fn to receive the subscription's one StreamResult. It runs
// exactly once, after the last onMsg and onErr callback, and no callback runs
// after it. fn runs on the goroutine that finished the stream and must not
// block.
func OnDone(fn func(StreamResult)) SubscribeOption {
	return func(c *subscribeConfig) { c.onDone = fn }
}

// streamState is the per-subscription terminal bookkeeping shared by the
// native and js/wasm transports. A nil *streamState is valid and inert, so
// transport code and tests that bypass StreamDef.SubscribeWith need no checks.
type streamState struct {
	single bool
	resume bool
	// seen and order hold the recent event ids for ResumeFromCursor.
	seen   map[string]struct{}
	order  []string
	once   sync.Once
	onDone func(StreamResult)
	cancel context.CancelFunc
	// mu guards done, inflight and pending so callbacks can be dropped after the
	// terminal outcome and the outcome waits for a callback still running.
	mu       sync.Mutex
	done     bool
	inflight int
	pending  *StreamResult
	remote   error
}

func (st *streamState) singleAttempt() bool { return st != nil && st.single }

// enter admits one callback. It reports false once the terminal outcome was
// chosen or ctx ended, so no callback starts after a cancel. Each true result
// must be paired with exit.
func (st *streamState) enter(ctx context.Context) bool {
	if st == nil {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.done || ctx.Err() != nil {
		return false
	}
	st.inflight++
	return true
}

// exit ends a callback admitted by enter. The last callback to return reports
// the terminal outcome that finish deferred, so OnDone follows every callback.
func (st *streamState) exit() {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.inflight--
	var res *StreamResult
	if st.inflight == 0 {
		res, st.pending = st.pending, nil
	}
	st.mu.Unlock()
	if res != nil && st.onDone != nil {
		st.onDone(*res)
	}
}

// setRemote records an error event so the stream ends as StreamFailed.
func (st *streamState) setRemote(err error) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.remote = err
	st.mu.Unlock()
}

func (st *streamState) remoteErr() error {
	if st == nil {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.remote
}

// finish delivers the terminal outcome once. A canceled or expired ctx wins
// over any transport outcome, because the read error it causes is a symptom.
// A recorded error event turns StreamCompleted into StreamFailed.
func (st *streamState) finish(ctx context.Context, outcome StreamOutcome, err error) {
	if st == nil {
		return
	}
	if cerr := ctx.Err(); cerr != nil {
		err = cerr
		outcome = StreamCanceled
		if cerr == context.DeadlineExceeded {
			outcome = StreamDeadlineExceeded
		}
	} else if outcome == StreamCompleted {
		if rerr := st.remoteErr(); rerr != nil {
			outcome, err = StreamFailed, rerr
		}
	}
	st.once.Do(func() {
		res := StreamResult{Outcome: outcome, Err: err}
		st.mu.Lock()
		st.done = true
		report := st.inflight == 0
		if !report {
			// Why: a callback is still running; the last one to return reports.
			st.pending = &res
		}
		st.mu.Unlock()
		if st.cancel != nil {
			st.cancel()
		}
		if report && st.onDone != nil {
			st.onDone(res)
		}
	})
}

// truncated finishes a connection that ended before the end event. An earlier
// error event makes it StreamFailed.
func (st *streamState) truncated(ctx context.Context, err error) {
	if rerr := st.remoteErr(); rerr != nil {
		st.finish(ctx, StreamFailed, rerr)
		return
	}
	if err == nil {
		err = closedBeforeEnd()
	}
	st.finish(ctx, StreamTruncated, err)
}

// maxResumeIDs bounds the delivered ids ResumeFromCursor remembers.
const maxResumeIDs = 1024

// duplicate reports whether an event with id was already delivered under
// ResumeFromCursor, and remembers it otherwise.
func (st *streamState) duplicate(id string) bool {
	if st == nil || !st.resume || id == "" {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.seen[id]; ok {
		return true
	}
	if st.seen == nil {
		st.seen = make(map[string]struct{}, 16)
	}
	if len(st.order) >= maxResumeIDs {
		delete(st.seen, st.order[0])
		st.order = append(st.order[:0], st.order[1:]...)
	}
	st.seen[id] = struct{}{}
	st.order = append(st.order, id)
	return false
}

func closedBeforeEnd() error {
	return errcode.New(errcode.RPCInternal, "rpc stream closed before the end event", nil)
}
