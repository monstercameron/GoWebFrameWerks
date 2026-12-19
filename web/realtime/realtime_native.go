//go:build !js || !wasm

package realtime

import (
	"context"
	"sync"
	"time"
)

// WebSocketClient is an in-memory mock WebSocket client on non-Wasm targets
// supporting deterministic state transitions, backoff calculation, and message
// delivery without network I/O or sleeps.
type WebSocketClient struct {
	mu        sync.Mutex
	url       string
	opts      WebSocketOptions
	state     ConnState
	attempt   int
	onMsg     func([]byte)
	onState   func(ConnState)
	sent      [][]byte
	stopAfter func() bool
	closed    bool
}

// DialWebSocket creates a mock WebSocketClient in the Open state on non-Wasm targets.
func DialWebSocket(ctx context.Context, url string, opts WebSocketOptions) (*WebSocketClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateURL(url); err != nil {
		return nil, err
	}
	c := &WebSocketClient{
		url:   url,
		opts:  normalizeWSOptions(opts),
		state: Open,
	}
	c.stopAfter = context.AfterFunc(ctx, func() {
		_ = c.Close()
	})
	return c, nil
}

// Send records a binary frame on non-Wasm targets.
func (c *WebSocketClient) Send(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if c.state != Open {
		return ErrNotOpen
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	c.sent = append(c.sent, cp)
	return nil
}

// SendText records a UTF-8 text frame on non-Wasm targets.
func (c *WebSocketClient) SendText(ctx context.Context, text string) error {
	return c.Send(ctx, []byte(text))
}

// OnMessage registers fn to receive incoming frames.
func (c *WebSocketClient) OnMessage(fn func([]byte)) {
	c.mu.Lock()
	if !c.closed {
		c.onMsg = fn
	}
	c.mu.Unlock()
}

// OnStateChange registers fn to receive ConnState transitions.
func (c *WebSocketClient) OnStateChange(fn func(ConnState)) {
	c.mu.Lock()
	if !c.closed {
		c.onState = fn
	}
	c.mu.Unlock()
}

// State returns the current ConnState.
func (c *WebSocketClient) State() ConnState {
	c.mu.Lock()
	s := c.state
	c.mu.Unlock()
	return s
}

// Close closes the WebSocketClient.
func (c *WebSocketClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.state = Closed
	cb := c.onState
	stop := c.stopAfter
	c.stopAfter = nil
	c.onMsg = nil
	c.onState = nil
	c.mu.Unlock()

	if stop != nil {
		stop()
	}
	if cb != nil {
		cb(Closed)
	}
	return nil
}

// SentFrames returns a copy of all frames sent via Send/SendText (native test helper).
func (c *WebSocketClient) SentFrames() [][]byte {
	c.mu.Lock()
	out := make([][]byte, len(c.sent))
	copy(out, c.sent)
	c.mu.Unlock()
	return out
}

// InjectMessage delivers a frame to the registered OnMessage handler (native test helper).
func (c *WebSocketClient) InjectMessage(data []byte) {
	c.mu.Lock()
	closed := c.closed
	cb := c.onMsg
	c.mu.Unlock()
	if !closed && cb != nil {
		cp := make([]byte, len(data))
		copy(cp, data)
		cb(cp)
	}
}

// SimulateDisconnect simulates a connection drop, returning the computed backoff
// delay for the next retry or transitioning to Closed if MaxRetries is exceeded.
func (c *WebSocketClient) SimulateDisconnect(randUnit float64) time.Duration {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0
	}
	c.attempt++
	if c.opts.MaxRetries > 0 && c.attempt > c.opts.MaxRetries {
		c.closed = true
		c.state = Closed
		cb := c.onState
		stop := c.stopAfter
		c.stopAfter = nil
		c.mu.Unlock()
		if stop != nil {
			stop()
		}
		if cb != nil {
			cb(Closed)
		}
		return 0
	}
	c.state = Reconnecting
	delay := BackoffDelay(c.attempt, c.opts.InitialBackoff, c.opts.MaxBackoff, c.opts.JitterFactor, randUnit)
	cb := c.onState
	c.mu.Unlock()

	if cb != nil {
		cb(Reconnecting)
	}
	return delay
}

// SimulateReconnect transitions a Reconnecting client back to Open and resets
// the retry attempt counter (native test helper).
func (c *WebSocketClient) SimulateReconnect() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.attempt = 0
	c.state = Open
	cb := c.onState
	c.mu.Unlock()
	if cb != nil {
		cb(Open)
	}
}

