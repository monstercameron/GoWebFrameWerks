//go:build js && wasm

package parallel

import (
	"context"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func (w *wasmWorker) start() bool {
	w.mu.Lock()
	if w.terminated || w.pool.closed.Load() {
		w.mu.Unlock()
		return false
	}

	worker, needsInit, ok := spawnJSWorker(w.spec)
	if !ok {
		w.mu.Unlock()
		return false
	}

	if w.readyCh == nil {
		w.readyCh = make(chan struct{})
	}
	w.ready = false
	w.restarting = false
	w.readyErr = nil
	w.jsWorker = worker

	w.onMsg = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		w.handleMessage(args[0].Get("data"))
		return nil
	})
	w.onErr = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		w.handleCrash()
		return nil
	})
	w.hasFuncs = true
	worker.Set("onmessage", w.onMsg)
	worker.Set("onerror", w.onErr)

	if needsInit {
		initMsg := map[string]any{
			"type":        "fw-init",
			"module":      w.spec.wasmModule,
			"wasmExecURL": w.spec.wasmExecURL,
		}
		worker.Call("postMessage", initMsg)
	}
	w.mu.Unlock()
	return true
}

func (w *wasmWorker) handleMessage(data js.Value) {
	if data.IsUndefined() || data.IsNull() {
		return
	}
	if readyVal := data.Get("ready"); readyVal.Type() == js.TypeBoolean {
		w.mu.Lock()
		if readyVal.Bool() {
			w.ready = true
			w.everReady = true
			w.restarting = false
			w.restarts = 0
		} else {
			if !w.everReady {
				// The worker's own init failed before it ever became ready: a
				// spawn failure, handled like onerror before ready.
				w.mu.Unlock()
				w.spawnFailed()
				return
			}
			w.restarting = false
			codeStr := data.Get("code").String()
			w.readyErr = errcode.New(errcode.ParallelNoPool, codeStr, ErrWorkerDied)
		}
		ch := w.readyCh
		w.mu.Unlock()
		if ch != nil {
			select {
			case <-ch:
			default:
				close(ch)
			}
		}
		return
	}

	msgType := data.Get("type").String()
	id := uint64(data.Get("id").Float())

	w.mu.Lock()
	pend, ok := w.pending[id]
	if ok && (msgType == "fw-res" || msgType == "fw-end") {
		delete(w.pending, id)
	}
	w.mu.Unlock()
	if !ok {
		return
	}

	switch msgType {
	case "fw-res":
		if data.Get("ok").Bool() {
			pend.done <- wasmTaskRes{payload: copyJSBytes(data.Get("payload"))}
			return
		}
		pend.done <- wasmTaskRes{err: decodeWorkerError(data)}
	case "fw-msg":
		if pend.onMsg != nil {
			pend.onMsg(copyJSBytes(data.Get("payload")))
		}
	case "fw-end":
		if pend.onEnd != nil {
			if data.Get("ok").Bool() {
				pend.onEnd(nil)
			} else {
				pend.onEnd(decodeWorkerError(data))
			}
		}
	}
}

func workerRestartBackoff(restarts int) time.Duration {
	shift := restarts - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 6 {
		shift = 6
	}
	backoff := (10 * time.Millisecond) << uint(shift)
	if backoff > time.Second {
		backoff = time.Second
	}
	return backoff
}

// handleCrash is the Worker onerror handler. A worker that never reported ready
// (everReady is false) is a spawn failure and falls back; one that died after
// ready is replaced with backoff and its in-flight task fails with
// FW-PARALLEL-WORKER-DIED.
func (w *wasmWorker) handleCrash() {
	w.mu.Lock()
	neverReady := !w.everReady
	w.mu.Unlock()
	if neverReady {
		w.spawnFailed()
		return
	}
	scheduled, exhausted, backoff := w.terminatePendingAndRelease(ErrWorkerDied, true)
	if exhausted {
		w.pool.removeWorker(w)
		return
	}
	if !scheduled {
		return
	}
	w.scheduleRestart(backoff)
}

// spawnFailed retires a worker that never reached ready. Its queued waiters
// receive errFallbackToMain, so each caller re-runs its own task on the
// main thread exactly once. The pool drops to fallback mode only when its last
// worker is gone (removeWorker), which emits FW-PARALLEL-FALLBACK once. Safe to
// call repeatedly: a second onerror for the same worker finds nothing to do.
func (w *wasmWorker) spawnFailed() {
	w.mu.Lock()
	w.readyErr = errFallbackToMain
	w.mu.Unlock()
	w.terminatePendingAndRelease(errFallbackToMain, false)
	w.pool.removeWorker(w)
}

