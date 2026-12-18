package realtime

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ErrInvalidCodec indicates a missing encode or decode function for a typed channel or presence instance.
var ErrInvalidCodec = errors.New("realtime: encode and decode functions are required")

// BusOpener opens a named BroadcastBus for a context and channel name.
// It enables injecting an isolated in-memory BroadcastHub (via OpenChannelWithHub)
// in tests while remaining portable across native and js/wasm builds.
type BusOpener func(ctx context.Context, name string) (*BroadcastBus, error)

type busOpenerKey struct{}

// WithBusOpener attaches a custom BusOpener to ctx used by OpenTypedChannel,
// NewLeaderElection, NewPresence, and cross-tab sync helpers when no explicit
// BroadcastBus is provided.
func WithBusOpener(ctx context.Context, open BusOpener) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, busOpenerKey{}, open)
}

// BusOpenerFromContext returns the custom BusOpener attached to ctx, if any.
func BusOpenerFromContext(ctx context.Context) (BusOpener, bool) {
	if ctx == nil {
		return nil, false
	}
	fn, ok := ctx.Value(busOpenerKey{}).(BusOpener)
	return fn, ok && fn != nil
}

func openBus(ctx context.Context, name string, injected *BroadcastBus, opener BusOpener) (*BroadcastBus, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if injected != nil {
		return injected, false, nil
	}
	if opener == nil {
		if ctxOpener, ok := BusOpenerFromContext(ctx); ok {
			opener = ctxOpener
		}
	}
	if opener != nil {
		bus, err := opener(ctx, name)
		if err != nil {
			return nil, false, err
		}
		return bus, true, nil
	}
	bus, err := OpenChannel(ctx, name)
	if err != nil {
		return nil, false, err
	}
	return bus, true, nil
}

var collabIDSeq atomic.Uint64

func nextCollabID(prefix string) string {
	n := collabIDSeq.Add(1)
	var buf [32]byte
	raw := strconv.AppendUint(buf[:0], n, 16)
	out := make([]byte, 0, len(prefix)+16)
	out = append(out, prefix...)
	for i := len(raw); i < 16; i++ {
		out = append(out, '0')
	}
	out = append(out, raw...)
	return string(out)
}

type typedChannelConfig struct {
	bus     *BroadcastBus
	openBus BusOpener
	onErr   func(error)
}

// TypedChannelOption configures OpenTypedChannel and NewTypedChannel.
type TypedChannelOption func(*typedChannelConfig)

// WithTypedBus injects an already-opened BroadcastBus instead of opening one by name.
func WithTypedBus(bus *BroadcastBus) TypedChannelOption {
	return func(c *typedChannelConfig) {
		c.bus = bus
	}
}

// WithTypedBusOpener overrides how the underlying BroadcastBus is opened.
func WithTypedBusOpener(open BusOpener) TypedChannelOption {
	return func(c *typedChannelConfig) {
		c.openBus = open
	}
}

// WithTypedErrorHandler registers a callback for incoming frame decode errors.
func WithTypedErrorHandler(fn func(error)) TypedChannelOption {
	return func(c *typedChannelConfig) {
		c.onErr = fn
	}
}

// TypedChannel wraps a BroadcastBus with zero-reflection encode/decode codecs
// and automatic rx.Owner and context.Context cleanup.
type TypedChannel[T any] struct {
	mu        sync.Mutex
	bus       *BroadcastBus
	ownedBus  bool
	encode    func(T) ([]byte, error)
	decode    func([]byte) (T, error)
	onMsg     func(T)
	onErr     func(error)
	stopAfter func() bool
	closed    bool
}

