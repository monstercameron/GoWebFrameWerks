//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const maxDeadlineMs = math.MaxInt64 / int64(time.Millisecond)

func clampTimeoutMs(ms int64) time.Duration {
	if ms <= 0 {
		return 0
	}
	if ms > maxDeadlineMs {
		ms = maxDeadlineMs
	}
	return time.Duration(ms) * time.Millisecond
}

func sanitizedStatusMessage(code Code) string {
	switch code {
	case Canceled:
		return "request canceled"
	case DeadlineExceeded:
		return "deadline exceeded"
	case InvalidArgument:
		return "invalid argument"
	case ResourceExhausted:
		return "resource exhausted"
	case PermissionDenied:
		return "permission denied"
	case Unimplemented:
		return "unimplemented"
	case Unavailable:
		return "upstream unavailable"
	default:
		return "internal server error"
	}
}

type serverConfig struct {
	resolvedPeer          bool
	allowedOrigins        []string
	requireOrigin         bool
	maxMessageBytes       int
	maxConcurrentStreams  int
	maxStreamQueueBytes   int
	maxSocketQueueBytes   int
	queueBudget           *QueueBudget
	delivery              deliveryConfig
	closeOnDeliveryDenial bool
	compress              bool
	errorLogger           func(method string, err error)
	buildPolicy           BuildPolicy
}

// ServerOption configures a Server or UpstreamProxy.
type ServerOption func(*serverConfig)

// WithAllowedOrigins sets explicit allowed HTTP Origin values for WebSocket
// upgrades. When omitted, only same-host Origins (matching r.Host) are allowed.
func WithAllowedOrigins(origins ...string) ServerOption {
	return func(c *serverConfig) {
		c.allowedOrigins = append(c.allowedOrigins, origins...)
	}
}

// WithResolvedPeer makes the same-host WebSocket Origin check, used when no
// explicit allowed origins are configured, compare against the external host
// and scheme validated by app.ResolvePeer instead of r.Host and the TLS state.
// It is off by default. Only a Peer stored by app.ResolvePeer is used, which it
// does for forwarded values only from a configured trusted proxy; a request with
// no Peer, including one from an untrusted client with forged X-Forwarded-*
// headers, is checked against r.Host exactly as without this option.
func WithResolvedPeer() ServerOption {
	return func(c *serverConfig) { c.resolvedPeer = true }
}

// WithRequireOrigin rejects WebSocket upgrades missing an Origin header with
// 403 Forbidden when required is true.
func WithRequireOrigin(required bool) ServerOption {
	return func(c *serverConfig) {
		c.requireOrigin = required
	}
}

// WithServerMaxMessageBytes sets the per-message LPM payload cap on the server.
func WithServerMaxMessageBytes(n int) ServerOption {
	return func(c *serverConfig) {
		if n > 0 {
			c.maxMessageBytes = n
		}
	}
}

// WithServerCompression enables or disables gzip compression on outbound server LPM frames.
func WithServerCompression(enabled bool) ServerOption {
	return func(c *serverConfig) {
		c.compress = enabled
	}
}

// WithCloseOnDeliveryDenial closes a Server or UpstreamProxy WebSocket when a delivery check
// denies any stream. Applications can use this stricter, opt-in policy to
// retire a socket after its authenticated session rotates; clients must then
// handshake again. The default keeps other streams on the connection active.
// The WebSocket closes once, with code 1008, and every other stream on it ends
// with Unavailable. It also applies to UpstreamProxy and to a routed proxy
// configured through WithProxyServerOptions.
func WithCloseOnDeliveryDenial(enabled bool) ServerOption {
	return func(c *serverConfig) { c.closeOnDeliveryDenial = enabled }
}

// WithMaxConcurrentStreams sets the per-connection cap on simultaneous open
// streams for Server and UpstreamProxy (default 128).
func WithMaxConcurrentStreams(n int) ServerOption {
	return func(c *serverConfig) {
		if n > 0 {
			c.maxConcurrentStreams = n
		}
	}
}

