//go:build js && wasm

package realtime

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"syscall/js"
	"time"
)

// WebSocketClient manages a browser WebSocket with automatic exponential
// backoff and jitter reconnection.
type WebSocketClient struct {
	mu         sync.Mutex
	url        string
	opts       WebSocketOptions
	ws         js.Value
	state      ConnState
	attempt    int
	onMsg      func([]byte)
	onState    func(ConnState)
	openFunc   js.Func
	msgFunc    js.Func
	errFunc    js.Func
	closeFunc  js.Func
	hasFuncs   bool
	retryTimer *time.Timer
	stopAfter  func() bool
	closed     bool
}

// DialWebSocket opens a WebSocket connection to url and automatically
// reconnects with exponential backoff + jitter until Close or ctx cancellation.
func DialWebSocket(ctx context.Context, url string, opts WebSocketOptions) (*WebSocketClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateURL(url); err != nil {
		return nil, err
	}
	if js.Global().Get("WebSocket").IsUndefined() {
		return nil, ErrUnsupported
	}

	c := &WebSocketClient{
		url:   url,
		opts:  normalizeWSOptions(opts),
		state: Connecting,
	}
	c.stopAfter = context.AfterFunc(ctx, func() {
		_ = c.Close()
	})
	c.connect()
	return c, nil
}

func (c *WebSocketClient) connect() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	url := c.url
	protocols := c.opts.Protocols
	c.mu.Unlock()

	ctor := js.Global().Get("WebSocket")
	var ws js.Value
	if len(protocols) > 0 {
		arr := js.Global().Get("Array").New(len(protocols))
		for i, p := range protocols {
			arr.SetIndex(i, p)
		}
		ws = ctor.New(url, arr)
	} else {
		ws = ctor.New(url)
	}
	ws.Set("binaryType", "arraybuffer")

	openFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil
		}
		c.attempt = 0
		c.state = Open
		cb := c.onState
		c.mu.Unlock()
		if cb != nil {
			cb(Open)
		}
		return nil
	})

	msgFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := extractWSBytes(args[0].Get("data"))
		c.mu.Lock()
		closed := c.closed
		cb := c.onMsg
		c.mu.Unlock()
		if !closed && cb != nil {
			cb(data)
		}
		return nil
	})

	errFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return nil
	})

	closeFn := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		c.handleDisconnect()
		return nil
	})

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		openFn.Release()
		msgFn.Release()
		errFn.Release()
		closeFn.Release()
		ws.Call("close")
		return
	}
	c.ws = ws
	c.openFunc = openFn
	c.msgFunc = msgFn
	c.errFunc = errFn
	c.closeFunc = closeFn
	c.hasFuncs = true
	ws.Set("onopen", openFn)
	ws.Set("onmessage", msgFn)
	ws.Set("onerror", errFn)
	ws.Set("onclose", closeFn)
	c.mu.Unlock()
}

func (c *WebSocketClient) handleDisconnect() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	oldWS := c.ws
	c.ws = js.Undefined()
	openFn, msgFn, errFn, closeFn, hadFuncs := c.detachFuncsLocked()

	c.attempt++
	if c.opts.MaxRetries > 0 && c.attempt > c.opts.MaxRetries {
		c.closed = true
		c.state = Closed
		cb := c.onState
		stop := c.stopAfter
		c.stopAfter = nil
		c.mu.Unlock()

		releaseWSFuncs(oldWS, openFn, msgFn, errFn, closeFn, hadFuncs)
		if stop != nil {
			stop()
		}
		if cb != nil {
			cb(Closed)
		}
		return
	}

	c.state = Reconnecting
	delay := BackoffDelay(c.attempt, c.opts.InitialBackoff, c.opts.MaxBackoff, c.opts.JitterFactor, rand.Float64())
	if c.retryTimer != nil {
		c.retryTimer.Stop()
	}
	c.retryTimer = time.AfterFunc(delay, func() {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.state = Connecting
		cb := c.onState
		c.mu.Unlock()
		if cb != nil {
			cb(Connecting)
		}
		c.connect()
	})
	cb := c.onState
	c.mu.Unlock()

	releaseWSFuncs(oldWS, openFn, msgFn, errFn, closeFn, hadFuncs)
	if cb != nil {
		cb(Reconnecting)
	}
}

func (c *WebSocketClient) detachFuncsLocked() (js.Func, js.Func, js.Func, js.Func, bool) {
	had := c.hasFuncs
	c.hasFuncs = false
	return c.openFunc, c.msgFunc, c.errFunc, c.closeFunc, had
}

