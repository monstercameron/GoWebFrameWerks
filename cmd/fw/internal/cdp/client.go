package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultCallTimeout applies to a Call whose context has no deadline.
const DefaultCallTimeout = 30 * time.Second

// Event is a protocol notification. SessionID is empty for browser-level events.
type Event struct {
	Method    string
	SessionID string
	Params    json.RawMessage
}

// Client multiplexes commands and events over one DevTools connection. All
// methods are safe for concurrent use.
type Client struct {
	t      transport
	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan reply
	subs    map[*Subscription]struct{}
	err     error

	done chan struct{}
}

type reply struct {
	result json.RawMessage
	err    *ProtocolError
}

// message is the union of a command response and an event.
type message struct {
	ID        int64           `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *ProtocolError  `json:"error"`
}

// Dial connects to a browser's ws:// DevTools URL. Only loopback hosts are accepted.
func Dial(ctx context.Context, wsURL string) (*Client, error) {
	return dialMax(ctx, wsURL, 0)
}

func dialMax(ctx context.Context, wsURL string, maxMessage int) (*Client, error) {
	ws, err := dialWS(ctx, wsURL, maxMessage)
	if err != nil {
		return nil, err
	}
	return newClient(ws), nil
}

// NewPipeClient wraps the two ends of a --remote-debugging-pipe connection:
// r receives the browser's output (its fd 4) and w feeds its input (fd 3).
func NewPipeClient(r io.ReadCloser, w io.WriteCloser) *Client {
	return newClient(newPipeTransport(r, w, 0))
}

func newClient(t transport) *Client {
	c := &Client{
		t:       t,
		pending: make(map[int64]chan reply),
		subs:    make(map[*Subscription]struct{}),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Done is closed when the connection ends, for any reason.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns why the connection ended, or nil while it is open.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection. Pending commands fail with FW-CDP-CLOSED.
func (c *Client) Close() error {
	c.fail(newError(CodeClosed, "client closed", nil))
	return c.t.Close()
}

// fail records the first error, wakes every waiter and closes subscriptions.
func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	subs := c.subs
	c.subs = make(map[*Subscription]struct{})
	c.mu.Unlock()
	close(c.done)
	for s := range subs {
		s.finish()
	}
}

func (c *Client) readLoop() {
	for {
		raw, err := c.t.ReadMessage()
		if err != nil {
			switch {
			case errors.Is(err, errMessageTooLarge):
				c.fail(newError(CodeTooLarge, "a protocol message exceeded the size limit; the connection was closed", err))
			case errors.Is(err, io.EOF):
				c.fail(newError(CodeClosed, "the browser closed the DevTools connection", err))
			default:
				c.fail(newError(CodeClosed, "the DevTools connection failed", err))
			}
			_ = c.t.Close()
			return
		}
		var m message
		if json.Unmarshal(raw, &m) != nil {
			continue // not protocol JSON; ignore rather than kill the connection
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- reply{result: m.Result, err: m.Error}
			}
			continue
		}
		if m.Method != "" {
			c.dispatch(Event{Method: m.Method, SessionID: m.SessionID, Params: m.Params})
		}
	}
}

// Call sends method with params on the root (browser) session and decodes the
// result into result when it is not nil.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	return c.call(ctx, "", method, params, result)
}

func (c *Client) call(ctx context.Context, sessionID, method string, params, result any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultCallTimeout)
		defer cancel()
	}
	id := c.nextID.Add(1)
	cmd := struct {
		ID        int64  `json:"id"`
		SessionID string `json:"sessionId,omitempty"`
		Method    string `json:"method"`
		Params    any    `json:"params,omitempty"`
	}{ID: id, SessionID: sessionID, Method: method, Params: params}
	raw, err := json.Marshal(cmd)
	if err != nil {
		return newError(CodeProtocol, "encode "+method+" parameters", err)
	}

	ch := make(chan reply, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return newError(CodeClosed, "cannot send "+method+": the connection is closed", err)
	}
	c.pending[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}

	if err := c.t.WriteMessage(raw); err != nil {
		forget()
		return newError(CodeClosed, "send "+method, err)
	}
	select {
	case r := <-ch:
		return decodeReply(method, r, result)
	case <-c.done:
		// A reply may have raced the close; prefer it.
		select {
		case r := <-ch:
			return decodeReply(method, r, result)
		default:
		}
		forget()
		return newError(CodeClosed, method+" was pending when the connection closed", c.Err())
	case <-ctx.Done():
		forget()
		return newError(CodeTimeout, method+" got no reply: "+ctx.Err().Error(), ctx.Err())
	}
}

func decodeReply(method string, r reply, result any) error {
	if r.err != nil {
		if r.err.Code == methodNotFoundCode {
			return newError(CodeUnsupported, "the browser does not implement "+method, r.err)
		}
		return newError(CodeProtocol, method+" failed: "+r.err.Message, r.err)
	}
	if result == nil || len(r.result) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.result, result); err != nil {
		return newError(CodeProtocol, "decode the "+method+" result", err)
	}
	return nil
}

// Subscription delivers events to a bounded channel. When the consumer falls
// behind, new events are dropped and counted rather than blocking the reader.
type Subscription struct {
	// C receives matching events; it is closed when the subscription ends.
	C <-chan Event

	c         *Client
	ch        chan Event
	method    string
	sessionID string
	dropped   atomic.Int64
	once      sync.Once
}

// Subscribe returns events named method ("" matches every method) on sessionID
// ("" matches every session). buffer is the channel capacity, at least 1.
func (c *Client) Subscribe(sessionID, method string, buffer int) *Subscription {
	if buffer < 1 {
		buffer = 1
	}
	ch := make(chan Event, buffer)
	s := &Subscription{C: ch, c: c, ch: ch, method: method, sessionID: sessionID}
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		s.finish()
		return s
	}
	c.subs[s] = struct{}{}
	c.mu.Unlock()
	return s
}

// Dropped returns how many events were discarded because the buffer was full.
func (s *Subscription) Dropped() int64 { return s.dropped.Load() }

// Close ends the subscription and closes C.
func (s *Subscription) Close() {
	s.c.mu.Lock()
	delete(s.c.subs, s)
	s.c.mu.Unlock()
	s.finish()
}

func (s *Subscription) finish() {
	s.once.Do(func() {
		s.c.mu.Lock()
		delete(s.c.subs, s)
		s.c.mu.Unlock()
		close(s.ch)
	})
}

func (c *Client) dispatch(ev Event) {
	c.mu.Lock()
	targets := make([]*Subscription, 0, len(c.subs))
	for s := range c.subs {
		if (s.method == "" || s.method == ev.Method) && (s.sessionID == "" || s.sessionID == ev.SessionID) {
			targets = append(targets, s)
		}
	}
	c.mu.Unlock()
	for _, s := range targets {
		// finish() closes s.ch under the same Once; a send racing that close is
		// avoided by holding c.mu around the send below.
		c.mu.Lock()
		if _, live := c.subs[s]; live {
			select {
			case s.ch <- ev:
			default:
				s.dropped.Add(1)
			}
		}
		c.mu.Unlock()
	}
}