// EventSourceClient is an in-memory mock SSE client on non-Wasm targets.
type EventSourceClient struct {
	mu          sync.Mutex
	lastEventID string
	listeners   map[string]func(Event)
	onErr       func(error)
	stopAfter   func() bool
	ctxDone     <-chan struct{}
	closed      bool
}

// OpenEventSource creates a mock EventSourceClient on non-Wasm targets.
func OpenEventSource(ctx context.Context, url string, _ EventSourceOptions) (*EventSourceClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateURL(url); err != nil {
		return nil, err
	}
	c := &EventSourceClient{
		listeners: make(map[string]func(Event)),
		ctxDone:   ctx.Done(),
	}
	c.stopAfter = context.AfterFunc(ctx, func() {
		_ = c.Close()
	})
	return c, nil
}

// LastEventID returns the ID of the most recently delivered event.
func (c *EventSourceClient) LastEventID() string {
	c.mu.Lock()
	id := c.lastEventID
	c.mu.Unlock()
	return id
}

// OnEvent registers fn for events of eventType (default "message").
func (c *EventSourceClient) OnEvent(eventType string, fn func(Event)) {
	if eventType == "" {
		eventType = "message"
	}
	c.mu.Lock()
	if !c.closed && fn != nil {
		c.listeners[eventType] = fn
	}
	c.mu.Unlock()
}

// OnError registers fn to receive error notifications.
func (c *EventSourceClient) OnError(fn func(error)) {
	c.mu.Lock()
	if !c.closed {
		c.onErr = fn
	}
	c.mu.Unlock()
}

// Emit delivers ev to the matching event listener and updates LastEventID (native test helper).
func (c *EventSourceClient) Emit(ev Event) {
	if c.ctxDone != nil {
		select {
		case <-c.ctxDone:
			_ = c.Close()
			return
		default:
		}
	}
	if ev.Type == "" {
		ev.Type = "message"
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if ev.ID != "" {
		c.lastEventID = ev.ID
	}
	fn := c.listeners[ev.Type]
	c.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

// EmitError delivers err to the registered OnError handler (native test helper).
func (c *EventSourceClient) EmitError(err error) {
	c.mu.Lock()
	closed := c.closed
	fn := c.onErr
	c.mu.Unlock()
	if !closed && fn != nil && err != nil {
		fn(err)
	}
}

// Close closes the EventSourceClient and clears all listeners.
func (c *EventSourceClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.listeners = nil
	c.onErr = nil
	stop := c.stopAfter
	c.stopAfter = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}

type hubDelivery struct {
	sender *BroadcastBus
	data   []byte
}

type hubChannel struct {
	peers    []*BroadcastBus
	queue    []hubDelivery
	onDrain  []func()
	draining bool
}

// BroadcastHub isolates in-memory BroadcastBus pub/sub channels on non-Wasm targets.
type BroadcastHub struct {
	mu       sync.Mutex
	channels map[string]*hubChannel
}

// NewBroadcastHub creates an isolated in-memory pub/sub hub for tests.
func NewBroadcastHub() *BroadcastHub {
	return &BroadcastHub{
		channels: make(map[string]*hubChannel),
	}
}

var defaultHub = NewBroadcastHub()

type broadcastHubCtxKey struct{}

// WithBroadcastHub attaches an isolated *BroadcastHub to ctx so OpenChannel
// routes broadcasts through hub instead of the process-global default hub.
func WithBroadcastHub(ctx context.Context, hub *BroadcastHub) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, broadcastHubCtxKey{}, hub)
}

// BroadcastHubFromContext returns the *BroadcastHub attached to ctx via
// WithBroadcastHub, or nil if none was attached.
func BroadcastHubFromContext(ctx context.Context) *BroadcastHub {
	if ctx == nil {
		return nil
	}
	hub, _ := ctx.Value(broadcastHubCtxKey{}).(*BroadcastHub)
	return hub
}

// BroadcastBus provides isolated in-memory pub/sub on non-Wasm targets.
type BroadcastBus struct {
	mu        sync.Mutex
	hub       *BroadcastHub
	name      string
	onMsg     func([]byte)
	stopAfter func() bool
	closed    bool
}

// OpenChannel opens a named BroadcastBus on the BroadcastHub attached to ctx
// via WithBroadcastHub, falling back to the default in-memory hub if absent.
func OpenChannel(ctx context.Context, name string) (*BroadcastBus, error) {
	hub := BroadcastHubFromContext(ctx)
	if hub == nil {
		hub = defaultHub
	}
	return OpenChannelWithHub(ctx, hub, name)
}

