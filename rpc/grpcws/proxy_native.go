//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// UpstreamProxy is the http.Handler built by NewUpstreamProxy. It also
// implements Drainer; see NewDrainableUpstreamProxy.
type UpstreamProxy struct {
	targetBase string
	routes     map[string]string
	strict     bool
	admit      ProxyAdmission
	complete   ProxyCompletion
	httpClient *http.Client
	cfg        serverConfig
	drain      drainState
}

// NewUpstreamProxy returns an http.Handler that accepts grpc-ws.v1 WebSocket
// tunnels and forwards each multiplexed stream over HTTP/2 (Content-Type:
// application/grpc) to targetBaseURL, streaming 5-byte LPM payloads and
// Grpc-Status/Grpc-Message trailers bidirectionally.
//
// When httpClient is nil, a default HTTP/2 client supporting both TLS HTTP/2 and
// unencrypted HTTP/2 (h2c) via http.Protocols is used.
func NewUpstreamProxy(targetBaseURL string, httpClient *http.Client, opts ...ServerOption) http.Handler {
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
	if httpClient == nil {
		var protos http.Protocols
		protos.SetHTTP2(true)
		protos.SetUnencryptedHTTP2(true)
		httpClient = &http.Client{
			Transport: &http.Transport{
				Protocols: &protos,
			},
		}
	}
	return &UpstreamProxy{
		targetBase: strings.TrimRight(targetBaseURL, "/"),
		httpClient: httpClient,
		cfg:        cfg,
	}
}

// ProxyCall describes one logical upstream call. Metadata is copied from the
// OPEN frame; callbacks run outside the stream registry lock.
type ProxyCall struct {
	FullMethod string
	Metadata   Metadata
	Deadline   time.Time
}

// ProxyResult is the single terminal observation for an admitted or rejected call.
type ProxyResult struct {
	Code Code
}

// ProxyAdmission decides whether a logical call may start upstream work.
type ProxyAdmission func(context.Context, ProxyCall) error

// ProxyCompletion observes the single terminal result of a logical call.
type ProxyCompletion func(context.Context, ProxyCall, ProxyResult)

// ProxyOption configures routed and instrumented upstream proxies.
type ProxyOption func(*proxyConfig)

type proxyConfig struct {
	routes   map[string]string
	strict   bool
	admit    ProxyAdmission
	complete ProxyCompletion
	server   []ServerOption
}

// WithProxyRoutes maps full RPC method names to startup-approved base URLs.
// In strict mode, methods absent from routes are rejected before dialing.
func WithProxyRoutes(routes map[string]string, strict bool) ProxyOption {
	return func(c *proxyConfig) {
		c.routes = make(map[string]string, len(routes))
		for method, target := range routes {
			c.routes[method] = strings.TrimRight(target, "/")
		}
		c.strict = strict
	}
}

// WithProxyAdmission installs per-call admission and terminal callbacks. The
// completion callback runs once after admission, including local rejection.
func WithProxyAdmission(admit ProxyAdmission, complete ProxyCompletion) ProxyOption {
	return func(c *proxyConfig) { c.admit, c.complete = admit, complete }
}

// WithProxyServerOptions passes server options to a routed proxy, so strict
// routes, per-OPEN admission and completion compose with the settings
// NewUpstreamProxy takes. Options from several calls apply in order.
//
// These options take effect on the routed proxy: WithAllowedOrigins,
// WithRequireOrigin, WithServerMaxMessageBytes, WithMaxConcurrentStreams,
// WithMaxStreamQueueBytes, WithMaxSocketQueueBytes, WithQueueBudget,
// WithErrorLogger, WithDeliveryCheck and WithBuildPolicy. WithServerCompression
// has no effect because the proxy forwards each length-prefixed message as it
// received it. The options only add limits or checks: a denied OPEN still makes
// no upstream dial, and the delivery check runs after admission.
func WithProxyServerOptions(opts ...ServerOption) ProxyOption {
	return func(c *proxyConfig) { c.server = append(c.server, opts...) }
}

// NewRoutedUpstreamProxy constructs a proxy with method routing and per-call hooks.
func NewRoutedUpstreamProxy(targetBaseURL string, httpClient *http.Client, opts ...ProxyOption) http.Handler {
	cfg := proxyConfig{}
	for _, option := range opts {
		if option != nil {
			option(&cfg)
		}
	}
	p := newUpstreamProxy(targetBaseURL, httpClient, cfg.server...)
	p.routes, p.strict, p.admit, p.complete = cfg.routes, cfg.strict, cfg.admit, cfg.complete
	return p
}

