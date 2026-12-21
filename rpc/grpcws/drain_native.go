//go:build !js || !wasm

package grpcws

import (
	"context"
	"net/http"
	"sync"
)

// Drainer is implemented by the handlers in this package that own WebSocket
// connections: *Server and *UpstreamProxy.
//
// http.Server.Shutdown does not wait for hijacked connections, and an HTTP/2
// Extended CONNECT stream may outlive request admission. A host that serves a
// Drainer must drain it itself. Call Drain first, or alongside
// Shutdown, and give it a context whose deadline is the grace period for
// active calls. Drain never closes listeners and never touches state the host
// owns, such as databases.
type Drainer interface {
	// Drain stops accepting upgrades and new logical streams, lets active calls
	// finish until ctx ends, then cancels the rest, closes the sockets and
	// joins every goroutine the handler started. It returns nil when all calls
	// finished in time and ctx.Err() when it had to cancel work. Repeated and
	// concurrent calls are safe.
	Drain(ctx context.Context) error
}

// drainState tracks the connections and active logical streams of one handler
// instance. The zero value is ready to use. Lock order: mu is a leaf lock;
// nothing else is acquired while holding it except wsConn.Close after the
// lock is released.
type drainState struct {
	mu       sync.Mutex
	draining bool
	conns    map[wsConn]*drainConn
	done     chan struct{} // closed when draining and no connection is left
	doneShut bool
}

type drainConn struct {
	ws      wsConn
	streams int
}

// admit registers ws unless the instance is draining. It is checked after the
// upgrade so a handshake racing Drain cannot slip in.
func (d *drainState) admit(ws wsConn) (*drainConn, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.draining {
		return nil, false
	}
	if d.conns == nil {
		d.conns = make(map[wsConn]*drainConn)
	}
	c := &drainConn{ws: ws}
	d.conns[ws] = c
	return c, true
}

// isDraining reports whether new upgrades must be refused.
func (d *drainState) isDraining() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining
}

// release unregisters c once its handler has joined its workers.
func (d *drainState) release(c *drainConn) {
	d.mu.Lock()
	delete(d.conns, c.ws)
	d.signalLocked()
	d.mu.Unlock()
}

// beginStream counts one logical stream, or refuses it while draining. The
// flag and the counter change under one lock, so a stream is either counted
// before Drain looks at the connection or refused.
func (d *drainState) beginStream(c *drainConn) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.draining {
		return false
	}
	c.streams++
	return true
}

// endStream uncounts a stream. The last stream of a draining connection closes
// it, so an idle connection does not hold Drain until the deadline.
func (d *drainState) endStream(c *drainConn) {
	d.mu.Lock()
	c.streams--
	idle := d.draining && c.streams == 0
	d.mu.Unlock()
	if idle {
		_ = c.ws.Close()
	}
}

func (d *drainState) signalLocked() {
	if d.draining && len(d.conns) == 0 && d.done != nil && !d.doneShut {
		d.doneShut = true
		close(d.done)
	}
}

// drain implements Drainer.Drain.
func (d *drainState) drain(ctx context.Context) error {
	d.mu.Lock()
	d.draining = true
	if d.done == nil {
		d.done = make(chan struct{})
	}
	done := d.done
	d.signalLocked()
	var idle []wsConn
	for ws, c := range d.conns {
		if c.streams == 0 {
			idle = append(idle, ws)
		}
	}
	d.mu.Unlock()

	for _, ws := range idle {
		_ = ws.Close()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}

	d.mu.Lock()
	all := make([]wsConn, 0, len(d.conns))
	for ws := range d.conns {
		all = append(all, ws)
	}
	d.mu.Unlock()
	for _, ws := range all {
		_ = ws.Close()
	}
	// Closing a socket unblocks Recv and cancels the connection context, so
	// handlers that honour their context return and the handler joins them.
	<-done
	return ctx.Err()
}

// Drain makes s refuse new upgrades and new logical streams (they get
// Unavailable), lets active calls finish until ctx ends, then closes every
// connection, which cancels the remaining handlers, and waits until the
// connection goroutines have joined. Idle connections close at once.
//
// Order against the host's HTTP shutdown: http.Server.Shutdown does not wait
// for hijacked connections, so call Drain before it, or in parallel with it,
// and mark the instance unready first so the load balancer stops sending new
// work. A handler that ignores its context delays the return of Drain.
func (s *Server) Drain(ctx context.Context) error {
	if s == nil {
		return nil
	}
	return s.drain.drain(ctx)
}

// Drain has the same semantics as Server.Drain for the upstream tunnel:
// remaining upstream HTTP/2 calls are cancelled when ctx ends. See Drainer.
func (p *UpstreamProxy) Drain(ctx context.Context) error {
	if p == nil {
		return nil
	}
	return p.drain.drain(ctx)
}

// NewDrainableUpstreamProxy is NewUpstreamProxy with the concrete type, so the
// host can call Drain. The returned value is also an http.Handler.
func NewDrainableUpstreamProxy(targetBaseURL string, httpClient *http.Client, opts ...ServerOption) *UpstreamProxy {
	return NewUpstreamProxy(targetBaseURL, httpClient, opts...).(*UpstreamProxy)
}
