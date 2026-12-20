//go:build js && wasm

package workers

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// MessagePort wraps a browser MessagePort (or worker global scope) for
// binary message passing with optional Transferable Uint8Array ownership.
type MessagePort struct {
	mu         sync.Mutex
	port       js.Value
	onMsg      func([]byte)
	onErr      func(error)
	msgFunc    js.Func
	errFunc    js.Func
	hasMsgFunc bool
	hasErrFunc bool
	stopAfter  func() bool
	isSelf     bool
	closed     bool
}

// Worker wraps a browser Dedicated Worker.
type Worker struct {
	mu         sync.Mutex
	worker     js.Value
	onMsg      func([]byte)
	onErr      func(error)
	msgFunc    js.Func
	errFunc    js.Func
	hasMsgFunc bool
	hasErrFunc bool
	stopAfter  func() bool
	closed     bool
}

// SharedWorker wraps a browser SharedWorker and its associated MessagePort.
type SharedWorker struct {
	mu         sync.Mutex
	sw         js.Value
	port       *MessagePort
	onErr      func(error)
	errFunc    js.Func
	hasErrFunc bool
	stopAfter  func() bool
	closed     bool
}

// IsWorkerScope reports whether the current Wasm instance is executing inside
// a Dedicated or Shared Worker global scope rather than a Window.
func IsWorkerScope() bool {
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return false
	}
	if !g.Get("document").IsUndefined() {
		return false
	}
	return !g.Get("importScripts").IsUndefined() || !g.Get("onconnect").IsUndefined()
}

// SelfPort returns a MessagePort bound to the current Dedicated Worker global scope.
// It returns ErrUnsupported when called outside a Dedicated Worker scope.
func SelfPort(ctx context.Context) (*MessagePort, error) {
	if !IsWorkerScope() {
		return nil, ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := &MessagePort{
		port:   js.Global(),
		isSelf: true,
	}
	p.stopAfter = context.AfterFunc(ctx, p.Close)
	return p, nil
}

// Spawn creates a Dedicated Worker running scriptURL with the given options.
// The worker is terminated automatically if ctx is canceled.
func Spawn(ctx context.Context, scriptURL string, opts Options) (*Worker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateScriptURL(scriptURL); err != nil {
		return nil, err
	}
	ctor := js.Global().Get("Worker")
	if ctor.IsUndefined() || ctor.IsNull() {
		return nil, ErrUnsupported
	}

	var jsWorker js.Value
	if opts.Name != "" || opts.Type != "" || opts.Credentials != "" {
		optObj := js.Global().Get("Object").New()
		if opts.Name != "" {
			optObj.Set("name", opts.Name)
		}
		if opts.Type != "" {
			optObj.Set("type", string(opts.Type))
		}
		if opts.Credentials != "" {
			optObj.Set("credentials", opts.Credentials)
		}
		jsWorker = ctor.New(scriptURL, optObj)
	} else {
		jsWorker = ctor.New(scriptURL)
	}

	w := &Worker{worker: jsWorker}
	w.stopAfter = context.AfterFunc(ctx, w.Terminate)
	return w, nil
}

// SpawnShared creates or connects to a SharedWorker at scriptURL with the given name.
// The underlying port is closed automatically if ctx is canceled.
func SpawnShared(ctx context.Context, scriptURL string, name string) (*SharedWorker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateScriptURL(scriptURL); err != nil {
		return nil, err
	}
	ctor := js.Global().Get("SharedWorker")
	if ctor.IsUndefined() || ctor.IsNull() {
		return nil, ErrUnsupported
	}

	var jsSW js.Value
	if name != "" {
		jsSW = ctor.New(scriptURL, name)
	} else {
		jsSW = ctor.New(scriptURL)
	}

	jsPort := jsSW.Get("port")
	p := &MessagePort{port: jsPort}
	sw := &SharedWorker{
		sw:   jsSW,
		port: p,
	}
	sw.stopAfter = context.AfterFunc(ctx, sw.Close)
	return sw, nil
}

// NewMockWorkerPair is primarily for native unit testing; on Wasm it creates an
// in-browser MessageChannel pair wrapped into a Worker/MessagePort-compatible pair.
func NewMockWorkerPair() (*Worker, *MessagePort) {
	ch := js.Global().Get("MessageChannel").New()
	port1 := ch.Get("port1")
	port2 := ch.Get("port2")
	port1.Call("start")
	port2.Call("start")
	return &Worker{worker: port1}, &MessagePort{port: port2}
}

// Post sends payload to the Dedicated Worker. When transfer is true, the underlying
// ArrayBuffer is transferred with zero-copy ownership semantics.
func (w *Worker) Post(payload []byte, transfer bool) error {
	w.mu.Lock()
	closed := w.closed
	target := w.worker
	w.mu.Unlock()
	if closed || target.IsUndefined() || target.IsNull() {
		return ErrClosed
	}
	postBytes(target, payload, transfer)
	return nil
}

// OnMessage registers fn to receive incoming byte payloads from the Worker.
func (w *Worker) OnMessage(fn func([]byte)) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.onMsg = fn
	if w.hasMsgFunc {
		w.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := extractBytes(args[0].Get("data"))
		w.mu.Lock()
		handler := w.onMsg
		closed := w.closed
		w.mu.Unlock()
		if !closed && handler != nil {
			handler(data)
		}
		return nil
	})
	w.msgFunc = cb
	w.hasMsgFunc = true
	w.worker.Set("onmessage", cb)
	w.mu.Unlock()
}