// WithMaxStreamQueueBytes sets the per-stream inbound receive queue byte cap for
// Server and UpstreamProxy (default 4 MiB).
func WithMaxStreamQueueBytes(n int) ServerOption {
	return func(c *serverConfig) {
		if n > 0 {
			c.maxStreamQueueBytes = n
		}
	}
}

// WithMaxSocketQueueBytes sets a per-WebSocket inbound retained-payload cap.
func WithMaxSocketQueueBytes(n int) ServerOption {
	return func(c *serverConfig) {
		if n > 0 {
			c.maxSocketQueueBytes = n
		}
	}
}

// WithQueueBudget shares inbound retained-payload capacity across explicitly
// attached servers or proxies. Use one owner per application to isolate apps.
func WithQueueBudget(b *QueueBudget) ServerOption { return func(c *serverConfig) { c.queueBudget = b } }

// WithErrorLogger configures a server-side callback for internal errors and
// recovered panics instead of exposing raw error details to clients.
func WithErrorLogger(fn func(method string, err error)) ServerOption {
	return func(c *serverConfig) {
		c.errorLogger = fn
	}
}

// StreamInfo describes an active server RPC invocation passed to Interceptors.
type StreamInfo struct {
	FullMethod     string
	IsClientStream bool
	IsServerStream bool
}

// Handler executes a single server RPC stream.
type Handler func(ctx context.Context) error

// Interceptor wraps server RPC execution across all 4 gRPC modes.
type Interceptor func(ctx context.Context, info *StreamInfo, handler Handler) error

type methodEntry struct {
	info StreamInfo
	run  func(ctx context.Context, s *serverStream) error
}

// Server terminates grpc-ws.v1 WebSocket tunnels and dispatches unary and
// streaming RPCs to registered Go handlers.
type Server struct {
	cfg          serverConfig
	mu           sync.RWMutex
	handlers     map[string]*methodEntry
	interceptors []Interceptor
	drain        drainState
}

// NewServer constructs a Server with the given options.
func NewServer(opts ...ServerOption) *Server {
	cfg := serverConfig{
		maxMessageBytes:      DefaultMaxMessageBytes,
		maxConcurrentStreams: DefaultMaxConcurrentStreams,
		maxStreamQueueBytes:  DefaultMaxStreamQueueBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Server{
		cfg:      cfg,
		handlers: make(map[string]*methodEntry),
	}
}

// Use appends one or more Interceptors to the server execution chain.
func (s *Server) Use(interceptors ...Interceptor) {
	if s == nil {
		return
	}
	s.mu.Lock()
	for _, ic := range interceptors {
		if ic != nil {
			s.interceptors = append(s.interceptors, ic)
		}
	}
	s.mu.Unlock()
}

func (s *Server) register(fullMethod string, entry *methodEntry) {
	if s == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil server", nil))
	}
	if !isValidFullMethod(fullMethod) {
		panic(errcode.New(errcode.RPCInvalidName, "grpcws: invalid full method name: "+fullMethod, nil))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.handlers[fullMethod]; exists {
		panic(errcode.New(errcode.RPCDupName, "grpcws: duplicate method registration: "+fullMethod, nil))
	}
	s.handlers[fullMethod] = entry
}

// RegisterUnary registers a unary RPC handler on s.
func RegisterUnary[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, Req) (Resp, error),
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod},
		run: func(ctx context.Context, ss *serverStream) error {
			rawReq, err := ss.recvRaw()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return NewStatus(InvalidArgument, "missing unary request message")
				}
				return err
			}
			req, err := reqCodec.Unmarshal(rawReq)
			if err != nil {
				return NewStatus(InvalidArgument, "decode request: "+err.Error())
			}
			resp, err := handler(ctx, req)
			if err != nil {
				return err
			}
			rawResp, err := respCodec.Marshal(resp)
			if err != nil {
				return errcode.New(errcode.RPCInternal, "encode response", err)
			}
			return ss.sendRaw(rawResp)
		},
	})
}

