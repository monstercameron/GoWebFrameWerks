package storage

import (
	"context"
	"errors"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ErrChannelClosed indicates an operation was attempted on a closed BroadcastChannel.
var ErrChannelClosed = errors.New("storage: broadcast channel closed")

type broadcastHubCtxKey struct{}

// BroadcastHub coordinates in-process BroadcastChannel instances by channel name.
// It powers deterministic native multi-tab tests and serves as the fallback when
// window.BroadcastChannel is unavailable on js/wasm.
type BroadcastHub struct {
	mu       sync.Mutex
	channels map[string]map[*Channel]struct{}
}

var defaultBroadcastHub = NewBroadcastHub()

// NewBroadcastHub creates an isolated in-process BroadcastHub.
func NewBroadcastHub() *BroadcastHub {
	return &BroadcastHub{
		channels: make(map[string]map[*Channel]struct{}),
	}
}

// WithBroadcastHub attaches hub to ctx for OpenChannel calls.
func WithBroadcastHub(ctx context.Context, hub *BroadcastHub) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, broadcastHubCtxKey{}, hub)
}

func explicitBroadcastHub(ctx context.Context) (*BroadcastHub, bool) {
	if ctx == nil {
		return nil, false
	}
	hub, ok := ctx.Value(broadcastHubCtxKey{}).(*BroadcastHub)
	return hub, ok && hub != nil
}

func broadcastHubFromContext(ctx context.Context) *BroadcastHub {
	if hub, ok := explicitBroadcastHub(ctx); ok {
		return hub
	}
	return defaultBroadcastHub
}

func (h *BroadcastHub) register(ch *Channel) {
	if h == nil || ch == nil {
		return
	}
	h.mu.Lock()
	peers := h.channels[ch.name]
	if peers == nil {
		peers = make(map[*Channel]struct{})
		h.channels[ch.name] = peers
	}
	peers[ch] = struct{}{}
	h.mu.Unlock()
}

func (h *BroadcastHub) unregister(ch *Channel) {
	if h == nil || ch == nil {
		return
	}
	h.mu.Lock()
	if peers := h.channels[ch.name]; peers != nil {
		delete(peers, ch)
		if len(peers) == 0 {
			delete(h.channels, ch.name)
		}
	}
	h.mu.Unlock()
}

func (h *BroadcastHub) post(sender *Channel, msg string) {
	if h == nil || sender == nil {
		return
	}
	h.mu.Lock()
	peersMap := h.channels[sender.name]
	var peers []*Channel
	if len(peersMap) > 0 {
		peers = make([]*Channel, 0, len(peersMap))
		for ch := range peersMap {
			if ch != sender {
				peers = append(peers, ch)
			}
		}
	}
	h.mu.Unlock()

	for _, peer := range peers {
		peer.dispatch(msg)
	}
}

type channelSub struct {
	id uint64
	fn func(msg string)
}

// Channel represents a named cross-tab BroadcastChannel handle.
type Channel struct {
	name      string
	hub       *BroadcastHub
	mu        sync.Mutex
	closed    bool
	nextSubID uint64
	subs      []channelSub
	stopAfter func() bool
	platform  channelPlatform
}

// Name returns the channel's name.
func (c *Channel) Name() string {
	if c == nil {
		return ""
	}
	return c.name
}

// Post broadcasts msg to all other open Channel instances on the same name.
// Matching browser BroadcastChannel semantics, Post never echoes back to c.
func (c *Channel) Post(msg string) error {
	if c == nil {
		return ErrChannelClosed
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return ErrChannelClosed
	}
	return c.postImpl(msg)
}

// Subscribe registers fn to be invoked whenever another tab/channel posts a
// message on this channel name. The returned unsubscribe function is idempotent,
// and all listeners are automatically cleaned up on Owner.Dispose() or Close().
func (c *Channel) Subscribe(fn func(msg string)) (unsubscribe func()) {
	if c == nil || fn == nil {
		return func() {}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return func() {}
	}
	c.nextSubID++
	id := c.nextSubID
	c.subs = append(c.subs, channelSub{id: id, fn: fn})
	c.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			for i, s := range c.subs {
				if s.id == id {
					c.subs = append(c.subs[:i], c.subs[i+1:]...)
					break
				}
			}
			c.mu.Unlock()
		})
	}
}

func (c *Channel) dispatch(msg string) {
	c.mu.Lock()
	if c.closed || len(c.subs) == 0 {
		c.mu.Unlock()
		return
	}
	fns := make([]func(string), len(c.subs))
	for i, s := range c.subs {
		fns[i] = s.fn
	}
	c.mu.Unlock()

	for _, fn := range fns {
		fn(msg)
	}
}

// Close closes the channel, unregisters all subscribers, and releases any
// browser BroadcastChannel resources. Close is idempotent.
func (c *Channel) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.subs = nil
	hub := c.hub
	c.hub = nil
	stopAfter := c.stopAfter
	c.stopAfter = nil
	c.mu.Unlock()

	if stopAfter != nil {
		stopAfter()
	}
	if hub != nil {
		hub.unregister(c)
	}
	c.closePlatform()
	return nil
}

func registerChannelCleanup(ctx context.Context, ch *Channel) {
	if ctx == nil || ch == nil {
		return
	}
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			_ = ch.Close()
		})
	}
	if ctx.Done() != nil {
		ch.mu.Lock()
		if !ch.closed {
			ch.stopAfter = context.AfterFunc(ctx, func() {
				_ = ch.Close()
			})
		}
		ch.mu.Unlock()
	}
}
