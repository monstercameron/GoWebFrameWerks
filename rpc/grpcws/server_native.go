//go:build !js || !wasm

package grpcws

import (
	"context"
	"math"
	"sync"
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