// ServerStreamWriter writes typed responses for a server-streaming RPC.
type ServerStreamWriter[Resp any] struct {
	ss    *serverStream
	codec Codec[Resp]
}

// Send encodes and transmits one response message to the client.
func (w *ServerStreamWriter[Resp]) Send(resp Resp) error {
	raw, err := w.codec.Marshal(resp)
	if err != nil {
		return errcode.New(errcode.RPCInternal, "encode response", err)
	}
	return w.ss.sendRaw(raw)
}

// SetTrailer attaches trailing metadata to the response.
func (w *ServerStreamWriter[Resp]) SetTrailer(md Metadata) {
	w.ss.trailers.add(md)
}

// RegisterServerStream registers a server-streaming RPC handler on s.
func RegisterServerStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, Req, *ServerStreamWriter[Resp]) error,
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsServerStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			rawReq, err := ss.recvRaw()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return NewStatus(InvalidArgument, "missing server-stream request message")
				}
				return err
			}
			req, err := reqCodec.Unmarshal(rawReq)
			if err != nil {
				return NewStatus(InvalidArgument, "decode request: "+err.Error())
			}
			return handler(ctx, req, &ServerStreamWriter[Resp]{ss: ss, codec: respCodec})
		},
	})
}

// ClientStreamReader reads typed request messages in a client-streaming RPC.
type ClientStreamReader[Req any] struct {
	ss    *serverStream
	codec Codec[Req]
}

// Recv reads the next client request message, returning io.EOF after half-close.
func (r *ClientStreamReader[Req]) Recv() (Req, error) {
	var zero Req
	raw, err := r.ss.recvRaw()
	if err != nil {
		return zero, err
	}
	req, err := r.codec.Unmarshal(raw)
	if err != nil {
		return zero, NewStatus(InvalidArgument, "decode request: "+err.Error())
	}
	return req, nil
}

// RegisterClientStream registers a client-streaming RPC handler on s.
func RegisterClientStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, *ClientStreamReader[Req]) (Resp, error),
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsClientStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			resp, err := handler(ctx, &ClientStreamReader[Req]{ss: ss, codec: reqCodec})
			if err != nil {
				return err
			}
			rawResp, err := respCodec.Marshal(resp)
			if err != nil {
				return errcode.New(errcode.RPCInternal, "encode response", err)
			}
			return ss.sendRaw(rawResp)
		},
	})
}

