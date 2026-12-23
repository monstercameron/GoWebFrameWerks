//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	defaultPingInterval       = 15 * time.Second
	defaultStreamWriteTimeout = 15 * time.Second
	defaultStreamMaxBuffer    = 64
)

var (
	// ErrStreamBufferOverflow is returned when a slow SSE client exceeds the
	// bounded stream buffer capacity and write deadline.
	ErrStreamBufferOverflow = errors.New("rpc: stream buffer overflow")
	// ErrStreamWriteTimeout is returned when writing an SSE frame exceeds the
	// configured per-event write deadline.
	ErrStreamWriteTimeout = errors.New("rpc: stream write timeout")
)

// StreamWriter writes typed Server-Sent Events frames to an open stream.
type StreamWriter[Out any] struct {
	session *sseStreamSession
	codec   Codec
}

// Send writes a typed message frame without an explicit event ID.
func (w *StreamWriter[Out]) Send(v Out) error {
	return w.SendWithID("", v)
}

// SendWithID writes a typed message frame with an explicit SSE event id.
func (w *StreamWriter[Out]) SendWithID(id string, v Out) error {
	if w == nil || w.session == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	if w.session.closed.Load() {
		return w.session.closeErr()
	}
	if w.codec == nil {
		return errcode.New(errcode.RPCInternal, "stream codec is nil", nil)
	}
	payload, err := w.codec.Marshal(v)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if id != "" {
		buf.WriteString("id: ")
		buf.WriteString(sanitizeSSELine(id))
		buf.WriteByte('\n')
	}
	buf.WriteString("event: data\n")
	buf.WriteString("data: ")
	buf.Write(bytes.ReplaceAll(payload, []byte("\n"), []byte("\ndata: ")))
	buf.WriteString("\n\n")
	return w.session.enqueue(buf.Bytes())
}