func newUpstreamProxy(targetBaseURL string, httpClient *http.Client, opts ...ServerOption) *UpstreamProxy {
	return NewUpstreamProxy(targetBaseURL, httpClient, opts...).(*UpstreamProxy)
}

// ServeHTTP upgrades a grpc-ws.v1 tunnel and proxies its streams upstream until
// the connection closes or the proxy is drained.
func (p *UpstreamProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.drain.isDraining() {
		http.Error(w, "server draining", http.StatusServiceUnavailable)
		return
	}
	ws, err := acceptWebSocketPeer(w, r, p.cfg.allowedOrigins, p.cfg.requireOrigin, p.cfg.resolvedPeer, p.cfg.maxMessageBytes+64*1024)
	if err != nil {
		return
	}
	dc, ok := p.drain.admit(ws)
	if !ok {
		_ = ws.Close()
		return
	}
	defer p.drain.release(dc)
	defer func() { _ = ws.Close() }()

	connCtx, connCancel := context.WithCancel(r.Context())
	defer connCancel()
	retire := retireOnDenial(p.cfg.closeOnDeliveryDenial, connCancel, ws)

	var (
		writeMu   sync.Mutex
		streamsMu sync.Mutex
		streams   = make(map[uint32]*proxyStream)
		wg        sync.WaitGroup
	)
	socketBudget := NewQueueBudget(p.cfg.maxSocketQueueBytes)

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
		for _, ps := range streams {
			ps.cancelAndClose(context.Canceled)
		}
		streamsMu.Unlock()
		wg.Wait()
	}()

	for {
		raw, err := ws.Recv()
		if err != nil {
			return
		}
		frame, err := DecodeFrame(raw, p.cfg.maxMessageBytes+64*1024)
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

			if tp, retired := p.cfg.retireTrailers(connCtx, open); retired {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, tp)
				continue
			}

			streamCtx := connCtx
			var cancel context.CancelFunc
			if open.DeadlineMs > 0 {
				streamCtx, cancel = context.WithTimeout(streamCtx, clampTimeoutMs(open.DeadlineMs))
			} else {
				streamCtx, cancel = context.WithCancel(streamCtx)
			}

			ps := &proxyStream{
				id:               frame.StreamID,
				ctx:              streamCtx,
				cancel:           cancel,
				maxQueueBytes:    p.cfg.maxStreamQueueBytes,
				socketLimit:      p.cfg.maxSocketQueueBytes,
				budget:           p.cfg.queueBudget,
				socketBudget:     socketBudget,
				notifyCh:         make(chan struct{}, 1),
				onDeliveryDenied: retire,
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
			if p.cfg.maxConcurrentStreams > 0 && len(streams) >= p.cfg.maxConcurrentStreams {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    ResourceExhausted,
					Message: "max concurrent streams exceeded",
				})
				continue
			}
			if !p.drain.beginStream(dc) {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    Unavailable,
					Message: "server draining",
				})
				continue
			}
			streams[frame.StreamID] = ps
			streamsMu.Unlock()

			wg.Add(1)
			go func(id uint32, op OpenPayload, st *proxyStream) {
				defer wg.Done()
				defer p.drain.endStream(dc)
				defer st.cancel()
				defer func() { _ = st.Close() }()
				defer func() {
					streamsMu.Lock()
					delete(streams, id)
					streamsMu.Unlock()
				}()

				p.forwardStream(st, op, sendFrame)
			}(frame.StreamID, open, ps)

		case FrameData:
			streamsMu.Lock()
			ps := streams[frame.StreamID]
			streamsMu.Unlock()
			if ps != nil {
				ps.enqueue(frame.Payload)
			}

		case FrameHalfClose:
			streamsMu.Lock()
			ps := streams[frame.StreamID]
			streamsMu.Unlock()
			if ps != nil {
				ps.markHalfClosed()
			}

		case FrameReset:
			streamsMu.Lock()
			ps := streams[frame.StreamID]
			streamsMu.Unlock()
			if ps != nil {
				ps.resetByPeer.Store(true)
				ps.cancelAndClose(context.Canceled)
			}
		}
	}
}

