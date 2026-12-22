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
	"maps"
	"net"
	"net/http"
	"slices"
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
// to ListenAndServeHTTP3, so a retry after a busy port binds again. A Listener
// serves one address at a time.
type Listener struct {
	tlsConfig *tls.Config
	idle      time.Duration
	maxBidi   int64
	maxUni    int64
	headerMax int
	readHdr   time.Duration
	logger    *slog.Logger
	onListen  func(net.Addr)

	up atomic.Bool

	mu     sync.Mutex
	run    *run // non-nil while ListenAndServeHTTP3 is running
	closed bool // set by Shutdown
}

// run is the state of one ListenAndServeHTTP3 call.
type run struct {
	srv *http3.Server
	// drained is closed by release once the socket may be torn down.
	drained chan struct{}
	release func()
	// done is closed after the socket has been closed.
	done chan struct{}

	mu    sync.Mutex
	conns map[*quic.Conn]struct{}
}

func (r *run) track(ctx context.Context, c *quic.Conn) context.Context {
	r.mu.Lock()
	r.conns[c] = struct{}{}
	r.mu.Unlock()
	context.AfterFunc(c.Context(), func() {
		r.mu.Lock()
		delete(r.conns, c)
		r.mu.Unlock()
	})
	return ctx
}

// closeConns closes every connection that is still open and returns once each
// has sent its CONNECTION_CLOSE. It does not wait for request handlers.
func (r *run) closeConns() {
	r.mu.Lock()
	conns := slices.Collect(maps.Keys(r.conns))
	r.mu.Unlock()
	for _, c := range conns {
		closeConn(c)
	}
}

func closeConn(c *quic.Conn) {
	_ = c.CloseWithError(quic.ApplicationErrorCode(http3.ErrCodeNoError), "")
}

// refuse closes each new connection to ln until the run is drained.
func (r *run) refuse(ln *quic.EarlyListener) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-r.drained
		cancel()
	}()
	for {
		c, err := ln.Accept(ctx)
		if err != nil {
			break
		}
		closeConn(c)
	}
	<-r.drained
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

// WithListenHook sets a function that is called with the bound address each
// time the UDP socket starts serving, which reports the port chosen for an
// address such as ":0". fn must not block and must not call Shutdown.
func WithListenHook(fn func(net.Addr)) Option {
	return func(l *Listener) { l.onListen = fn }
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
//
// It returns nil after a clean stop, once the socket is closed. After Shutdown
// that is when the drain has finished, not when it starts. Cancelling ctx is a
// hard stop that does not wait for requests; use Shutdown first to drain.
func (l *Listener) ListenAndServeHTTP3(ctx context.Context, addr string, handler http.Handler) error {
	if l.tlsConfig == nil {
		return errors.New("h3quic: TLS config is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	r := &run{
		drained: make(chan struct{}),
		done:    make(chan struct{}),
		conns:   make(map[*quic.Conn]struct{}),
	}
	r.release = sync.OnceFunc(func() { close(r.drained) })
	r.srv = &http3.Server{
		Handler:           handler,
		MaxHeaderBytes:    l.headerMax,
		ReadHeaderTimeout: l.readHdr,
		IdleTimeout:       l.idle,
		Logger:            l.logger,
		ConnContext:       r.track,
	}

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	if l.run != nil {
		l.mu.Unlock()
		return errors.New("h3quic: listener is already serving")
	}
	l.run = r
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.run = nil
		l.up.Store(false)
		l.mu.Unlock()
		close(r.done)
	}()

	// The socket, transport and QUIC listener are owned here rather than by
	// http3.Server: its Serve returns as soon as a graceful shutdown starts,
	// and all three must stay open until the requests in flight have finished.
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return fmt.Errorf("h3quic: bind udp %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()
	tr := &quic.Transport{Conn: conn}
	defer func() { _ = tr.Close() }()
	ln, err := tr.ListenEarly(http3.ConfigureTLSConfig(l.tlsConfig), &quic.Config{
		MaxIdleTimeout:        l.idle,
		MaxIncomingStreams:    l.maxBidi,
		MaxIncomingUniStreams: l.maxUni,
		Allow0RTT:             false,
	})
	if err != nil {
		return fmt.Errorf("h3quic: listen %s: %w", addr, err)
	}
	defer func() { _ = ln.Close() }()
	defer r.closeConns()

	l.mu.Lock()
	serving := !l.closed
	l.up.Store(serving)
	l.mu.Unlock()
	if serving && l.onListen != nil {
		l.onListen(conn.LocalAddr())
	}

	stop := context.AfterFunc(ctx, func() {
		r.release()
		_ = r.srv.Close() // blocks until every handler has returned
	})
	defer stop()

	if err := r.srv.ServeListener(ln); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("h3quic: serve %s: %w", addr, err)
	}
	r.refuse(ln)
	return nil
}

// Shutdown drains the listener: it sends GOAWAY on open connections, refuses
// new connections and requests, and waits for the requests in flight,
// streaming responses included, to finish. When ctx is done first, it closes
// the remaining connections and returns ctx.Err() without waiting for handlers
// that are still running. In both cases the UDP port is free on return.
//
// Once it is called, ListenAndServeHTTP3 does not bind again. It returns nil
// if the listener is not serving, and may be called more than once. Do not
// call it from a request handler, which it would wait for.
//
// A connection stays open until the client closes it, as HTTP/3 clients do
// after GOAWAY once their responses have arrived. A client that keeps its
// connection open makes Shutdown wait for ctx.
func (l *Listener) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	l.mu.Lock()
	l.closed = true
	l.up.Store(false)
	r := l.run
	l.mu.Unlock()
	if r == nil {
		return nil
	}

	drain := make(chan error, 1)
	// srv.Shutdown waits for handlers even after ctx is done, so wait for it
	// separately. Its goroutine ends when the last handler returns.
	go func() { drain <- r.srv.Shutdown(ctx) }()
	var err error
	select {
	case err = <-drain:
	case <-ctx.Done():
		err = ctx.Err()
	}
	r.release()
	<-r.done
	return err
}

// Up reports whether the UDP socket is bound and accepting requests. It is
// false from the moment Shutdown is called.
func (l *Listener) Up() bool {
	return l.up.Load()
}
