//go:build !js || !wasm

package grpcws

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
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
