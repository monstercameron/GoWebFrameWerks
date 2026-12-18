//go:build !js || !wasm

package workers

import (
	"context"
	"sync"
)

type channelEndpoint struct {
	mu      sync.Mutex
	onMsg   func([]byte)
	onErr   func(error)
	closed  bool
	peer    *channelEndpoint
	ctxDone <-chan struct{}
}

// MessagePort represents an in-memory loopback MessagePort on non-Wasm targets.
type MessagePort struct {
	ep        *channelEndpoint
	stopAfter func() bool
}

// Worker represents an in-memory mock Dedicated Worker on non-Wasm targets.
type Worker struct {
	ep        *channelEndpoint
	peer      *channelEndpoint
	stopAfter func() bool
}

// SharedWorker represents an in-memory mock SharedWorker on non-Wasm targets.
type SharedWorker struct {
	mu        sync.Mutex
	port      *MessagePort
	stopAfter func() bool
}

// IsWorkerScope always returns false on non-Wasm targets.
func IsWorkerScope() bool {
	return false
}

// SelfPort returns ErrUnsupported on non-Wasm targets.
func SelfPort(ctx context.Context) (*MessagePort, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrUnsupported
}

// Spawn creates a standalone in-memory loopback Worker on non-Wasm targets.
// Messages posted to it are echoed to its own OnMessage handler unless paired
// via NewMockWorkerPair.
func Spawn(ctx context.Context, scriptURL string, _ Options) (*Worker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateScriptURL(scriptURL); err != nil {
		return nil, err
	}
	ep := &channelEndpoint{ctxDone: ctx.Done()}
	ep.peer = ep
	w := &Worker{ep: ep, peer: ep}
	w.ep.mu.Lock()
	w.stopAfter = context.AfterFunc(ctx, w.Terminate)
	w.ep.mu.Unlock()
	return w, nil
}

// SpawnShared creates an in-memory loopback SharedWorker on non-Wasm targets.
func SpawnShared(ctx context.Context, scriptURL string, _ string) (*SharedWorker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateScriptURL(scriptURL); err != nil {
		return nil, err
	}
	ep := &channelEndpoint{ctxDone: ctx.Done()}
	ep.peer = ep
	p := &MessagePort{ep: ep}
	sw := &SharedWorker{port: p}
	sw.mu.Lock()
	sw.stopAfter = context.AfterFunc(ctx, sw.Close)
	sw.mu.Unlock()
	return sw, nil
}

// NewMockWorkerPair creates a connected in-memory Worker and MessagePort pair
// for deterministic native unit testing without goroutines.
func NewMockWorkerPair() (*Worker, *MessagePort) {
	a := &channelEndpoint{}
	b := &channelEndpoint{}
	a.peer = b
	b.peer = a
	return &Worker{ep: a, peer: b}, &MessagePort{ep: b}
}

// Post delivers payload to the paired endpoint. When transfer is false, payload
// is copied so caller mutations do not affect the receiver.
func (w *Worker) Post(payload []byte, transfer bool) error {
	return postToPeer(w.ep, payload, transfer)
}

// OnMessage registers fn to receive incoming byte payloads.
func (w *Worker) OnMessage(fn func([]byte)) {
	w.ep.mu.Lock()
	if !w.ep.closed {
		w.ep.onMsg = fn
	}
	w.ep.mu.Unlock()
}

// OnError registers fn to receive error notifications.
func (w *Worker) OnError(fn func(error)) {
	w.ep.mu.Lock()
	if !w.ep.closed {
		w.ep.onErr = fn
	}
	w.ep.mu.Unlock()
}

// Terminate closes the Worker and clears registered handlers.
func (w *Worker) Terminate() {
	w.ep.mu.Lock()
	stop := w.stopAfter
	w.stopAfter = nil
	w.ep.mu.Unlock()
	if stop != nil {
		stop()
	}
	closeEndpoint(w.ep)
}

// Port returns the SharedWorker's MessagePort.
func (s *SharedWorker) Port() *MessagePort {
	return s.port
}

// OnError registers fn to receive error notifications.
func (s *SharedWorker) OnError(fn func(error)) {
	s.port.OnError(fn)
}

// Close closes the SharedWorker's MessagePort.
func (s *SharedWorker) Close() {
	s.mu.Lock()
	stop := s.stopAfter
	s.stopAfter = nil
	port := s.port
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	if port != nil {
		port.Close()
	}
}

// Start is a no-op on non-Wasm targets because delivery is immediate.
func (p *MessagePort) Start() {}

// Post delivers payload to the paired endpoint.
func (p *MessagePort) Post(payload []byte, transfer bool) error {
	return postToPeer(p.ep, payload, transfer)
}

// OnMessage registers fn to receive incoming byte payloads.
func (p *MessagePort) OnMessage(fn func([]byte)) {
	p.ep.mu.Lock()
	if !p.ep.closed {
		p.ep.onMsg = fn
	}
	p.ep.mu.Unlock()
}

// OnError registers fn to receive error notifications.
func (p *MessagePort) OnError(fn func(error)) {
	p.ep.mu.Lock()
	if !p.ep.closed {
		p.ep.onErr = fn
	}
	p.ep.mu.Unlock()
}

// Close closes the MessagePort and clears registered handlers.
func (p *MessagePort) Close() {
	p.ep.mu.Lock()
	stop := p.stopAfter
	p.stopAfter = nil
	p.ep.mu.Unlock()
	if stop != nil {
		stop()
	}
	closeEndpoint(p.ep)
}

// EmitError injects an error into the endpoint's OnError handler for testing.
func (p *MessagePort) EmitError(err error) {
	p.ep.mu.Lock()
	closed := p.ep.closed
	fn := p.ep.onErr
	p.ep.mu.Unlock()
	if !closed && fn != nil && err != nil {
		fn(err)
	}
}

func postToPeer(src *channelEndpoint, payload []byte, transfer bool) error {
	if src.ctxDone != nil {
		select {
		case <-src.ctxDone:
			closeEndpoint(src)
			return ErrClosed
		default:
		}
	}
	src.mu.Lock()
	srcClosed := src.closed
	peer := src.peer
	src.mu.Unlock()
	if srcClosed || peer == nil {
		return ErrClosed
	}

	peer.mu.Lock()
	peerClosed := peer.closed
	handler := peer.onMsg
	peer.mu.Unlock()
	if peerClosed {
		return ErrClosed
	}
	if handler == nil {
		return nil
	}

	msg := payload
	if !transfer && payload != nil {
		msg = make([]byte, len(payload))
		copy(msg, payload)
	}
	handler(msg)
	return nil
}

func closeEndpoint(ep *channelEndpoint) {
	ep.mu.Lock()
	ep.closed = true
	ep.onMsg = nil
	ep.onErr = nil
	ep.mu.Unlock()
}
