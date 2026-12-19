//go:build js && wasm

package media

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall/js"
	"time"
)

type recorderEventKind uint8

const (
	recorderEventData recorderEventKind = iota
	recorderEventError
	recorderEventStop
)

type recorderEvent struct {
	kind recorderEventKind
	blob js.Value
	err  error
}

type wasmRecorderBackend struct {
	jsRec      js.Value
	mimeType   string
	cb         RecorderCallbacks
	pumpCtx    context.Context
	pumpCancel context.CancelFunc

	onDataFn  js.Func
	onErrorFn js.Func
	onStopFn  js.Func

	qMu       sync.Mutex
	queue     []recorderEvent
	qClosed   bool
	qNotify   chan struct{}
	closeOnce sync.Once
}

func newRecorderPlatform(ctx context.Context, stream *MediaStream, opts RecorderOptions, cb RecorderCallbacks) (RecorderBackend, error) {
	mrCtor, err := safeGetJS(nil, "MediaRecorder")
	if err != nil || mrCtor.Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}

	b := stream.getBackend()
	holder, ok := b.(jsStreamHolder)
	if !ok {
		return nil, ErrUnavailable
	}
	jsStream, ok := holder.jsValue()
	if !ok || jsStream.IsUndefined() || jsStream.IsNull() {
		return nil, ErrUnavailable
	}

	if mime := strings.TrimSpace(opts.MIMEType); mime != "" && hasJSFunction(mrCtor, "isTypeSupported") {
		if res, err := safeCallJS(mrCtor, "isTypeSupported", mime); err == nil && res.Type() == js.TypeBoolean && !res.Bool() {
			return nil, ErrUnsupportedType
		}
	}

	var jsRec js.Value
	if opts.MIMEType != "" || opts.AudioBitsPerSecond > 0 || opts.VideoBitsPerSecond > 0 {
		objCtor, err := safeGetJS(nil, "Object")
		if err != nil || objCtor.Type() != js.TypeFunction {
			return nil, ErrUnavailable
		}
		jsOpts, err := safeNewJS(objCtor)
		if err != nil {
			return nil, err
		}
		if opts.MIMEType != "" {
			if err := safeSetJS(jsOpts, "mimeType", opts.MIMEType); err != nil {
				return nil, err
			}
		}
		if opts.AudioBitsPerSecond > 0 {
			if err := safeSetJS(jsOpts, "audioBitsPerSecond", opts.AudioBitsPerSecond); err != nil {
				return nil, err
			}
		}
		if opts.VideoBitsPerSecond > 0 {
			if err := safeSetJS(jsOpts, "videoBitsPerSecond", opts.VideoBitsPerSecond); err != nil {
				return nil, err
			}
		}
		jsRec, err = safeNewJS(mrCtor, jsStream, jsOpts)
		if err != nil {
			return nil, err
		}
	} else {
		jsRec, err = safeNewJS(mrCtor, jsStream)
		if err != nil {
			return nil, err
		}
	}

	resolvedMime := opts.MIMEType
	if mv, err := safeGetJS(jsRec, "mimeType"); err == nil && mv.Type() == js.TypeString && mv.String() != "" {
		resolvedMime = mv.String()
	}

	pumpCtx, pumpCancel := context.WithCancel(ctx)
	wb := &wasmRecorderBackend{
		jsRec:      jsRec,
		mimeType:   resolvedMime,
		cb:         cb,
		pumpCtx:    pumpCtx,
		pumpCancel: pumpCancel,
		qNotify:    make(chan struct{}, 1),
	}

	wb.onDataFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
			return nil
		}
		blob, err := safeGetJS(args[0], "data")
		if err != nil || blob.IsUndefined() || blob.IsNull() {
			return nil
		}
		wb.enqueue(recorderEvent{kind: recorderEventData, blob: blob})
		return nil
	})
	wb.onErrorFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var recErr error
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			if evErr, err := safeGetJS(args[0], "error"); err == nil && !evErr.IsUndefined() && !evErr.IsNull() {
				recErr = classifyMediaJSError(evErr)
			} else {
				recErr = classifyMediaJSError(args[0])
			}
		} else {
			recErr = errors.New("media: MediaRecorder error")
		}
		wb.enqueue(recorderEvent{kind: recorderEventError, err: recErr})
		return nil
	})
	wb.onStopFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		wb.enqueue(recorderEvent{kind: recorderEventStop})
		return nil
	})

	if _, err := safeCallJS(jsRec, "addEventListener", "dataavailable", wb.onDataFn); err != nil {
		wb.Close()
		return nil, err
	}
	if _, err := safeCallJS(jsRec, "addEventListener", "error", wb.onErrorFn); err != nil {
		wb.Close()
		return nil, err
	}
	if _, err := safeCallJS(jsRec, "addEventListener", "stop", wb.onStopFn); err != nil {
		wb.Close()
		return nil, err
	}

	go wb.pump()
	return wb, nil
}

