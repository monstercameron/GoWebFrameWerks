package grpcws

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

type clientConfig struct {
	maxMessageBytes int
	compress        bool
	reconnect       bool
	initialBackoff  time.Duration
	maxBackoff      time.Duration
	maxRetries      int
	pingInterval    time.Duration
	origin          string
	buildVersion    string
	extendedConnect bool
}

// WithBuildVersion adds the client build identifier to every OPEN frame so a
// server can retire calls carried by an already upgraded WebSocket. On js/wasm
// the default comes from the page's build hash.
func WithBuildVersion(version string) ClientOption {
	return func(c *clientConfig) { c.buildVersion = version }
}

// ClientOption configures a Client created by Dial.
type ClientOption func(*clientConfig)

// WithMaxMessageBytes sets the maximum per-message LPM payload size in bytes.
func WithMaxMessageBytes(n int) ClientOption {
	return func(c *clientConfig) {
		if n > 0 {
			c.maxMessageBytes = n
		}
	}
}

// WithCompression enables or disables gzip compression on outbound LPM frames.
func WithCompression(enabled bool) ClientOption {
	return func(c *clientConfig) {
		c.compress = enabled
	}
}

// WithReconnect enables automatic exponential-backoff reconnection when the
// underlying WebSocket connection drops unexpectedly.
func WithReconnect(initialBackoff, maxBackoff time.Duration, maxRetries int) ClientOption {
	return func(c *clientConfig) {
		c.reconnect = true
		if initialBackoff > 0 {
			c.initialBackoff = initialBackoff
		}
		if maxBackoff > 0 {
			c.maxBackoff = maxBackoff
		}
		if maxRetries > 0 {
			c.maxRetries = maxRetries
		}
	}
}

// WithPingInterval sets the periodic FramePing keepalive interval.
func WithPingInterval(d time.Duration) ClientOption {
	return func(c *clientConfig) {
		if d > 0 {
			c.pingInterval = d
		}
	}
}

// WithOrigin sets the HTTP Origin header sent on native WebSocket upgrades.
func WithOrigin(origin string) ClientOption {
	return func(c *clientConfig) {
		c.origin = origin
	}
}

// WithExtendedConnect selects RFC 8441 WebSockets over HTTP/2 for native
// clients. When disabled, Dial uses the existing HTTP/1.1 Upgrade transport.
// The option requires a Go 1.28 toolchain and an HTTP/2 server and intermediaries
// that advertise and support Extended CONNECT. It never falls back to HTTP/1.1.
func WithExtendedConnect(enabled bool) ClientOption {
	return func(c *clientConfig) { c.extendedConnect = enabled }
}

// Client multiplexes concurrent unary and streaming gRPC calls over a single
// persistent WebSocket connection.
type Client struct {
	wsURL string
	cfg   clientConfig

	nextStreamID atomic.Uint32

	mu           sync.Mutex
	conn         wsConn
	connReadyCh  chan struct{}
	reconnecting bool
	closed       bool
	streams      map[uint32]*clientStream
	retired      *ReloadRequiredError
	prompted     map[string]struct{}

	sendMu  sync.Mutex
	closeCh chan struct{}
	wg      sync.WaitGroup
}

// Dial connects to a grpcws WebSocket endpoint and starts the multiplex read loop.
func Dial(ctx context.Context, wsURL string, opts ...ClientOption) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateWSURL(wsURL); err != nil {
		return nil, err
	}

	cfg := clientConfig{
		maxMessageBytes: DefaultMaxMessageBytes,
		initialBackoff:  250 * time.Millisecond,
		maxBackoff:      30 * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxBackoff < cfg.initialBackoff {
		cfg.maxBackoff = cfg.initialBackoff
	}

	conn, err := dialWS(ctx, wsURL, dialOptions{
		origin:          cfg.origin,
		maxFrameBytes:   cfg.maxMessageBytes + 64*1024,
		extendedConnect: cfg.extendedConnect,
	})
	if err != nil {
		return nil, err
	}

	readyCh := make(chan struct{})
	close(readyCh)

	c := &Client{
		wsURL:       wsURL,
		cfg:         cfg,
		conn:        conn,
		connReadyCh: readyCh,
		streams:     make(map[uint32]*clientStream),
		closeCh:     make(chan struct{}),
	}

	c.wg.Add(1)
	go c.readLoop()

	if cfg.pingInterval > 0 {
		c.wg.Add(1)
		go c.pingLoop()
	}

	return c, nil
}