// BidiServerStream provides full-duplex Send and Recv for bidirectional RPC handlers.
type BidiServerStream[Req, Resp any] struct {
	ss        *serverStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// Recv reads the next client request message, returning io.EOF after half-close.
func (b *BidiServerStream[Req, Resp]) Recv() (Req, error) {
	var zero Req
	raw, err := b.ss.recvRaw()
	if err != nil {
		return zero, err
	}
	req, err := b.reqCodec.Unmarshal(raw)
	if err != nil {
		return zero, NewStatus(InvalidArgument, "decode request: "+err.Error())
	}
	return req, nil
}

// Send encodes and sends one response message to the client.
func (b *BidiServerStream[Req, Resp]) Send(resp Resp) error {
	raw, err := b.respCodec.Marshal(resp)
	if err != nil {
		return errcode.New(errcode.RPCInternal, "encode response", err)
	}
	return b.ss.sendRaw(raw)
}

// SetTrailer attaches trailing metadata to the response.
func (b *BidiServerStream[Req, Resp]) SetTrailer(md Metadata) {
	b.ss.trailers.add(md)
}

// RegisterBidiStream registers a bidirectional streaming RPC handler on s.
func RegisterBidiStream[Req, Resp any](
	s *Server,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
	handler func(context.Context, *BidiServerStream[Req, Resp]) error,
) {
	if reqCodec == nil || respCodec == nil || handler == nil {
		panic(errcode.New(errcode.RPCUnregistered, "grpcws: nil codec or handler", nil))
	}
	s.register(fullMethod, &methodEntry{
		info: StreamInfo{FullMethod: fullMethod, IsClientStream: true, IsServerStream: true},
		run: func(ctx context.Context, ss *serverStream) error {
			return handler(ctx, &BidiServerStream[Req, Resp]{
				ss:        ss,
				reqCodec:  reqCodec,
				respCodec: respCodec,
			})
		},
	})
}

// ServeHTTP upgrades an incoming WebSocket request to grpc-ws.v1 and serves
// multiplexed RPC streams until the connection closes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.drain.isDraining() {
		http.Error(w, "server draining", http.StatusServiceUnavailable)
		return
	}
	ws, err := acceptWebSocketPeer(w, r, s.cfg.allowedOrigins, s.cfg.requireOrigin, s.cfg.resolvedPeer, s.cfg.maxMessageBytes+64*1024)
	if err != nil {
		return
	}
	dc, ok := s.drain.admit(ws)
	if !ok {
		_ = ws.Close()
		return
	}
	defer s.drain.release(dc)
	defer func() { _ = ws.Close() }()

	connCtx, connCancel := context.WithCancel(r.Context())
	defer connCancel()
	retire := retireOnDenial(s.cfg.closeOnDeliveryDenial, connCancel, ws)

	var (
		writeMu   sync.Mutex
		streamsMu sync.Mutex
		streams   = make(map[uint32]*serverStream)
		wg        sync.WaitGroup
	)
	socketBudget := NewQueueBudget(s.cfg.maxSocketQueueBytes)

	sendFrame := func(f Frame) error {
		raw, err := EncodeFrame(f)
		if err != nil {
			return err
		}
		writeMu.Lock()
		err = ws.Send(raw)
		writeMu.Unlock()
		return err
	}

	defer func() {
		connCancel()
		streamsMu.Lock()
		for _, ss := range streams {
			ss.cancelAndFail(NewStatus(Canceled, "connection closed"))
		}
		streamsMu.Unlock()
		wg.Wait()
	}()

	for {
		raw, err := ws.Recv()
		if err != nil {
			return
		}
		frame, err := DecodeFrame(raw, s.cfg.maxMessageBytes+64*1024)
		if err != nil {
			closeWS(ws, 1002, "invalid tunnel frame")
			return
		}

		switch frame.Type {
		case FramePing:
			_ = sendFrame(Frame{StreamID: frame.StreamID, Type: FramePong, Payload: frame.Payload})

		case FramePong:
			// Keepalive pong received.

		case FrameOpen:
			if frame.StreamID == 0 {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    InvalidArgument,
					Message: "invalid stream id",
				})
				continue
			}
			open, err := DecodeOpenPayload(frame.Payload)
			if err != nil || !isValidFullMethod(open.Method) {
				msg := "invalid gRPC method name"
				if err != nil {
					msg = "invalid open payload"
				}
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    InvalidArgument,
					Message: msg,
				})
				continue
			}

			if tp, retired := s.cfg.retireTrailers(connCtx, open); retired {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, tp)
				continue
			}

			s.mu.RLock()
			mh := s.handlers[open.Method]
			interceptors := make([]Interceptor, len(s.interceptors))
			copy(interceptors, s.interceptors)
			s.mu.RUnlock()

			if mh == nil {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    Unimplemented,
					Message: "unimplemented method: " + open.Method,
				})
				continue
			}

			streamCtx := connCtx
			var cancel context.CancelFunc
			if open.DeadlineMs > 0 {
				streamCtx, cancel = context.WithTimeout(streamCtx, clampTimeoutMs(open.DeadlineMs))
			} else {
				streamCtx, cancel = context.WithCancel(streamCtx)
			}
			if len(open.Metadata) > 0 {
				streamCtx = WithIncomingMetadata(streamCtx, open.Metadata)
			}
			streamCtx, trailerH := withTrailerHolder(streamCtx)

			ss := &serverStream{
				id:               frame.StreamID,
				ctx:              streamCtx,
				cancel:           cancel,
				trailers:         trailerH,
				maxMessageBytes:  s.cfg.maxMessageBytes,
				maxQueueBytes:    s.cfg.maxStreamQueueBytes,
				budget:           s.cfg.queueBudget,
				socketBudget:     socketBudget,
				allowMultiple:    mh.info.IsClientStream,
				delivery:         s.cfg.delivery.guard(mh.info),
				onDeliveryDenied: retire,
				compress:         s.cfg.compress,
				sendFrame:        sendFrame,
				notifyCh:         make(chan struct{}, 1),
			}

			streamsMu.Lock()
			if _, dup := streams[frame.StreamID]; dup {
				streamsMu.Unlock()
				cancel()
				_ = sendFrame(Frame{
					StreamID: frame.StreamID,
					Type:     FrameReset,
					Payload:  EncodeResetPayload(InvalidArgument),
				})
				continue
			}
			if s.cfg.maxConcurrentStreams > 0 && len(streams) >= s.cfg.maxConcurrentStreams {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    ResourceExhausted,
					Message: "max concurrent streams exceeded",
				})
				continue
			}
			if !s.drain.beginStream(dc) {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    Unavailable,
					Message: "server draining",
				})
				continue
			}
			streams[frame.StreamID] = ss
			streamsMu.Unlock()

			wg.Add(1)
			go func(id uint32, entry *methodEntry, st *serverStream, ics []Interceptor) {
				defer wg.Done()
				defer s.drain.endStream(dc)
				defer st.cancel()
				// Messages the handler never read (a rejected or abandoned stream) still
				// hold shared QueueBudget bytes; return them when the stream ends.
				defer st.releaseQueue()
				defer func() {
					streamsMu.Lock()
					delete(streams, id)
					streamsMu.Unlock()
				}()
				defer func() {
					if rec := recover(); rec != nil {
						if s.cfg.errorLogger != nil {
							s.cfg.errorLogger(entry.info.FullMethod, fmt.Errorf("panic recovered: %v", rec))
						}
						if !st.resetByPeer.Load() {
							_ = sendTrailersFrame(sendFrame, id, TrailersPayload{
								Code:     Internal,
								Message:  "internal server error",
								Trailers: st.trailers.snapshot(),
							})
						}
					}
				}()

				exec := Handler(func(execCtx context.Context) error {
					return entry.run(execCtx, st)
				})
				for i := len(ics) - 1; i >= 0; i-- {
					ic := ics[i]
					next := exec
					info := entry.info
					exec = func(execCtx context.Context) error {
						return ic(execCtx, &info, next)
					}
				}

				runErr := exec(st.ctx)
				if st.resetByPeer.Load() {
					return
				}

				tp := TrailersPayload{
					Code:     OK,
					Trailers: st.trailers.snapshot(),
				}
				if abortErr := st.getAbortErr(); abortErr != nil {
					tp.Code = abortErr.Code
					tp.Message = abortErr.Message
				} else if runErr != nil {
					status, isStatus := FromError(runErr)
					if isStatus {
						tp.Code = status.Code
						tp.Message = status.Message
						tp.Trailers = mergeMetadata(tp.Trailers, status.Trailers)
					} else {
						if s.cfg.errorLogger != nil {
							s.cfg.errorLogger(entry.info.FullMethod, runErr)
						}
						code := status.Code
						if code == Unknown || code == OK {
							code = Internal
						}
						tp.Code = code
						tp.Message = sanitizedStatusMessage(code)
					}
				}
				_ = sendTrailersFrame(sendFrame, id, tp)
			}(frame.StreamID, mh, ss, interceptors)

		case FrameData:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				ss.enqueueData(frame.Payload)
			}

		case FrameHalfClose:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				ss.markHalfClosed()
			}

		case FrameReset:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				code := DecodeResetPayload(frame.Payload)
				ss.resetByPeer.Store(true)
				ss.cancelAndFail(NewStatus(code, "stream reset by client"))
			}
		}
	}
}