func sanitizeSSELine(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

type sseStreamSession struct {
	ctx          context.Context
	cancel       context.CancelFunc
	writeTimeout time.Duration

	queue    chan []byte
	abortCh  chan struct{}
	finishCh chan struct{}
	doneCh   chan struct{}

	guard  *streamGuard
	closed atomic.Bool
	mu     sync.Mutex
	err    error
	aClose sync.Once
	fClose sync.Once
}

func newSSEStreamSession(ctx context.Context, cancel context.CancelFunc, maxBuffer int, writeTimeout time.Duration) *sseStreamSession {
	if maxBuffer <= 0 {
		maxBuffer = defaultStreamMaxBuffer
	}
	if writeTimeout <= 0 {
		writeTimeout = defaultStreamWriteTimeout
	}
	return &sseStreamSession{
		ctx:          ctx,
		cancel:       cancel,
		writeTimeout: writeTimeout,
		queue:        make(chan []byte, maxBuffer),
		abortCh:      make(chan struct{}),
		finishCh:     make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
}

func (s *sseStreamSession) fail(err error) {
	if s == nil {
		return
	}
	if err == nil {
		err = errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
	s.closed.Store(true)
	if s.abortCh != nil {
		s.aClose.Do(func() { close(s.abortCh) })
	}
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *sseStreamSession) finish() {
	if s == nil {
		return
	}
	s.closed.Store(true)
	if s.finishCh != nil {
		s.fClose.Do(func() { close(s.finishCh) })
	}
}

func (s *sseStreamSession) closeErr() error {
	if s == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	s.mu.Lock()
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return errcode.New(errcode.RPCInternal, "stream closed", nil)
}

func (s *sseStreamSession) enqueue(frame []byte) error {
	if s == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	if s.closed.Load() || s.ctx == nil || s.queue == nil || s.abortCh == nil {
		return s.closeErr()
	}
	select {
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	default:
	}

	select {
	case s.queue <- frame:
		return nil
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	default:
	}

	timer := time.NewTimer(s.writeTimeout)
	defer timer.Stop()

	select {
	case s.queue <- frame:
		return nil
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-timer.C:
		s.fail(ErrStreamBufferOverflow)
		return ErrStreamBufferOverflow
	}
}

func (s *sseStreamSession) enqueuePing() {
	if s == nil || s.closed.Load() || s.ctx == nil || s.queue == nil {
		return
	}
	select {
	case <-s.abortCh:
	case <-s.ctx.Done():
	case s.queue <- []byte(": ping\n\n"):
	default:
	}
}

// writeWithDeadline runs write, which writes to rc's response, flushes it, and
// lets the pair take at most timeout. A client that does not read by then makes it
// return ErrStreamWriteTimeout.
//
// The deadline is cleared once the bytes are out. Over HTTP/2 it is a timer on the
// stream that resets it even when nothing is being written, so one that is left
// set would end a stream that merely has nothing to send. Clearing it also lifts
// the server's own WriteTimeout, which a stream has to outlive.
func writeWithDeadline(rc *http.ResponseController, timeout time.Duration, write func() error) error {
	_ = rc.SetWriteDeadline(time.Now().Add(timeout))
	err := write()
	if err == nil {
		// Flush blocks while the client's flow-control window is full, so a stalled
		// client is often noticed only here.
		if err = rc.Flush(); errors.Is(err, http.ErrNotSupported) {
			err = nil
		}
	}
	if err == nil {
		_ = rc.SetWriteDeadline(time.Time{})
		return nil
	}
	var ne net.Error
	if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
		return ErrStreamWriteTimeout
	}
	return err
}

func (s *sseStreamSession) writerLoop(w http.ResponseWriter) {
	if s == nil {
		return
	}
	if s.doneCh != nil {
		defer close(s.doneCh)
	}
	if s.ctx == nil || s.queue == nil || w == nil {
		return
	}
	rc := http.NewResponseController(w)

	writeFrame := func(frame []byte) bool {
		err := writeWithDeadline(rc, s.writeTimeout, func() error {
			_, err := w.Write(frame)
			return err
		})
		if err != nil {
			s.fail(err)
			return false
		}
		return true
	}

	deliver := func(frame []byte) bool {
		if !s.guard.allow(s.ctx) {
			s.denyDelivery(writeFrame)
			return false
		}
		return writeFrame(frame)
	}

	for {
		select {
		case <-s.abortCh:
			return
		case <-s.ctx.Done():
			s.fail(s.ctx.Err())
			return
		case frame := <-s.queue:
			if !deliver(frame) {
				return
			}
		case <-s.finishCh:
			for {
				select {
				case <-s.abortCh:
					return
				case frame := <-s.queue:
					if !deliver(frame) {
						return
					}
				default:
					return
				}
			}
		}
	}
}

func serveStream(
	w http.ResponseWriter,
	req *http.Request,
	m *procMeta,
	mws []Middleware,
	call *Call,
	decodedIn any,
	pingInterval time.Duration,
	writeTimeout time.Duration,
	maxBuffer int,
	errorLogger func(string, error),
	logger *slog.Logger,
	guard *streamGuard,
) {
	ctx := req.Context()
	if lastID := req.Header.Get("Last-Event-ID"); lastID != "" {
		ctx = context.WithValue(ctx, lastEventIDKey{}, lastID)
	}
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	if writeTimeout <= 0 {
		writeTimeout = defaultStreamWriteTimeout
	}
	if maxBuffer <= 0 {
		maxBuffer = defaultStreamMaxBuffer
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	// A failure here also fails the first frame, which ends the session.
	_ = writeWithDeadline(rc, writeTimeout, func() error {
		w.WriteHeader(http.StatusOK)
		return nil
	})

	session := newSSEStreamSession(streamCtx, cancelStream, maxBuffer, writeTimeout)
	session.guard = guard
	go session.writerLoop(w)

	factory := m.streamFactory.(func(*sseStreamSession, Codec) any)
	swAny := factory(session, m.codec)

	stopPing := make(chan struct{})
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-streamCtx.Done():
				return
			case <-session.abortCh:
				return
			case <-ticker.C:
				if session.closed.Load() {
					return
				}
				session.enqueuePing()
			}
		}
	}()

	base := HandlerFunc(func(hctx context.Context, _ *Call, in any) (any, error) {
		return nil, m.stream(hctx, in, swAny)
	})
	_, err := invokeWithMiddleware(streamCtx, call, decodedIn, base, mws)

	close(stopPing)
	<-pingDone

	if !session.closed.Load() {
		if err != nil {
			var payload []byte
			var se *StatusError
			if errors.As(err, &se) && se != nil {
				logStatusError(req.Context(), logger, se, se.Status, m.name, call.RequestID)
				payload, _ = json.Marshal(se)
			} else {
				logInternalRPCError(req.Context(), logger, m.name, call.RequestID, err)
				if errorLogger != nil {
					errorLogger(call.RequestID, err)
				}
				payload, _ = json.Marshal(map[string]string{
					"code":       "internal_error",
					"request_id": call.RequestID,
				})
			}
			var errBuf bytes.Buffer
			errBuf.WriteString("event: error\ndata: ")
			errBuf.Write(payload)
			errBuf.WriteString("\n\n")
			_ = session.enqueue(errBuf.Bytes())
		}
		_ = session.enqueue([]byte("event: end\ndata: {}\n\n"))
	}

	session.finish()
	<-session.doneCh
	// net/http still writes the end of the response, which must not wait forever
	// for a client that stopped reading. It drops the deadline with the request.
	_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
}