func (b *wasmRecorderBackend) enqueue(ev recorderEvent) {
	b.qMu.Lock()
	if b.qClosed {
		b.qMu.Unlock()
		return
	}
	b.queue = append(b.queue, ev)
	b.qMu.Unlock()

	select {
	case b.qNotify <- struct{}{}:
	default:
	}
}

func (b *wasmRecorderBackend) pump() {
	for {
		b.qMu.Lock()
		if len(b.queue) == 0 {
			closed := b.qClosed
			b.qMu.Unlock()
			if closed {
				return
			}
			select {
			case <-b.qNotify:
				continue
			case <-b.pumpCtx.Done():
				return
			}
		}
		ev := b.queue[0]
		b.queue[0] = recorderEvent{}
		b.queue = b.queue[1:]
		b.qMu.Unlock()

		switch ev.kind {
		case recorderEventData:
			data, err := readJSBlobBytes(b.pumpCtx, ev.blob)
			if err != nil {
				if !errors.Is(err, context.Canceled) && b.cb.OnError != nil {
					b.cb.OnError(err)
				}
				continue
			}
			if len(data) > 0 && b.cb.OnData != nil {
				b.cb.OnData(data)
			}
		case recorderEventError:
			if b.cb.OnError != nil {
				b.cb.OnError(ev.err)
			}
		case recorderEventStop:
			if b.cb.OnStop != nil {
				b.cb.OnStop()
			}
		}
	}
}

func (b *wasmRecorderBackend) Start(timeslice time.Duration) error {
	if timeslice > 0 {
		ms := int(timeslice / time.Millisecond)
		if ms <= 0 {
			ms = 1
		}
		_, err := safeCallJS(b.jsRec, "start", ms)
		return err
	}
	_, err := safeCallJS(b.jsRec, "start")
	return err
}

func (b *wasmRecorderBackend) Stop() error {
	_, err := safeCallJS(b.jsRec, "stop")
	return err
}

func (b *wasmRecorderBackend) Pause() error {
	_, err := safeCallJS(b.jsRec, "pause")
	return err
}

func (b *wasmRecorderBackend) Resume() error {
	_, err := safeCallJS(b.jsRec, "resume")
	return err
}

func (b *wasmRecorderBackend) State() RecorderState {
	b.qMu.Lock()
	closed := b.qClosed
	b.qMu.Unlock()
	if closed {
		return RecorderInactive
	}
	v, err := safeGetJS(b.jsRec, "state")
	if err != nil || v.Type() != js.TypeString {
		return RecorderInactive
	}
	switch v.String() {
	case string(RecorderRecording):
		return RecorderRecording
	case string(RecorderPaused):
		return RecorderPaused
	default:
		return RecorderInactive
	}
}

func (b *wasmRecorderBackend) MIMEType() string {
	if v, err := safeGetJS(b.jsRec, "mimeType"); err == nil && v.Type() == js.TypeString && v.String() != "" {
		return v.String()
	}
	return b.mimeType
}

func (b *wasmRecorderBackend) Close() {
	b.closeOnce.Do(func() {
		b.qMu.Lock()
		b.qClosed = true
		b.queue = nil
		b.qMu.Unlock()

		b.pumpCancel()
		select {
		case b.qNotify <- struct{}{}:
		default:
		}

		_, _ = safeCallJS(b.jsRec, "removeEventListener", "dataavailable", b.onDataFn)
		_, _ = safeCallJS(b.jsRec, "removeEventListener", "error", b.onErrorFn)
		_, _ = safeCallJS(b.jsRec, "removeEventListener", "stop", b.onStopFn)

		b.onDataFn.Release()
		b.onErrorFn.Release()
		b.onStopFn.Release()
	})
}

func readJSBlobBytes(ctx context.Context, blob js.Value) ([]byte, error) {
	if blob.IsUndefined() || blob.IsNull() {
		return nil, nil
	}
	if sizeVal, err := safeGetJS(blob, "size"); err == nil && sizeVal.Type() == js.TypeNumber && sizeVal.Int() <= 0 {
		return nil, nil
	}
	p, err := safeCallJS(blob, "arrayBuffer")
	if err != nil {
		return nil, err
	}
	bufVal, err := awaitMediaPromise(ctx, p, nil)
	if err != nil {
		return nil, err
	}
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil || u8Ctor.Type() != js.TypeFunction {
		return nil, ErrUnavailable
	}
	u8, err := safeNewJS(u8Ctor, bufVal)
	if err != nil {
		return nil, err
	}
	lenVal, err := safeGetJS(u8, "byteLength")
	if err != nil || lenVal.Type() != js.TypeNumber {
		return nil, ErrUnavailable
	}
	n := lenVal.Int()
	if n <= 0 {
		return nil, nil
	}
	out := make([]byte, n)
	if err := safeCopyBytesToGo(out, u8); err != nil {
		return nil, err
	}
	return out, nil
}