func (p *UpstreamProxy) forwardStream(ps *proxyStream, open OpenPayload, sendFrame func(Frame) error) {
	call := ProxyCall{FullMethod: open.Method, Metadata: open.Metadata.Clone()}
	if open.DeadlineMs > 0 {
		call.Deadline = time.Now().Add(clampTimeoutMs(open.DeadlineMs))
	}
	result := ProxyResult{Code: Unknown}
	rawSend := sendFrame
	defer func() {
		if p.complete != nil {
			p.complete(ps.ctx, call, result)
		}
	}()
	terminalSend := func(f Frame) error {
		if f.Type == FrameTrailers {
			if tp, err := DecodeTrailersPayload(f.Payload); err == nil {
				result.Code = tp.Code
			}
		}
		return rawSend(f)
	}
	sendFrame = terminalSend
	if !isValidFullMethod(open.Method) {
		if !ps.resetByPeer.Load() {
			result.Code = InvalidArgument
			_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{
				Code:    InvalidArgument,
				Message: "invalid gRPC method name",
			})
		}
		return
	}
	targetBase, ok := p.routes[open.Method]
	if !ok {
		if p.strict {
			result.Code = Unimplemented
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{Code: Unimplemented, Message: "unimplemented method"})
			}
			return
		}
		targetBase = p.targetBase
	}
	if p.admit != nil {
		if err := p.admit(ps.ctx, call); err != nil {
			st, valid := FromError(err)
			if !valid || st.Code == OK {
				st = NewStatus(PermissionDenied, "call rejected")
			}
			result.Code = st.Code
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{Code: st.Code, Message: st.Message})
			}
			return
		}
	}
	ps.delivery = p.cfg.delivery.guard(StreamInfo{FullMethod: open.Method})
	ps.md = call.Metadata
	targetURL := targetBase + open.Method
	req, err := http.NewRequestWithContext(ps.ctx, http.MethodPost, targetURL, ps)
	if err != nil {
		if p.cfg.errorLogger != nil {
			p.cfg.errorLogger(open.Method, err)
		}
		if !ps.resetByPeer.Load() {
			_ = sendTrailersFrame(terminalSend, ps.id, TrailersPayload{
				Code:    InvalidArgument,
				Message: "invalid request",
			})
		}
		return
	}

	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")
	req.Header.Set("Grpc-Accept-Encoding", "gzip")
	if open.DeadlineMs > 0 {
		dl := open.DeadlineMs
		if dl > maxDeadlineMs {
			dl = maxDeadlineMs
		}
		req.Header.Set("Grpc-Timeout", strconv.FormatInt(dl, 10)+"m")
	}
	for k, vals := range open.Metadata {
		lk := toLowerASCII(k)
		if isReservedGRPCHeader(lk) {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		if !ps.resetByPeer.Load() {
			if abortErr := ps.getAbortErr(); abortErr != nil {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    abortErr.Code,
					Message: abortErr.Message,
				})
				return
			}
			if tp, ended := ps.contextTrailers(err); ended {
				_ = sendTrailersFrame(sendFrame, ps.id, tp)
				return
			}
			if p.cfg.errorLogger != nil {
				p.cfg.errorLogger(open.Method, err)
			}
			st, isStatus := FromError(err)
			if isStatus {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    st.Code,
					Message: st.Message,
				})
				return
			}
			code := st.Code
			if code == Unknown || code == OK {
				code = Unavailable
			}
			_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
				Code:    code,
				Message: sanitizedStatusMessage(code),
			})
		}
		return
	}
	defer func() { _ = resp.Body.Close() }()
	// The HTTP/2 transport does not notice a canceled context while the request
	// body is blocked on flow control after the response started, so a stalled
	// stream rejected by its queue budget would never unwind. Closing the body
	// resets the upstream stream and wakes the reads below.
	stopClose := context.AfterFunc(ps.ctx, func() { _ = resp.Body.Close() })
	defer stopClose()

	if resp.StatusCode != http.StatusOK && !strings.HasPrefix(toLowerASCII(resp.Header.Get("Content-Type")), "application/grpc") {
		if !ps.resetByPeer.Load() {
			tp := extractUpstreamTrailers(resp)
			_ = sendTrailersFrame(sendFrame, ps.id, tp)
		}
		return
	}

	var hdr [lpmHeaderSize]byte
	for {
		_, err := io.ReadFull(resp.Body, hdr[:])
		if err == io.EOF {
			break
		}
		if err != nil {
			if !ps.resetByPeer.Load() {
				if abortErr := ps.getAbortErr(); abortErr != nil {
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    abortErr.Code,
						Message: abortErr.Message,
					})
					return
				}
				if tp, ended := ps.contextTrailers(err); ended {
					_ = sendTrailersFrame(sendFrame, ps.id, tp)
					return
				}
				if p.cfg.errorLogger != nil {
					p.cfg.errorLogger(open.Method, err)
				}
				st, isStatus := FromError(err)
				if isStatus {
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    st.Code,
						Message: st.Message,
					})
					return
				}
				code := st.Code
				if code == Unknown || code == OK {
					code = Internal
				}
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    code,
					Message: sanitizedStatusMessage(code),
				})
			}
			return
		}
		msgLen := uint32BE(hdr[1:5])
		if uint64(msgLen) > uint64(p.cfg.maxMessageBytes) {
			if !ps.resetByPeer.Load() {
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
					Code:    ResourceExhausted,
					Message: "upstream LPM exceeds max message bytes",
				})
			}
			return
		}
		lpm := make([]byte, lpmHeaderSize+int(msgLen))
		copy(lpm[:lpmHeaderSize], hdr[:])
		if msgLen > 0 {
			if _, err := io.ReadFull(resp.Body, lpm[lpmHeaderSize:]); err != nil {
				if !ps.resetByPeer.Load() {
					if abortErr := ps.getAbortErr(); abortErr != nil {
						_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
							Code:    abortErr.Code,
							Message: abortErr.Message,
						})
						return
					}
					if tp, ended := ps.contextTrailers(err); ended {
						_ = sendTrailersFrame(sendFrame, ps.id, tp)
						return
					}
					if p.cfg.errorLogger != nil {
						p.cfg.errorLogger(open.Method, err)
					}
					_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
						Code:    Internal,
						Message: "internal server error",
					})
				}
				return
			}
		}
		if err := ps.checkDelivery(); err != nil {
			if !ps.resetByPeer.Load() {
				st, _ := FromError(err)
				_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{Code: st.Code, Message: st.Message})
			}
			return
		}
		if err := sendFrame(Frame{
			StreamID: ps.id,
			Type:     FrameData,
			Payload:  lpm,
		}); err != nil {
			return
		}
	}

	if ps.resetByPeer.Load() {
		return
	}
	if abortErr := ps.getAbortErr(); abortErr != nil {
		_ = sendTrailersFrame(sendFrame, ps.id, TrailersPayload{
			Code:    abortErr.Code,
			Message: abortErr.Message,
		})
		return
	}

	tp := extractUpstreamTrailers(resp)
	// A deadline or cancel can end the upstream stream with a reset that reads
	// as a clean end without a status; report why the stream really ended.
	if tp.Code == Unavailable || tp.Code == Internal || tp.Code == Unknown {
		if ctp, ended := ps.contextTrailers(nil); ended {
			tp = ctp
		}
	}
	_ = sendTrailersFrame(sendFrame, ps.id, tp)
}