func releaseWSFuncs(ws js.Value, openFn, msgFn, errFn, closeFn js.Func, had bool) {
	if !had {
		return
	}
	if !ws.IsUndefined() && !ws.IsNull() {
		ws.Set("onopen", js.Null())
		ws.Set("onmessage", js.Null())
		ws.Set("onerror", js.Null())
		ws.Set("onclose", js.Null())
	}
	openFn.Release()
	msgFn.Release()
	errFn.Release()
	closeFn.Release()
}

// Send transmits binary data over the WebSocket.
func (c *WebSocketClient) Send(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	closed := c.closed
	state := c.state
	ws := c.ws
	c.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if state != Open || ws.IsUndefined() || ws.IsNull() {
		return ErrNotOpen
	}
	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	ws.Call("send", u8)
	return nil
}

// SendText transmits a UTF-8 text frame over the WebSocket.
func (c *WebSocketClient) SendText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	closed := c.closed
	state := c.state
	ws := c.ws
	c.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if state != Open || ws.IsUndefined() || ws.IsNull() {
		return ErrNotOpen
	}
	ws.Call("send", text)
	return nil
}

// OnMessage registers fn to receive incoming WebSocket frames.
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

// Close permanently closes the WebSocketClient, cancels any pending reconnect,
// and releases all JS callbacks.
func (c *WebSocketClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.state = Closed
	ws := c.ws
	c.ws = js.Undefined()
	openFn, msgFn, errFn, closeFn, hadFuncs := c.detachFuncsLocked()
	timer := c.retryTimer
	c.retryTimer = nil
	stop := c.stopAfter
	c.stopAfter = nil
	cb := c.onState
	c.onMsg = nil
	c.onState = nil
	c.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if stop != nil {
		stop()
	}
	releaseWSFuncs(ws, openFn, msgFn, errFn, closeFn, hadFuncs)
	if !ws.IsUndefined() && !ws.IsNull() {
		ws.Call("close")
	}
	if cb != nil {
		cb(Closed)
	}
	return nil
}

// EventSourceClient wraps a browser Server-Sent Events (EventSource) stream.
type EventSourceClient struct {
	mu          sync.Mutex
	es          js.Value
	lastEventID string
	listeners   map[string]js.Func
	errFunc     js.Func
	hasErrFunc  bool
	onErr       func(error)
	stopAfter   func() bool
	closed      bool
}

// OpenEventSource opens an EventSource stream to url.
func OpenEventSource(ctx context.Context, url string, opts EventSourceOptions) (*EventSourceClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateURL(url); err != nil {
		return nil, err
	}
	ctor := js.Global().Get("EventSource")
	if ctor.IsUndefined() || ctor.IsNull() {
		return nil, ErrUnsupported
	}

	var es js.Value
	if opts.WithCredentials {
		optObj := js.Global().Get("Object").New()
		optObj.Set("withCredentials", true)
		es = ctor.New(url, optObj)
	} else {
		es = ctor.New(url)
	}

	c := &EventSourceClient{
		es:        es,
		listeners: make(map[string]js.Func),
	}
	c.stopAfter = context.AfterFunc(ctx, func() {
		_ = c.Close()
	})
	return c, nil
}

// LastEventID returns the ID of the most recently received event.
func (c *EventSourceClient) LastEventID() string {
	c.mu.Lock()
	id := c.lastEventID
	c.mu.Unlock()
	return id
}

// OnEvent registers fn to receive SSE events of eventType (e.g. "message").
func (c *EventSourceClient) OnEvent(eventType string, fn func(Event)) {
	if eventType == "" {
		eventType = "message"
	}
	c.mu.Lock()
	if c.closed || fn == nil {
		c.mu.Unlock()
		return
	}
	if old, ok := c.listeners[eventType]; ok {
		c.es.Call("removeEventListener", eventType, old)
		old.Release()
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		evObj := args[0]
		id := ""
		if v := evObj.Get("lastEventId"); v.Type() == js.TypeString {
			id = v.String()
		}
		data := ""
		if v := evObj.Get("data"); v.Type() == js.TypeString {
			data = v.String()
		}
		c.mu.Lock()
		if id != "" {
			c.lastEventID = id
		}
		closed := c.closed
		c.mu.Unlock()
		if !closed {
			fn(Event{Type: eventType, Data: data, ID: id})
		}
		return nil
	})
	c.listeners[eventType] = cb
	c.es.Call("addEventListener", eventType, cb)
	c.mu.Unlock()
}

