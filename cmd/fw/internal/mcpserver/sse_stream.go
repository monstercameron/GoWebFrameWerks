package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	defaultSSEHeartbeat   = 15 * time.Second
	defaultSSEBufferDepth = 64
	// defaultSSEReplayDepth bounds how many recent frames are kept so a client
	// reconnecting with Last-Event-ID can resume. Frames older than this window
	// are dropped; a resume then replays whatever remains buffered.
	defaultSSEReplayDepth = 128
)

type sseNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// sseEntry is one encoded SSE frame together with its event id.
type sseEntry struct {
	id    uint64
	frame []byte
}

// SSEBroker manages Streamable HTTP MCP Server-Sent Events subscribers
// and broadcasts JSON-RPC 2.0 notification frames. Every frame carries an
// `id:` field and the most recent frames are kept in a bounded replay buffer
// so a reconnecting client can send Last-Event-ID and resume.
type SSEBroker struct {
	mu                sync.RWMutex
	subs              map[uint64]chan []byte
	nextID            uint64
	seq               uint64
	replay            []sseEntry
	heartbeatInterval time.Duration
}

// NewSSEBroker constructs a ready-to-use SSEBroker.
func NewSSEBroker() *SSEBroker {
	return &SSEBroker{
		subs:              make(map[uint64]chan []byte),
		heartbeatInterval: defaultSSEHeartbeat,
	}
}

// Subscribe registers a subscriber channel that receives encoded SSE frames
// carrying JSON-RPC 2.0 notification payloads. The returned cleanup func is
// idempotent and must be called when the subscriber disconnects; if ctx has a
// Done channel, cancellation also unsubscribes deterministically with zero
// goroutine leaks.
func (b *SSEBroker) Subscribe(ctx context.Context) (<-chan []byte, func()) {
	ch, _, cancel := b.subscribe(ctx, 0, false)
	return ch, cancel
}

// subscribe registers a subscriber. When resume is true, the buffered frames
// with an id greater than lastID are returned as replay. The replay snapshot
// and the subscription are taken under the same lock, so no frame is lost or
// delivered twice between the two.
func (b *SSEBroker) subscribe(ctx context.Context, lastID uint64, resume bool) (<-chan []byte, [][]byte, func()) {
	ch := make(chan []byte, defaultSSEBufferDepth)

	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = ch
	var replay [][]byte
	if resume {
		for _, e := range b.replay {
			if e.id > lastID {
				replay = append(replay, e.frame)
			}
		}
	}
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

	return ch, replay, cancel
}

// Broadcast encodes a JSON-RPC 2.0 notification, records it in the replay
// buffer under the next event id, and delivers it to all active subscribers
// without blocking on slow consumers.
func (b *SSEBroker) Broadcast(method string, params any) {
	payload, err := json.Marshal(sseNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return
	}

	// A write lock is required: the replay buffer is mutated here.
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	frame := encodeSSEFrame(b.seq, payload)
	b.remember(sseEntry{id: b.seq, frame: frame})
	for _, ch := range b.subs {
		select {
		case ch <- frame:
		default:
		}
	}
}

// remember appends e to the bounded replay buffer, evicting the oldest entry
// when full. The caller must hold b.mu for writing.
func (b *SSEBroker) remember(e sseEntry) {
	if len(b.replay) == defaultSSEReplayDepth {
		copy(b.replay, b.replay[1:])
		b.replay = b.replay[:defaultSSEReplayDepth-1]
	}
	b.replay = append(b.replay, e)
}

// encodeSSEFrame renders one `message` event with the given id. The payload
// is JSON, which never contains a raw newline, so one data line is sufficient.
func encodeSSEFrame(id uint64, payload []byte) []byte {
	frame := make([]byte, 0, len(payload)+48)
	frame = append(frame, "id: "...)
	frame = strconv.AppendUint(frame, id, 10)
	frame = append(frame, "\nevent: message\ndata: "...)
	frame = append(frame, payload...)
	frame = append(frame, "\n\n"...)
	return frame
}

// SubscriberCount returns the number of currently active SSE subscribers.
func (b *SSEBroker) SubscriberCount() int {
	b.mu.RLock()
	n := len(b.subs)
	b.mu.RUnlock()
	return n
}

// parseLastEventID returns the event id a client resumes after. Missing or
// non-numeric values report resume=false, so the stream starts live.
func parseLastEventID(v string) (uint64, bool) {
	if v == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// ServeHTTP handles Streamable HTTP MCP SSE connections, emitting an initial
// keepalive comment, buffered frames newer than the Last-Event-ID header (if
// any), periodic `: ping` heartbeats, and JSON-RPC 2.0 notification frames
// until the client disconnects.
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

	lastID, resume := parseLastEventID(r.Header.Get("Last-Event-ID"))
	ch, replay, unsub := b.subscribe(r.Context(), lastID, resume)
	defer unsub()

	if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
		return
	}
	for _, frame := range replay {
		if _, err := w.Write(frame); err != nil {
			return
		}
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
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(frame); err != nil {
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