func extractUpstreamTrailers(resp *http.Response) TrailersPayload {
	statusStr := resp.Trailer.Get("Grpc-Status")
	if statusStr == "" {
		statusStr = resp.Header.Get("Grpc-Status")
	}
	msgStr := resp.Trailer.Get("Grpc-Message")
	if msgStr == "" {
		msgStr = resp.Header.Get("Grpc-Message")
	}
	if msgStr != "" {
		if unescaped, err := url.PathUnescape(msgStr); err == nil {
			msgStr = unescaped
		}
	}

	code := OK
	if statusStr != "" {
		if parsed, err := strconv.ParseUint(strings.TrimSpace(statusStr), 10, 32); err == nil {
			code = Code(parsed)
		} else {
			code = Unknown
		}
	} else if resp.StatusCode != http.StatusOK {
		code = CodeFromHTTPStatus(resp.StatusCode)
		if msgStr == "" {
			msgStr = http.StatusText(resp.StatusCode)
		}
	} else {
		code = Internal
		msgStr = errcode.New(errcode.RPCInternal, "grpcws: upstream response ended without grpc-status", nil).Error()
	}

	var trailers Metadata
	for k, vals := range resp.Trailer {
		lk := toLowerASCII(k)
		if lk == "grpc-status" || lk == "grpc-message" {
			continue
		}
		if trailers == nil {
			trailers = make(Metadata)
		}
		trailers.Append(lk, vals...)
	}
	// A trailers-only response (an error before any message) carries the status
	// and its metadata in the response headers, so no HTTP trailers arrive.
	if resp.Trailer.Get("Grpc-Status") == "" && resp.Header.Get("Grpc-Status") != "" {
		for k, vals := range resp.Header {
			lk := toLowerASCII(k)
			if lk == "grpc-status" || lk == "grpc-message" || lk == "date" || isReservedGRPCHeader(lk) || strings.HasPrefix(lk, "grpc-accept-") || lk == "grpc-encoding" {
				continue
			}
			if trailers == nil {
				trailers = make(Metadata)
			}
			trailers.Append(lk, vals...)
		}
	}

	return TrailersPayload{
		Code:     code,
		Message:  msgStr,
		Trailers: trailers,
	}
}