// OnError registers fn to receive worker error events.
func (w *Worker) OnError(fn func(error)) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.onErr = fn
	if w.hasErrFunc {
		w.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		err := extractError(args)
		w.mu.Lock()
		handler := w.onErr
		closed := w.closed
		w.mu.Unlock()
		if !closed && handler != nil {
			handler(err)
		}
		return nil
	})
	w.errFunc = cb
	w.hasErrFunc = true
	w.worker.Set("onerror", cb)
	w.mu.Unlock()
}

// Terminate immediately stops the Dedicated Worker and releases all JS callbacks.
func (w *Worker) Terminate() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	target := w.worker
	w.worker = js.Undefined()
	msgFunc := w.msgFunc
	hasMsg := w.hasMsgFunc
	errFunc := w.errFunc
	hasErr := w.hasErrFunc
	w.hasMsgFunc = false
	w.hasErrFunc = false
	w.onMsg = nil
	w.onErr = nil
	stop := w.stopAfter
	w.stopAfter = nil
	w.mu.Unlock()

	if stop != nil {
		stop()
	}
	if !target.IsUndefined() && !target.IsNull() {
		if hasMsg {
			target.Set("onmessage", js.Null())
		}
		if hasErr {
			target.Set("onerror", js.Null())
		}
		if !target.Get("terminate").IsUndefined() {
			target.Call("terminate")
		} else if !target.Get("close").IsUndefined() {
			target.Call("close")
		}
	}
	if hasMsg {
		msgFunc.Release()
	}
	if hasErr {
		errFunc.Release()
	}
}

// Port returns the SharedWorker's underlying MessagePort.
func (s *SharedWorker) Port() *MessagePort {
	return s.port
}

// OnError registers fn to receive SharedWorker error events.
func (s *SharedWorker) OnError(fn func(error)) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.onErr = fn
	if s.hasErrFunc {
		s.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		err := extractError(args)
		s.mu.Lock()
		handler := s.onErr
		closed := s.closed
		s.mu.Unlock()
		if !closed && handler != nil {
			handler(err)
		}
		return nil
	})
	s.errFunc = cb
	s.hasErrFunc = true
	s.sw.Set("onerror", cb)
	s.mu.Unlock()
}

