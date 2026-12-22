// Package h3quic serves HTTP/3 for an app with quic-go. It is a separate
// module so that the root GoWebFrameWerks module stays standard library only.
//
// A Listener satisfies app.HTTP3Listener and also implements the optional
// app.HTTP3Shutdowner and app.HTTP3Liveness interfaces, so app.ShutdownHTTP3
// drains it and WithHTTP3AltSvc stops advertising it while it is down:
//
//	l := h3quic.New(tlsConfig)
//	go app.ListenAndServeHTTP3(ctx, ":443", handler, app.HTTP3Options{
//		Listener: l,
//		Retry:    &app.HTTP3RetryPolicy{},
//	})
package h3quic

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// Default QUIC and HTTP/3 limits. They bound what one unauthenticated client
// can make the server hold: idle connections are closed after
// DefaultIdleTimeout, streams and header blocks have fixed caps, and 0-RTT is
// off because early data can be replayed.
const (
	DefaultIdleTimeout       = 30 * time.Second
	DefaultMaxStreams        = 100
	DefaultMaxUniStreams     = 16
	DefaultMaxHeaderBytes    = 64 << 10
	DefaultReadHeaderTimeout = 10 * time.Second
)

// Listener serves HTTP/3 over one UDP socket. The socket is bound on each call
// to ListenAndServeHTTP3, so a retry after a busy port binds again.
type Listener struct {
	tlsConfig *tls.Config
	idle      time.Duration
	maxBidi   int64
	maxUni    int64
	headerMax int
	readHdr   time.Duration
	logger    *slog.Logger

	up atomic.Bool

	mu     sync.Mutex
	srv    *http3.Server
	closed bool
}

// Option configures a Listener.
type Option func(*Listener)

// WithIdleTimeout sets how long an idle QUIC connection stays open. Values
// <= 0 keep DefaultIdleTimeout.
func WithIdleTimeout(d time.Duration) Option {
	return func(l *Listener) {
		if d > 0 {
			l.idle = d
		}
	}
}

// WithMaxStreams sets the number of concurrent client-initiated bidirectional
// and unidirectional streams per connection. Values <= 0 keep the defaults.
func WithMaxStreams(bidi, uni int64) Option {
	return func(l *Listener) {
		if bidi > 0 {
			l.maxBidi = bidi
		}
		if uni > 0 {
			l.maxUni = uni
		}
	}
}

// WithMaxHeaderBytes caps the size of a request header block. Values <= 0
// keep DefaultMaxHeaderBytes.
func WithMaxHeaderBytes(n int) Option {
	return func(l *Listener) {
		if n > 0 {
			l.headerMax = n
		}
	}
}

// WithLogger sets the logger for quic-go's debug output. nil disables it.
func WithLogger(lg *slog.Logger) Option {
	return func(l *Listener) { l.logger = lg }
}

// New returns a Listener that serves with tlsConfig. tlsConfig must carry at
// least one certificate. The ALPN protocol "h3" is added by quic-go.
func New(tlsConfig *tls.Config, opts ...Option) *Listener {
	l := &Listener{
		tlsConfig: tlsConfig,
		idle:      DefaultIdleTimeout,
		maxBidi:   DefaultMaxStreams,
		maxUni:    DefaultMaxUniStreams,
		headerMax: DefaultMaxHeaderBytes,
		readHdr:   DefaultReadHeaderTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

// ListenAndServeHTTP3 binds a UDP socket on addr and serves handler over
// HTTP/3 until ctx is done or Shutdown is called. A bind failure is returned
// without retrying, so callers can supervise it with app.HTTP3RetryPolicy.
// It returns nil after a clean stop.
func (l *Listener) ListenAndServeHTTP3(ctx context.Context, addr string, handler http.Handler) error {
	if l.tlsConfig == nil {
		return errors.New("h3quic: TLS config is required")
	}
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return fmt.Errorf("h3quic: bind udp %s: %w", addr, err)
	}
	// The server does not own a connection it was given, so close it here.
	defer func() { _ = conn.Close() }()

	srv := &http3.Server{
		Handler:           handler,
		TLSConfig:         l.tlsConfig.Clone(),
		MaxHeaderBytes:    l.headerMax,
		ReadHeaderTimeout: l.readHdr,
		IdleTimeout:       l.idle,
		Logger:            l.logger,
		QUICConfig: &quic.Config{
			MaxIdleTimeout:        l.idle,
			MaxIncomingStreams:    l.maxBidi,
			MaxIncomingUniStreams: l.maxUni,
			Allow0RTT:             false,
		},
	}

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.srv = srv
	l.mu.Unlock()

	l.up.Store(true)
	defer l.up.Store(false)

	// Cancelling ctx is a hard stop. Use Shutdown first to drain.
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()

	if err := srv.Serve(conn); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("h3quic: serve %s: %w", addr, err)
	}
	return nil
}

// Shutdown stops accepting new connections, sends GOAWAY, and waits for
// in-flight requests until ctx is done. Once it is called, ListenAndServeHTTP3
// does not bind again. It returns nil if the listener never started.
func (l *Listener) Shutdown(ctx context.Context) error {
	l.mu.Lock()
	l.closed = true
	srv := l.srv
	l.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// Up reports whether the UDP socket is bound and serving.
func (l *Listener) Up() bool {
	return l.up.Load()
}