func isReservedGRPCHeader(lk string) bool {
	switch lk {
	case "content-type", "content-length", "host", "connection", "upgrade", "te", "transfer-encoding", "grpc-timeout":
		return true
	}
	return strings.HasPrefix(lk, ":")
}

type proxyStream struct {
	id            uint32
	ctx           context.Context
	cancel        context.CancelFunc
	maxQueueBytes int
	socketLimit   int
	budget        *QueueBudget
	socketBudget  *QueueBudget
	resetByPeer   atomic.Bool

	mu          sync.Mutex
	chunks      [][]byte
	cur         []byte
	queuedBytes int
	halfClosed  bool
	closed      bool
	termErr     error
	abortErr    *Status
	notifyCh    chan struct{}
	delivery    *deliveryGuard
	md          Metadata
	// onDeliveryDenied is nil unless the proxy retires its socket on denial.
	onDeliveryDenied func()
}

func (s *proxyStream) notify() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *proxyStream) getAbortErr() *Status {
	s.mu.Lock()
	err := s.abortErr
	s.mu.Unlock()
	return err
}

func (s *proxyStream) enqueue(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	s.mu.Lock()
	if s.halfClosed || s.closed || s.termErr != nil {
		s.mu.Unlock()
		return
	}
	if (s.maxQueueBytes > 0 && s.queuedBytes+len(chunk) > s.maxQueueBytes) || !reserveBudgets(len(chunk), s.socketBudget, s.budget) {
		st := NewStatus(ResourceExhausted, "stream receive queue exceeded limit")
		s.termErr = st
		s.abortErr = st
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	s.queuedBytes += len(chunk)
	s.chunks = append(s.chunks, chunk)
	s.mu.Unlock()
	s.notify()
}

func (s *proxyStream) markHalfClosed() {
	s.mu.Lock()
	s.halfClosed = true
	s.mu.Unlock()
	s.notify()
}

func (s *proxyStream) cancelAndClose(err error) {
	s.releaseQueue()
	s.mu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.notify()
}

func (s *proxyStream) releaseQueue() {
	s.mu.Lock()
	n := s.queuedBytes
	s.chunks = nil
	s.cur = nil
	s.queuedBytes = 0
	s.mu.Unlock()
	releaseBudgets(n, s.socketBudget, s.budget)
}

func (s *proxyStream) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		pending := len(s.cur) == 0 && len(s.chunks) > 0
		s.mu.Unlock()
		if pending {
			if err := s.checkDelivery(); err != nil {
				return 0, err
			}
		}
		s.mu.Lock()
		if len(s.cur) == 0 && len(s.chunks) > 0 {
			s.cur = s.chunks[0]
			s.chunks[0] = nil
			s.chunks = s.chunks[1:]
		}
		if len(s.cur) > 0 {
			n := copy(p, s.cur)
			s.cur = s.cur[n:]
			s.queuedBytes -= n
			releaseBudgets(n, s.socketBudget, s.budget)
			s.mu.Unlock()
			return n, nil
		}
		if s.termErr != nil {
			err := s.termErr
			s.mu.Unlock()
			return 0, err
		}
		if s.closed {
			s.mu.Unlock()
			return 0, io.ErrClosedPipe
		}
		if s.halfClosed {
			s.mu.Unlock()
			return 0, io.EOF
		}
		s.mu.Unlock()

		select {
		case <-s.notifyCh:
		case <-s.ctx.Done():
			return 0, s.ctx.Err()
		}
	}
}

func (s *proxyStream) Close() error {
	// A rejected stream keeps its retained chunks until now; return them so a
	// shared QueueBudget does not shrink for the life of the application.
	s.releaseQueue()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.notify()
	return nil
}