func (w *wasmWorker) scheduleRestart(backoff time.Duration) {
	time.AfterFunc(backoff, func() {
		w.mu.Lock()
		if w.terminated || w.pool.closed.Load() {
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()

		if w.start() {
			return
		}

		w.mu.Lock()
		if w.terminated || w.pool.closed.Load() {
			w.mu.Unlock()
			return
		}
		if w.restarts >= maxWorkerRestartRetries {
			w.restarting = false
			w.terminated = true
			w.readyErr = ErrWorkerDied
			ch := w.readyCh
			w.readyCh = nil
			w.mu.Unlock()
			if ch != nil {
				select {
				case <-ch:
				default:
					close(ch)
				}
			}
			w.pool.removeWorker(w)
			return
		}
		w.restarts++
		w.restarting = true
		if w.readyCh == nil {
			w.readyCh = make(chan struct{})
		}
		w.readyErr = nil
		nextBackoff := workerRestartBackoff(w.restarts)
		w.mu.Unlock()

		w.scheduleRestart(nextBackoff)
	})
}

func (w *wasmWorker) terminate(err error) {
	w.mu.Lock()
	w.terminated = true
	w.restarting = false
	w.mu.Unlock()
	w.terminatePendingAndRelease(err, false)
}

func (w *wasmWorker) terminatePendingAndRelease(err error, prepareRestart bool) (scheduled bool, exhausted bool, backoff time.Duration) {
	w.mu.Lock()
	if prepareRestart && w.restarting && (w.jsWorker.IsUndefined() || w.jsWorker.IsNull()) {
		w.mu.Unlock()
		return false, false, 0
	}
	jw := w.jsWorker
	w.jsWorker = js.Undefined()
	w.ready = false
	oldCh := w.readyCh
	onMsg := w.onMsg
	onErr := w.onErr
	hasFuncs := w.hasFuncs
	w.onMsg = js.Func{}
	w.onErr = js.Func{}
	w.hasFuncs = false
	if prepareRestart && !w.terminated && !w.pool.closed.Load() {
		if w.restarts >= maxWorkerRestartRetries {
			w.restarting = false
			w.terminated = true
			w.readyCh = nil
			w.readyErr = ErrWorkerDied
			exhausted = true
		} else {
			w.restarts++
			w.restarting = true
			w.readyCh = make(chan struct{})
			w.readyErr = nil
			backoff = workerRestartBackoff(w.restarts)
			scheduled = true
		}
	} else {
		w.restarting = false
		w.readyCh = nil
		if w.readyErr == nil {
			w.readyErr = err
		}
	}
	pending := w.pending
	w.pending = make(map[uint64]*wasmPending)
	w.mu.Unlock()

	if oldCh != nil {
		select {
		case <-oldCh:
		default:
			close(oldCh)
		}
	}
	if !jw.IsUndefined() && !jw.IsNull() {
		jw.Set("onmessage", js.Null())
		jw.Set("onerror", js.Null())
		jw.Call("terminate")
	}
	if hasFuncs {
		onMsg.Release()
		onErr.Release()
	}
	for _, p := range pending {
		if p.isStream {
			if p.onEnd != nil {
				p.onEnd(err)
			}
		} else {
			p.done <- wasmTaskRes{err: err}
		}
	}
	return scheduled, exhausted, backoff
}

func (w *wasmWorker) waitReady(ctx context.Context) (js.Value, error) {
	for {
		w.mu.Lock()
		if w.pool.closed.Load() {
			w.mu.Unlock()
			return js.Undefined(), ErrRejected
		}
		if w.terminated {
			readyErr := w.readyErr
			w.mu.Unlock()
			if readyErr != nil {
				return js.Undefined(), readyErr
			}
			return js.Undefined(), ErrRejected
		}
		if w.ready && !w.restarting && !w.jsWorker.IsUndefined() && !w.jsWorker.IsNull() {
			jw := w.jsWorker
			w.mu.Unlock()
			return jw, nil
		}
		ch := w.readyCh
		readyErr := w.readyErr
		w.mu.Unlock()

		if ch == nil {
			if readyErr != nil {
				return js.Undefined(), readyErr
			}
			return js.Undefined(), ErrWorkerDied
		}

		select {
		case <-ch:
			w.mu.Lock()
			if w.pool.closed.Load() {
				w.mu.Unlock()
				return js.Undefined(), ErrRejected
			}
			if w.restarting && w.readyCh != nil && w.readyCh != ch {
				w.mu.Unlock()
				continue
			}
			if w.readyErr != nil {
				err := w.readyErr
				w.mu.Unlock()
				return js.Undefined(), err
			}
			if w.terminated {
				w.mu.Unlock()
				return js.Undefined(), ErrRejected
			}
			if !w.ready || w.jsWorker.IsUndefined() || w.jsWorker.IsNull() {
				w.mu.Unlock()
				return js.Undefined(), ErrWorkerDied
			}
			jw := w.jsWorker
			w.mu.Unlock()
			return jw, nil
		case <-ctx.Done():
			return js.Undefined(), ctx.Err()
		case <-w.pool.quit:
			return js.Undefined(), ErrRejected
		}
	}
}

func (w *wasmWorker) postRun(jw js.Value, id uint64, name string, payload []byte, transferable bool, stream bool) {
	u8 := js.Global().Get("Uint8Array").New(len(payload))
	if len(payload) > 0 {
		js.CopyBytesToJS(u8, payload)
	}
	msg := map[string]any{
		"type":    "fw-run",
		"id":      float64(id),
		"task":    name,
		"payload": u8,
		"stream":  stream,
	}
	if transferable {
		transfers := js.Global().Get("Array").New(u8.Get("buffer"))
		jw.Call("postMessage", msg, transfers)
		return
	}
	jw.Call("postMessage", msg)
}

func (w *wasmWorker) postCancel(id uint64) {
	w.mu.Lock()
	jw := w.jsWorker
	ready := w.ready
	w.mu.Unlock()
	if ready && !jw.IsUndefined() && !jw.IsNull() {
		jw.Call("postMessage", map[string]any{
			"type": "fw-cancel",
			"id":   float64(id),
		})
	}
}