// OpenTypedChannel opens a named BroadcastChannel wrapped with zero-reflection
// encode and decode functions. If ctx carries an *rx.Owner, the channel is
// automatically closed when the owner is disposed.
func OpenTypedChannel[T any](
	ctx context.Context,
	name string,
	encode func(T) ([]byte, error),
	decode func([]byte) (T, error),
	opts ...TypedChannelOption,
) (*TypedChannel[T], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if encode == nil || decode == nil {
		return nil, ErrInvalidCodec
	}
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil && owner.Disposed() {
		return nil, ErrClosed
	}

	var cfg typedChannelConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	bus, ownedBus, err := openBus(ctx, name, cfg.bus, cfg.openBus)
	if err != nil {
		return nil, err
	}

	ch := &TypedChannel[T]{
		bus:      bus,
		ownedBus: ownedBus,
		encode:   encode,
		decode:   decode,
		onErr:    cfg.onErr,
	}

	bus.OnMessage(func(raw []byte) {
		ch.handleRaw(raw)
	})

	if hasOwner && owner != nil {
		owner.OnCleanup(func() {
			_ = ch.Close()
		})
	}
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, func() {
			_ = ch.Close()
		})
		ch.mu.Lock()
		if ch.closed {
			ch.mu.Unlock()
			stop()
		} else {
			ch.stopAfter = stop
			ch.mu.Unlock()
		}
	}

	return ch, nil
}

// OpenTypedChannelCodec opens a TypedChannel using an rx.TypedCodec[T].
func OpenTypedChannelCodec[T any](
	ctx context.Context,
	name string,
	codec rx.TypedCodec[T],
	opts ...TypedChannelOption,
) (*TypedChannel[T], error) {
	if codec == nil {
		return nil, ErrInvalidCodec
	}
	return OpenTypedChannel(ctx, name, codec.Encode, codec.Decode, opts...)
}

// NewTypedChannel wraps an already-opened BroadcastBus with typed encode/decode functions.
func NewTypedChannel[T any](
	ctx context.Context,
	bus *BroadcastBus,
	encode func(T) ([]byte, error),
	decode func([]byte) (T, error),
	opts ...TypedChannelOption,
) (*TypedChannel[T], error) {
	if bus == nil {
		return nil, ErrClosed
	}
	allOpts := make([]TypedChannelOption, 0, len(opts)+1)
	allOpts = append(allOpts, WithTypedBus(bus))
	allOpts = append(allOpts, opts...)
	return OpenTypedChannel(ctx, "", encode, decode, allOpts...)
}

func (c *TypedChannel[T]) handleRaw(raw []byte) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	dec := c.decode
	onMsg := c.onMsg
	onErr := c.onErr
	c.mu.Unlock()

	if onMsg == nil && onErr == nil {
		return
	}
	v, err := dec(raw)
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return
	}
	if onMsg != nil {
		onMsg(v)
	}
}

// Post encodes v and broadcasts it to all other open peers on the channel.
func (c *TypedChannel[T]) Post(v T) error {
	c.mu.Lock()
	if c.closed || c.bus == nil {
		c.mu.Unlock()
		return ErrClosed
	}
	enc := c.encode
	bus := c.bus
	c.mu.Unlock()

	raw, err := enc(v)
	if err != nil {
		return err
	}

	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return ErrClosed
	}
	return bus.Post(raw)
}

// OnMessage registers fn to receive decoded messages posted by other peers.
func (c *TypedChannel[T]) OnMessage(fn func(T)) {
	c.mu.Lock()
	if !c.closed {
		c.onMsg = fn
	}
	c.mu.Unlock()
}

// OnError registers fn to receive decode errors for malformed incoming frames.
func (c *TypedChannel[T]) OnError(fn func(error)) {
	c.mu.Lock()
	if !c.closed {
		c.onErr = fn
	}
	c.mu.Unlock()
}

// Bus returns the underlying BroadcastBus.
func (c *TypedChannel[T]) Bus() *BroadcastBus {
	c.mu.Lock()
	b := c.bus
	c.mu.Unlock()
	return b
}

// Close closes the TypedChannel, clears its listeners, and closes the underlying
// BroadcastBus if it was opened by OpenTypedChannel. Close is idempotent.
func (c *TypedChannel[T]) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	bus := c.bus
	ownedBus := c.ownedBus
	c.onMsg = nil
	c.onErr = nil
	stop := c.stopAfter
	c.stopAfter = nil
	c.mu.Unlock()

	if stop != nil {
		stop()
	}
	if bus != nil {
		if ownedBus {
			return bus.Close()
		}
		bus.OnMessage(nil)
	}
	return nil
}