// OnError registers fn to receive EventSource error notifications.
func (c *EventSourceClient) OnError(fn func(error)) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.onErr = fn
	if c.hasErrFunc {
		c.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		c.mu.Lock()
		handler := c.onErr
		closed := c.closed
		c.mu.Unlock()
		if !closed && handler != nil {
			handler(errors.New("realtime: event source error"))
		}
		return nil
	})
	c.errFunc = cb
	c.hasErrFunc = true
	c.es.Set("onerror", cb)
	c.mu.Unlock()
}

// Close closes the EventSource stream and releases all JS callbacks.
func (c *EventSourceClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	es := c.es
	c.es = js.Undefined()
	listeners := c.listeners
	c.listeners = nil
	hasErr := c.hasErrFunc
	errFunc := c.errFunc
	c.hasErrFunc = false
	c.onErr = nil
	stop := c.stopAfter
	c.stopAfter = nil
	c.mu.Unlock()

	if stop != nil {
		stop()
	}
	for evType, fn := range listeners {
		if !es.IsUndefined() && !es.IsNull() {
			es.Call("removeEventListener", evType, fn)
		}
		fn.Release()
	}
	if hasErr {
		if !es.IsUndefined() && !es.IsNull() {
			es.Set("onerror", js.Null())
		}
		errFunc.Release()
	}
	if !es.IsUndefined() && !es.IsNull() {
		es.Call("close")
	}
	return nil
}

// BroadcastBus wraps a browser BroadcastChannel for cross-tab messaging.
type BroadcastBus struct {
	mu         sync.Mutex
	ch         js.Value
	onMsg      func([]byte)
	msgFunc    js.Func
	hasMsgFunc bool
	stopAfter  func() bool
	closed     bool
}

// OpenChannel opens a named BroadcastChannel.
func OpenChannel(ctx context.Context, name string) (*BroadcastBus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, ErrInvalidChannel
	}
	ctor := js.Global().Get("BroadcastChannel")
	if ctor.IsUndefined() || ctor.IsNull() {
		return nil, ErrUnsupported
	}
	ch := ctor.New(name)
	b := &BroadcastBus{ch: ch}
	b.stopAfter = context.AfterFunc(ctx, func() {
		_ = b.Close()
	})
	return b, nil
}

// Post broadcasts data to all other contexts listening on the same channel name.
func (b *BroadcastBus) Post(data []byte) error {
	b.mu.Lock()
	closed := b.closed
	ch := b.ch
	b.mu.Unlock()
	if closed || ch.IsUndefined() || ch.IsNull() {
		return ErrClosed
	}
	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	ch.Call("postMessage", u8)
	return nil
}

func (b *BroadcastBus) afterDrain(fn func()) {
	if fn != nil {
		fn()
	}
}

// OnMessage registers fn to receive messages posted by other contexts.
func (b *BroadcastBus) OnMessage(fn func([]byte)) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.onMsg = fn
	if b.hasMsgFunc {
		b.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := extractWSBytes(args[0].Get("data"))
		b.mu.Lock()
		handler := b.onMsg
		closed := b.closed
		b.mu.Unlock()
		if !closed && handler != nil {
			handler(data)
		}
		return nil
	})
	b.msgFunc = cb
	b.hasMsgFunc = true
	b.ch.Set("onmessage", cb)
	b.mu.Unlock()
}

// Close closes the BroadcastChannel and releases its JS callback.
func (b *BroadcastBus) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	ch := b.ch
	b.ch = js.Undefined()
	hasMsg := b.hasMsgFunc
	msgFunc := b.msgFunc
	b.hasMsgFunc = false
	b.onMsg = nil
	stop := b.stopAfter
	b.stopAfter = nil
	b.mu.Unlock()

	if stop != nil {
		stop()
	}
	if !ch.IsUndefined() && !ch.IsNull() {
		if hasMsg {
			ch.Set("onmessage", js.Null())
		}
		ch.Call("close")
	}
	if hasMsg {
		msgFunc.Release()
	}
	return nil
}

func extractWSBytes(data js.Value) []byte {
	if data.IsUndefined() || data.IsNull() {
		return nil
	}
	u8Ctor := js.Global().Get("Uint8Array")
	if data.InstanceOf(u8Ctor) {
		n := data.Get("byteLength").Int()
		buf := make([]byte, n)
		if n > 0 {
			js.CopyBytesToGo(buf, data)
		}
		return buf
	}
	abCtor := js.Global().Get("ArrayBuffer")
	if !abCtor.IsUndefined() && data.InstanceOf(abCtor) {
		u8 := u8Ctor.New(data)
		n := u8.Get("byteLength").Int()
		buf := make([]byte, n)
		if n > 0 {
			js.CopyBytesToGo(buf, u8)
		}
		return buf
	}
	if data.Type() == js.TypeString {
		return []byte(data.String())
	}
	return nil
}
