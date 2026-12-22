//go:build js && wasm

package parallel

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// ServeWorker runs the Web Worker message dispatch loop, executing incoming
// tasks and streams on per-task goroutines until ctx is cancelled.
func (p *Pool) ServeWorker(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		mu     sync.Mutex
		active = make(map[uint64]context.CancelFunc)
	)

	onMsg := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := args[0].Get("data")
		if data.IsUndefined() || data.IsNull() {
			return nil
		}
		msgType := data.Get("type").String()
		id := uint64(data.Get("id").Float())

		switch msgType {
		case "fw-cancel":
			mu.Lock()
			cancel := active[id]
			mu.Unlock()
			if cancel != nil {
				cancel()
			}
		case "fw-run":
			name := data.Get("task").String()
			stream := data.Get("stream").Bool()
			payload := copyJSBytes(data.Get("payload"))

			taskCtx, cancel := context.WithCancel(ctx)
			mu.Lock()
			active[id] = cancel
			mu.Unlock()

			go func() {
				defer func() {
					mu.Lock()
					delete(active, id)
					mu.Unlock()
					cancel()
				}()
				defer func() {
					if rec := recover(); rec != nil {
						postWorkerFailure(id, stream, false, true, panicToWorkerDied(rec).Error())
					}
				}()

				if stream {
					sr, ok := p.reg.lookupStream(name)
					if !ok {
						postWorkerFailure(id, true, true, false, ErrUnknownTask.Error())
						return
					}
					err := sr.decodeAndStream(taskCtx, payload, func(out []byte, transferable bool) error {
						postWorkerChunk(id, out, transferable)
						return nil
					})
					if err != nil {
						postWorkerFailure(id, true, false, false, err.Error())
						return
					}
					js.Global().Call("postMessage", map[string]any{
						"type": "fw-end",
						"id":   float64(id),
						"ok":   true,
					})
					return
				}

				tr, ok := p.reg.lookupTask(name)
				if !ok {
					postWorkerFailure(id, false, true, false, ErrUnknownTask.Error())
					return
				}
				out, transferable, err := tr.decodeAndRun(taskCtx, payload)
				if err != nil {
					postWorkerFailure(id, false, false, false, err.Error())
					return
				}
				postWorkerResult(id, out, transferable)
			}()
		}
		return nil
	})
	pm := js.Global().Get("postMessage")
	if pm.Type() != js.TypeFunction {
		onMsg.Release()
		return nil
	}
	js.Global().Set("onmessage", onMsg)
	defer func() {
		js.Global().Set("onmessage", js.Null())
		onMsg.Release()
	}()
	pm.Invoke(map[string]any{"ready": true})

	<-ctx.Done()

	mu.Lock()
	for _, cancel := range active {
		cancel()
	}
	mu.Unlock()
	return nil
}

func postWorkerResult(id uint64, payload []byte, transferable bool) {
	u8 := js.Global().Get("Uint8Array").New(len(payload))
	if len(payload) > 0 {
		js.CopyBytesToJS(u8, payload)
	}
	msg := map[string]any{
		"type":    "fw-res",
		"id":      float64(id),
		"ok":      true,
		"payload": u8,
	}
	if transferable {
		transfers := js.Global().Get("Array").New(u8.Get("buffer"))
		js.Global().Call("postMessage", msg, transfers)
		return
	}
	js.Global().Call("postMessage", msg)
}

func postWorkerChunk(id uint64, payload []byte, transferable bool) {
	u8 := js.Global().Get("Uint8Array").New(len(payload))
	if len(payload) > 0 {
		js.CopyBytesToJS(u8, payload)
	}
	msg := map[string]any{
		"type":    "fw-msg",
		"id":      float64(id),
		"payload": u8,
	}
	if transferable {
		transfers := js.Global().Get("Array").New(u8.Get("buffer"))
		js.Global().Call("postMessage", msg, transfers)
		return
	}
	js.Global().Call("postMessage", msg)
}

func postWorkerFailure(id uint64, stream bool, unknown bool, died bool, errMsg string) {
	msgType := "fw-res"
	if stream {
		msgType = "fw-end"
	}
	js.Global().Call("postMessage", map[string]any{
		"type":    msgType,
		"id":      float64(id),
		"ok":      false,
		"unknown": unknown,
		"died":    died,
		"err":     errMsg,
	})
}

func copyJSBytes(u8 js.Value) []byte {
	if u8.IsUndefined() || u8.IsNull() {
		return nil
	}
	n := u8.Get("byteLength").Int()
	if n <= 0 {
		return nil
	}
	out := make([]byte, n)
	js.CopyBytesToGo(out, u8)
	return out
}

func decodeWorkerError(data js.Value) error {
	if data.Get("unknown").Bool() {
		return ErrUnknownTask
	}
	if data.Get("died").Bool() {
		return ErrWorkerDied
	}
	return errcode.New(errcode.ParallelWorkerDied, data.Get("err").String(), nil)
}