func sendTrailersFrame(sendFn func(Frame) error, streamID uint32, tp TrailersPayload) error {
	payload, err := EncodeTrailersPayload(tp)
	if err != nil {
		return err
	}
	return sendFn(Frame{
		StreamID: streamID,
		Type:     FrameTrailers,
		Payload:  payload,
	})
}

type serverStream struct {
	id               uint32
	ctx              context.Context
	cancel           context.CancelFunc
	trailers         *trailerHolder
	maxMessageBytes  int
	maxQueueBytes    int
	socketLimit      int
	budget           *QueueBudget
	socketBudget     *QueueBudget
	allowMultiple    bool
	delivery         *deliveryGuard
	onDeliveryDenied func()
	compress         bool
	sendFrame        func(Frame) error
	resetByPeer      atomic.Bool

	mu            sync.Mutex
	queue         [][]byte
	queuedBytes   int
	enqueuedCount int
	halfClosed    bool
	termErr       error
	abortErr      *Status
	notifyCh      chan struct{}
}

func (s *serverStream) notify() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *serverStream) getAbortErr() *Status {
	s.mu.Lock()
	err := s.abortErr
	s.mu.Unlock()
	return err
}

func (s *serverStream) enqueueData(payload []byte) {
	s.mu.Lock()
	if s.halfClosed || s.termErr != nil {
		s.mu.Unlock()
		return
	}
	if !s.allowMultiple && s.enqueuedCount >= 1 {
		st := NewStatus(InvalidArgument, "unexpected extra request message")
		s.termErr = st
		s.abortErr = st
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	if (s.maxQueueBytes > 0 && s.queuedBytes+len(payload) > s.maxQueueBytes) || !reserveBudgets(len(payload), s.socketBudget, s.budget) {
		st := NewStatus(ResourceExhausted, "stream receive queue exceeded limit")
		s.termErr = st
		s.abortErr = st
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	s.enqueuedCount++
	s.queuedBytes += len(payload)
	s.queue = append(s.queue, payload)
	s.mu.Unlock()
	s.notify()
}

func (s *serverStream) markHalfClosed() {
	s.mu.Lock()
	s.halfClosed = true
	s.mu.Unlock()
	s.notify()
}

func (s *serverStream) cancelAndFail(err error) {
	s.releaseQueue()
	s.mu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.mu.Unlock()
	s.cancel()
	s.notify()
}

func (s *serverStream) releaseQueue() {
	s.mu.Lock()
	n := s.queuedBytes
	s.queue = nil
	s.queuedBytes = 0
	s.mu.Unlock()
	releaseBudgets(n, s.socketBudget, s.budget)
}

func (s *serverStream) recvRaw() ([]byte, error) {
	for {
		s.mu.Lock()
		pending := len(s.queue) > 0
		s.mu.Unlock()
		if pending {
			if err := s.checkDelivery(); err != nil {
				return nil, err
			}
		}
		s.mu.Lock()
		if len(s.queue) > 0 {
			raw := s.queue[0]
			s.queue[0] = nil
			s.queue = s.queue[1:]
			s.queuedBytes -= len(raw)
			releaseBudgets(len(raw), s.socketBudget, s.budget)
			s.mu.Unlock()

			payload, _, _, err := DecodeLPM(raw, s.maxMessageBytes)
			if err != nil {
				return nil, err
			}
			return payload, nil
		}
		if s.termErr != nil {
			err := s.termErr
			s.mu.Unlock()
			return nil, err
		}
		if s.halfClosed {
			s.mu.Unlock()
			return nil, io.EOF
		}
		s.mu.Unlock()

		select {
		case <-s.notifyCh:
		case <-s.ctx.Done():
			st, _ := FromError(s.ctx.Err())
			return nil, st
		}
	}
}

func (s *serverStream) sendRaw(msg []byte) error {
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	if err := s.checkDelivery(); err != nil {
		return err
	}
	lpm, err := EncodeLPM(msg, s.compress)
	if err != nil {
		return err
	}
	if len(lpm)-lpmHeaderSize > s.maxMessageBytes {
		return errcode.New(errcode.RPCTooLarge, "grpcws: outbound message exceeds max bytes", nil)
	}
	return s.sendFrame(Frame{
		StreamID: s.id,
		Type:     FrameData,
		Payload:  lpm,
	})
}