// OpenChannelWithHub opens a named BroadcastBus on an explicit BroadcastHub.
func OpenChannelWithHub(ctx context.Context, hub *BroadcastHub, name string) (*BroadcastBus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidChannel
	}
	if hub == nil {
		hub = defaultHub
	}
	b := &BroadcastBus{
		hub:  hub,
		name: name,
	}
	hub.mu.Lock()
	ch := hub.channels[name]
	if ch == nil {
		ch = &hubChannel{}
		hub.channels[name] = ch
	}
	ch.peers = append(ch.peers, b)
	hub.mu.Unlock()

	b.stopAfter = context.AfterFunc(ctx, func() {
		_ = b.Close()
	})
	return b, nil
}

// Post delivers data to all other open BroadcastBus instances on the same channel name.
// Re-entrant posts triggered inside a peer's OnMessage callback are queued on a
// per-channel FIFO trampoline so the originating message finishes delivering to every
// peer before any causally subsequent reply is dispatched.
func (b *BroadcastBus) Post(data []byte) error {
	b.mu.Lock()
	closed := b.closed
	hub := b.hub
	name := b.name
	b.mu.Unlock()
	if closed || hub == nil {
		return ErrClosed
	}

	cp := make([]byte, len(data))
	copy(cp, data)

	hub.mu.Lock()
	ch := hub.channels[name]
	if ch == nil {
		hub.mu.Unlock()
		return nil
	}
	ch.queue = append(ch.queue, hubDelivery{sender: b, data: cp})
	if ch.draining {
		hub.mu.Unlock()
		return nil
	}
	ch.draining = true
	hub.mu.Unlock()

	finished := false
	defer func() {
		if !finished {
			hub.mu.Lock()
			ch.draining = false
			ch.queue = nil
			ch.onDrain = nil
			if len(ch.peers) == 0 && hub.channels[name] == ch {
				delete(hub.channels, name)
			}
			hub.mu.Unlock()
		}
	}()

	for {
		hub.mu.Lock()
		if len(ch.queue) == 0 {
			if len(ch.onDrain) > 0 {
				cbs := ch.onDrain
				ch.onDrain = nil
				hub.mu.Unlock()
				for _, cb := range cbs {
					cb()
				}
				continue
			}
			ch.draining = false
			if len(ch.peers) == 0 && hub.channels[name] == ch {
				delete(hub.channels, name)
			}
			finished = true
			hub.mu.Unlock()
			return nil
		}
		item := ch.queue[0]
		ch.queue[0] = hubDelivery{}
		ch.queue = ch.queue[1:]
		if len(ch.queue) == 0 {
			ch.queue = nil
		}
		peers := make([]*BroadcastBus, 0, len(ch.peers))
		for _, peer := range ch.peers {
			if peer != item.sender {
				peers = append(peers, peer)
			}
		}
		hub.mu.Unlock()

		for _, peer := range peers {
			peer.mu.Lock()
			pClosed := peer.closed
			fn := peer.onMsg
			peer.mu.Unlock()
			if !pClosed && fn != nil {
				msg := make([]byte, len(item.data))
				copy(msg, item.data)
				fn(msg)
			}
		}
	}
}

// afterDrain runs fn once the channel's active FIFO trampoline finishes draining,
// or immediately if no trampoline is currently active.
func (b *BroadcastBus) afterDrain(fn func()) {
	if fn == nil {
		return
	}
	b.mu.Lock()
	hub := b.hub
	name := b.name
	b.mu.Unlock()
	if hub == nil {
		fn()
		return
	}
	hub.mu.Lock()
	ch := hub.channels[name]
	if ch != nil && ch.draining {
		ch.onDrain = append(ch.onDrain, fn)
		hub.mu.Unlock()
		return
	}
	hub.mu.Unlock()
	fn()
}

// OnMessage registers fn to receive messages posted by other BroadcastBus instances.
func (b *BroadcastBus) OnMessage(fn func([]byte)) {
	b.mu.Lock()
	if !b.closed {
		b.onMsg = fn
	}
	b.mu.Unlock()
}

// Close unregisters and closes the BroadcastBus.
func (b *BroadcastBus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	hub := b.hub
	name := b.name
	b.onMsg = nil
	stop := b.stopAfter
	b.stopAfter = nil
	b.mu.Unlock()

	if stop != nil {
		stop()
	}
	if hub != nil {
		hub.mu.Lock()
		if ch := hub.channels[name]; ch != nil {
			list := ch.peers
			for i := range list {
				if list[i] == b {
					list = append(list[:i], list[i+1:]...)
					break
				}
			}
			ch.peers = list
			if len(list) == 0 && !ch.draining {
				delete(hub.channels, name)
			}
		}
		hub.mu.Unlock()
	}
	return nil
}