// Close closes the SharedWorker's MessagePort and releases all JS callbacks.
func (s *SharedWorker) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	target := s.sw
	s.sw = js.Undefined()
	errFunc := s.errFunc
	hasErr := s.hasErrFunc
	s.hasErrFunc = false
	s.onErr = nil
	stop := s.stopAfter
	s.stopAfter = nil
	port := s.port
	s.mu.Unlock()

	if stop != nil {
		stop()
	}
	if !target.IsUndefined() && !target.IsNull() && hasErr {
		target.Set("onerror", js.Null())
	}
	if hasErr {
		errFunc.Release()
	}
	if port != nil {
		port.Close()
	}
}

// Start begins dispatching queued messages on the MessagePort.
func (p *MessagePort) Start() {
	p.mu.Lock()
	closed := p.closed
	target := p.port
	isSelf := p.isSelf
	p.mu.Unlock()
	if !closed && !isSelf && !target.IsUndefined() && !target.IsNull() && !target.Get("start").IsUndefined() {
		target.Call("start")
	}
}

// Post sends payload across the MessagePort.
func (p *MessagePort) Post(payload []byte, transfer bool) error {
	p.mu.Lock()
	closed := p.closed
	target := p.port
	p.mu.Unlock()
	if closed || target.IsUndefined() || target.IsNull() {
		return ErrClosed
	}
	postBytes(target, payload, transfer)
	return nil
}

// OnMessage registers fn to receive incoming byte payloads on the MessagePort.
func (p *MessagePort) OnMessage(fn func([]byte)) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.onMsg = fn
	if p.hasMsgFunc {
		p.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := extractBytes(args[0].Get("data"))
		p.mu.Lock()
		handler := p.onMsg
		closed := p.closed
		p.mu.Unlock()
		if !closed && handler != nil {
			handler(data)
		}
		return nil
	})
	p.msgFunc = cb
	p.hasMsgFunc = true
	p.port.Set("onmessage", cb)
	p.mu.Unlock()
}

// OnError registers fn to receive MessagePort error events.
func (p *MessagePort) OnError(fn func(error)) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.onErr = fn
	if p.hasErrFunc {
		p.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		err := extractError(args)
		p.mu.Lock()
		handler := p.onErr
		closed := p.closed
		p.mu.Unlock()
		if !closed && handler != nil {
			handler(err)
		}
		return nil
	})
	p.errFunc = cb
	p.hasErrFunc = true
	p.port.Set("onmessageerror", cb)
	p.mu.Unlock()
}

// Close closes the MessagePort and releases all JS callbacks.
func (p *MessagePort) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	target := p.port
	p.port = js.Undefined()
	msgFunc := p.msgFunc
	hasMsg := p.hasMsgFunc
	errFunc := p.errFunc
	hasErr := p.hasErrFunc
	p.hasMsgFunc = false
	p.hasErrFunc = false
	p.onMsg = nil
	p.onErr = nil
	isSelf := p.isSelf
	stop := p.stopAfter
	p.stopAfter = nil
	p.mu.Unlock()

	if stop != nil {
		stop()
	}
	if !target.IsUndefined() && !target.IsNull() {
		if hasMsg {
			target.Set("onmessage", js.Null())
		}
		if hasErr {
			target.Set("onmessageerror", js.Null())
		}
		if !isSelf && !target.Get("close").IsUndefined() {
			target.Call("close")
		}
	}
	if hasMsg {
		msgFunc.Release()
	}
	if hasErr {
		errFunc.Release()
	}
}

func postBytes(target js.Value, payload []byte, transfer bool) {
	u8 := js.Global().Get("Uint8Array").New(len(payload))
	if len(payload) > 0 {
		js.CopyBytesToJS(u8, payload)
	}
	if transfer {
		transfers := js.Global().Get("Array").New(1)
		transfers.SetIndex(0, u8.Get("buffer"))
		target.Call("postMessage", u8, transfers)
		return
	}
	target.Call("postMessage", u8)
}

func extractBytes(data js.Value) []byte {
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

func extractError(args []js.Value) error {
	if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
		msg := args[0].Get("message")
		if msg.Type() == js.TypeString && msg.String() != "" {
			return errcode.New(errcode.WorkersError, "workers: "+msg.String(), nil)
		}
	}
	return errcode.New(errcode.WorkersError, "workers: worker error", nil)
}
