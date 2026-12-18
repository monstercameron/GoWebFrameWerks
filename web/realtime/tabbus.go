package realtime

import (
	"context"
	"encoding/base64"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Codec is a type-safe zero-reflection serializer for TabBus messages.
// It aliases rx.TypedCodec[T] so codecs used with TypedChannel, Presence,
// and rx resources work directly with TabBus.
type Codec[T any] = rx.TypedCodec[T]

// TabTransport identifies the underlying cross-tab messaging transport selected
// by OpenTabBus.
type TabTransport string

const (
	// TabTransportBroadcast delivers cross-tab messages via window.BroadcastChannel
	// (or a context-scoped in-memory BroadcastHub on native targets).
	TabTransportBroadcast TabTransport = "broadcast-channel"
	// TabTransportStorage delivers cross-tab messages via localStorage "storage"
	// events when BroadcastChannel is unavailable or throws.
	TabTransportStorage TabTransport = "storage-event"
	// TabTransportMemory is a graceful local no-op degradation when both
	// BroadcastChannel and localStorage are unavailable or blocked (for example,
	// SecurityError inside a sandboxed iframe).
	TabTransportMemory TabTransport = "memory-only"
)

const tabBusStoragePrefix = "__gwf_tabbus__"

var (
	tabBusSenderSeq atomic.Uint64
	tabBusNonceSeq  atomic.Uint64
)

func newTabSenderID() string {
	seq := tabBusSenderSeq.Add(1)
	return strconv.FormatUint(rand.Uint64(), 36) + "-" +
		strconv.FormatUint(rand.Uint64(), 36) + "-" +
		strconv.FormatUint(seq, 36)
}

func tabBusStorageKey(channel string) string {
	return tabBusStoragePrefix + ":" + channel
}

func encodeTabEnvelope(senderID, nonce string, payload []byte) string {
	encoded := base64.StdEncoding.EncodeToString(payload)
	var b strings.Builder
	b.Grow(len(senderID) + 1 + len(nonce) + 1 + len(encoded))
	b.WriteString(senderID)
	b.WriteByte('|')
	b.WriteString(nonce)
	b.WriteByte('|')
	b.WriteString(encoded)
	return b.String()
}

func parseTabEnvelope(raw string) (senderID, nonce string, payload []byte, ok bool) {
	first := strings.IndexByte(raw, '|')
	if first <= 0 {
		return "", "", nil, false
	}
	rest := raw[first+1:]
	second := strings.IndexByte(rest, '|')
	if second <= 0 {
		return "", "", nil, false
	}
	senderID = raw[:first]
	nonce = rest[:second]
	enc := rest[second+1:]
	decoded, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", "", nil, false
	}
	return senderID, nonce, decoded, true
}

type tabBusSub[T any] struct {
	id uint64
	fn func(T)
}

// TabBus is a unified cross-tab typed messaging layer that automatically selects
// BroadcastChannel, falls back to localStorage "storage" events when needed, and
// gracefully degrades to a no-op memory-only transport in sandboxed environments
// where storage APIs throw. On native targets it routes through BroadcastHub.
type TabBus[T any] struct {
	channel  string
	senderID string
	codec    Codec[T]

	mu        sync.Mutex
	transport TabTransport
	initErr   error
	nextSubID uint64
	subs      []tabBusSub[T]
	onErr     func(error)
	stopAfter func() bool
	closed    bool
	platform  tabBusPlatform
}

