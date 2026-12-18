package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	defaultSSEHeartbeat   = 15 * time.Second
	defaultSSEBufferDepth = 64
)

type sseNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// SSEBroker manages Streamable HTTP MCP Server-Sent Events subscribers
// and broadcasts JSON-RPC 2.0 notification frames.
type SSEBroker struct {
	mu                sync.RWMutex
	subs              map[uint64]chan []byte
	nextID            uint64
	heartbeatInterval time.Duration
}

// NewSSEBroker constructs a ready-to-use SSEBroker.
func NewSSEBroker() *SSEBroker {
	return &SSEBroker{
		subs:              make(map[uint64]chan []byte),
		heartbeatInterval: defaultSSEHeartbeat,
	}
}

// Subscribe registers a subscriber channel that receives JSON-encoded JSON-RPC 2.0
// notification payloads. The returned cleanup func is idempotent and must be
// called when the subscriber disconnects; if ctx has a Done channel, cancellation
// also unsubscribes deterministically with zero goroutine leaks.
func (b *SSEBroker) Subscribe(ctx context.Context) (<-chan []byte, func()) {
	ch := make(chan []byte, defaultSSEBufferDepth)

	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = ch
	b.mu.Unlock()

	done := make(chan struct{})
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			close(done)
			b.mu.Lock()
			if _, ok := b.subs[id]; ok {
				delete(b.subs, id)
				close(ch)
			}
			b.mu.Unlock()
		})
	}

	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				cancel()
			case <-done:
			}
		}()
	}

	return ch, cancel
}

// Broadcast encodes a JSON-RPC 2.0 notification and delivers it to all active
// subscribers without blocking on slow consumers.
func (b *SSEBroker) Broadcast(method string, params any) {
	payload, err := json.Marshal(sseNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- payload:
		default:
		}
	}
}

// SubscriberCount returns the number of currently active SSE subscribers.
func (b *SSEBroker) SubscriberCount() int {
	b.mu.RLock()
	n := len(b.subs)
	b.mu.RUnlock()
	return n
}

// ServeHTTP handles Streamable HTTP MCP SSE connections, emitting an initial
// keepalive comment, periodic `: ping` heartbeats, and JSON-RPC 2.0 notification
// frames until the client disconnects.
func (b *SSEBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	ch, unsub := b.Subscribe(r.Context())
	defer unsub()

	if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
		return
	}
	flusher.Flush()

	interval := b.heartbeatInterval
	if interval <= 0 {
		interval = defaultSSEHeartbeat
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case payload, ok := <-ch:
			if !ok {
				return
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
