//go:build js && wasm

package grpcws

import (
	"context"
	"io"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type dialOptions struct {
	origin          string
	maxFrameBytes   int
	extendedConnect bool
}

type wsConn interface {
	Send(data []byte) error
	Recv() ([]byte, error)
	Close() error
}

type wasmWSConn struct {
	mu       sync.Mutex
	ws       js.Value
	openFn   js.Func
	msgFn    js.Func
	errFn    js.Func
	closeFn  js.Func
	hasFuncs bool

	recvCh   chan []byte
	closedCh chan struct{}
	closed   bool
}

func dialWS(ctx context.Context, wsURL string, opts dialOptions) (wsConn, error) {
	if opts.extendedConnect {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: extended CONNECT is unavailable in the browser client", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateWSURL(wsURL); err != nil {
		return nil, err
	}
	ctor := js.Global().Get("WebSocket")
	if ctor.IsUndefined() || ctor.IsNull() {
		return nil, errcode.New(errcode.RPCInternal, "grpcws: browser WebSocket unavailable", nil)
	}

	protos := js.Global().Get("Array").New(1)
	protos.SetIndex(0, Subprotocol)
	ws := ctor.New(wsURL, protos)
	ws.Set("binaryType", "arraybuffer")

	c := &wasmWSConn{
		ws:       ws,
		recvCh:   make(chan []byte, 64),
		closedCh: make(chan struct{}),
	}

	openCh := make(chan struct{}, 1)
	failCh := make(chan struct{}, 1)
	var openedOnce sync.Once
	var failedOnce sync.Once

	c.openFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		openedOnce.Do(func() { openCh <- struct{}{} })
		return nil
	})
	c.msgFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := extractWasmBytes(args[0].Get("data"))
		if data == nil {
			return nil
		}
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return nil
		}
		select {
		case c.recvCh <- data:
		case <-c.closedCh:
		}
		return nil
	})
	c.errFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		failedOnce.Do(func() { failCh <- struct{}{} })
		return nil
	})
	c.closeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		failedOnce.Do(func() { failCh <- struct{}{} })
		_ = c.Close()
		return nil
	})
	c.hasFuncs = true

	ws.Set("onopen", c.openFn)
	ws.Set("onmessage", c.msgFn)
	ws.Set("onerror", c.errFn)
	ws.Set("onclose", c.closeFn)

	select {
	case <-openCh:
		if ws.Get("protocol").String() != Subprotocol {
			_ = c.Close()
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket subprotocol was not negotiated", nil)
		}
		return c, nil
	case <-failCh:
		_ = c.Close()
		return nil, errcode.New(errcode.RPCInternal, "grpcws: websocket connection failed", nil)
	case <-ctx.Done():
		_ = c.Close()
		return nil, ctx.Err()
	}
}

func (c *wasmWSConn) Send(data []byte) error {
	c.mu.Lock()
	closed := c.closed
	ws := c.ws
	c.mu.Unlock()
	if closed || ws.IsUndefined() || ws.IsNull() {
		return io.ErrClosedPipe
	}
	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	ws.Call("send", u8)
	return nil
}

func (c *wasmWSConn) Recv() ([]byte, error) {
	select {
	case msg := <-c.recvCh:
		return msg, nil
	case <-c.closedCh:
		// Drain any buffered messages delivered before close.
		select {
		case msg := <-c.recvCh:
			return msg, nil
		default:
			return nil, io.EOF
		}
	}
}

func (c *wasmWSConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	ws := c.ws
	c.ws = js.Undefined()
	openFn, msgFn, errFn, closeFn, had := c.openFn, c.msgFn, c.errFn, c.closeFn, c.hasFuncs
	c.hasFuncs = false
	close(c.closedCh)
	c.mu.Unlock()

	if !ws.IsUndefined() && !ws.IsNull() {
		if had {
			ws.Set("onopen", js.Null())
			ws.Set("onmessage", js.Null())
			ws.Set("onerror", js.Null())
			ws.Set("onclose", js.Null())
		}
		ws.Call("close")
	}
	if had {
		openFn.Release()
		msgFn.Release()
		errFn.Release()
		closeFn.Release()
	}
	return nil
}

func extractWasmBytes(data js.Value) []byte {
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