// OpenTabBus opens a typed cross-tab messaging bus on channel using codec.
//
// On js/wasm, OpenTabBus selects BroadcastChannel when available, automatically
// falls back to localStorage "storage" events when BroadcastChannel is missing
// or blocked, and degrades to TabTransportMemory when both are unavailable or
// throw SecurityError.
//
// On native builds, OpenTabBus routes through BroadcastHubFromContext(ctx)
// (falling back to the default in-memory hub) so testkit.MultiTab tests deliver
// messages across simulated tabs without network or DOM dependencies.
//
// Cleanup is automatically registered on rx.OwnerFromContext(ctx) and ctx.Done().
func OpenTabBus[T any](ctx context.Context, channel string, codec Codec[T]) *TabBus[T] {
	if ctx == nil {
		ctx = context.Background()
	}

	b := &TabBus[T]{
		channel:   channel,
		senderID:  newTabSenderID(),
		codec:     codec,
		transport: TabTransportMemory,
	}

	if ctx.Err() != nil {
		b.closed = true
		return b
	}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil && owner.Disposed() {
		b.closed = true
		return b
	}

	if channel == "" {
		b.initErr = ErrInvalidChannel
		return b
	}

	b.initPlatform(ctx, channel)

	if hasOwner && owner != nil {
		owner.OnCleanup(b.Close)
	}
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, b.Close)
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			stop()
		} else {
			b.stopAfter = stop
			b.mu.Unlock()
		}
	}

	return b
}

// Transport reports the active cross-tab transport selected for this bus.
func (b *TabBus[T]) Transport() TabTransport {
	if b == nil {
		return TabTransportMemory
	}
	b.mu.Lock()
	t := b.transport
	b.mu.Unlock()
	return t
}

// Send encodes msg with the bus codec and broadcasts it to other open tabs on
// the same channel. Matching BroadcastChannel semantics, Send never echoes back
// to the sender TabBus.
func (b *TabBus[T]) Send(msg T) error {
	if b == nil {
		return ErrClosed
	}
	b.mu.Lock()
	closed := b.closed
	initErr := b.initErr
	codec := b.codec
	b.mu.Unlock()

	if closed {
		return ErrClosed
	}
	if initErr != nil {
		return initErr
	}
	if codec == nil {
		return ErrInvalidCodec
	}

	raw, err := codec.Encode(msg)
	if err != nil {
		return err
	}

	b.mu.Lock()
	closed = b.closed
	b.mu.Unlock()
	if closed {
		return ErrClosed
	}

	return b.sendPlatform(raw)
}

// Subscribe registers fn to receive decoded messages sent by other tabs on this
// channel. The returned unsubscribe function is idempotent.
func (b *TabBus[T]) Subscribe(fn func(msg T)) (unsubscribe func()) {
	if b == nil || fn == nil {
		return func() {}
	}
	b.mu.Lock()
	if b.closed || b.initErr != nil {
		b.mu.Unlock()
		return func() {}
	}
	b.nextSubID++
	id := b.nextSubID
	b.subs = append(b.subs, tabBusSub[T]{id: id, fn: fn})
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			for i, s := range b.subs {
				if s.id == id {
					b.subs = append(b.subs[:i], b.subs[i+1:]...)
					break
				}
			}
			b.mu.Unlock()
		})
	}
}

// OnError registers fn to receive decode errors when a remote tab sends a frame
// that cannot be decoded by this bus's codec.
func (b *TabBus[T]) OnError(fn func(error)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if !b.closed {
		b.onErr = fn
	}
	b.mu.Unlock()
}

// Close closes the TabBus, clears all subscribers, and releases underlying
// browser or hub resources. Close is idempotent.
func (b *TabBus[T]) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.subs = nil
	b.onErr = nil
	stop := b.stopAfter
	b.stopAfter = nil
	b.mu.Unlock()

	if stop != nil {
		stop()
	}
	b.closePlatform()
}

func (b *TabBus[T]) nextNonce() string {
	seq := tabBusNonceSeq.Add(1)
	return strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatUint(seq, 36)
}

func (b *TabBus[T]) handleIncomingRaw(raw []byte) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	codec := b.codec
	onErr := b.onErr
	var fns []func(T)
	if len(b.subs) > 0 {
		fns = make([]func(T), len(b.subs))
		for i, s := range b.subs {
			fns[i] = s.fn
		}
	}
	b.mu.Unlock()

	if len(fns) == 0 && onErr == nil {
		return
	}
	if codec == nil {
		if onErr != nil {
			onErr(ErrInvalidCodec)
		}
		return
	}

	msg, err := codec.Decode(raw)
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return
	}
	for _, fn := range fns {
		fn(msg)
	}
}
