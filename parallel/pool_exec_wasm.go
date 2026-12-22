//go:build js && wasm

package parallel

import (
	"context"
	"errors"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func (p *Pool) acquireReadyWorkerAndRegister(ctx context.Context, id uint64, pend *wasmPending) (*wasmWorker, js.Value, error) {
	w, err := p.pickWorker()
	if err != nil {
		return nil, js.Undefined(), err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, js.Undefined(), err
		}
		jw, err := w.waitReady(ctx)
		if err != nil {
			return nil, js.Undefined(), err
		}
		w.mu.Lock()
		if w.terminated || p.closed.Load() {
			w.mu.Unlock()
			return nil, js.Undefined(), ErrRejected
		}
		if w.ready && !w.jsWorker.IsUndefined() && !w.jsWorker.IsNull() && w.jsWorker.Equal(jw) {
			w.pending[id] = pend
			w.mu.Unlock()
			return w, jw, nil
		}
		w.mu.Unlock()
	}
}

func (p *Pool) resolveRoundTrip(inOK, outOK bool) (rtIn, rtOut bool, err error) {
	return resolvePoolRoundTrip(p.codecRoundTrip, p.codecRoundTripSet, inOK, outOK)
}

func (p *Pool) execTask(ctx context.Context, name string, r taskRunner, in any) (any, error) {
	devhook.AssertNotInEventDispatch(ctx, "parallel.Run")
	if p.closed.Load() {
		return nil, ErrRejected
	}
	if p.reg != nil {
		if _, ok := p.reg.lookupTask(name); !ok {
			return nil, ErrUnknownTask
		}
	}
	var devStartMs float64
	var devMode string
	if devhook.Enabled {
		devStartMs = devhook.NowMs()
		devMode = "worker"
		defer func() {
			devhook.TraceSpan("Workers", "parallel."+name, "tertiary-light", devStartMs, devMode)
		}()
	}
	if !p.isWorkerMode() {
		if devhook.Enabled {
			devMode = "fallback"
		}
		rtIn, rtOut, err := p.resolveRoundTrip(r.supportsWire())
		if err != nil {
			return nil, err
		}
		return runFallbackTaskRT(ctx, p.quit, r, in, rtIn, rtOut)
	}
	if p.codecRoundTripSet && p.codecRoundTrip {
		if _, _, err := p.resolveRoundTrip(r.supportsWire()); err != nil {
			return nil, err
		}
	}

	payload, transferable, err := r.encodeInput(in)
	if err != nil {
		return nil, err
	}

	id := p.nextReqID.Add(1)
	pend := &wasmPending{
		done: make(chan wasmTaskRes, 1),
	}
	w, jw, err := p.acquireReadyWorkerAndRegister(ctx, id, pend)
	if err != nil {
		if errors.Is(err, errFallbackToMain) {
			if devhook.Enabled {
				devMode = "fallback"
			}
			rtIn, rtOut, rerr := p.resolveRoundTrip(r.supportsWire())
			if rerr != nil {
				return nil, rerr
			}
			return runFallbackTaskRT(ctx, p.quit, r, in, rtIn, rtOut)
		}
		return nil, err
	}

	w.postRun(jw, id, name, payload, transferable, false)

	select {
	case res := <-pend.done:
		if errors.Is(res.err, errFallbackToMain) {
			// The worker failed before it could run this task; run it here once.
			if devhook.Enabled {
				devMode = "fallback"
			}
			rtIn, rtOut, rerr := p.resolveRoundTrip(r.supportsWire())
			if rerr != nil {
				return nil, rerr
			}
			return runFallbackTaskRT(ctx, p.quit, r, in, rtIn, rtOut)
		}
		if res.err != nil {
			return nil, res.err
		}
		return r.decodeOutput(res.payload)
	case <-ctx.Done():
		w.mu.Lock()
		delete(w.pending, id)
		w.mu.Unlock()
		w.postCancel(id)
		return nil, ctx.Err()
	case <-p.quit:
		w.mu.Lock()
		delete(w.pending, id)
		w.mu.Unlock()
		return nil, ErrRejected
	}
}

func (p *Pool) execStreamFallback(ctx context.Context, r streamRunner, in any, onMsg func(any), onErr func(error)) {
	rtIn, rtOut, err := p.resolveRoundTrip(r.supportsWire())
	if err != nil {
		onErr(err)
		return
	}
	var inPayload []byte
	if rtIn {
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			onErr(err)
			return
		}
	}
	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		onErr(ErrRejected)
		return
	}
	p.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.wg.Done()
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		doneCh := make(chan struct{})
		defer close(doneCh)
		go func() {
			select {
			case <-p.quit:
				cancel()
			case <-doneCh:
			}
		}()
		runFallbackStreamSync(streamCtx, r, in, inPayload, rtIn, rtOut, onMsg, onErr)
	}()
}

func (p *Pool) execStream(ctx context.Context, name string, r streamRunner, in any, onMsg func(any), onErr func(error)) {
	if p.closed.Load() {
		onErr(ErrRejected)
		return
	}
	if p.reg != nil {
		if _, ok := p.reg.lookupStream(name); !ok {
			onErr(ErrUnknownTask)
			return
		}
	}
	if !p.isWorkerMode() {
		p.execStreamFallback(ctx, r, in, onMsg, onErr)
		return
	}
	if p.codecRoundTripSet && p.codecRoundTrip {
		if _, _, err := p.resolveRoundTrip(r.supportsWire()); err != nil {
			onErr(err)
			return
		}
	}

	payload, transferable, err := r.encodeInput(in)
	if err != nil {
		onErr(err)
		return
	}

	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		onErr(ErrRejected)
		return
	}
	p.wg.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.wg.Done()

		id := p.nextReqID.Add(1)
		endCh := make(chan error, 1)
		var endOnce sync.Once
		sendEnd := func(e error) {
			endOnce.Do(func() {
				endCh <- e
			})
		}

		var w *wasmWorker
		pend := &wasmPending{
			isStream: true,
			onMsg: func(raw []byte) {
				msg, derr := r.decodeOutput(raw)
				if derr != nil {
					w.mu.Lock()
					delete(w.pending, id)
					w.mu.Unlock()
					w.postCancel(id)
					sendEnd(derr)
					return
				}
				onMsg(msg)
			},
			onEnd: func(e error) {
				sendEnd(e)
			},
		}

		var jw js.Value
		var err error
		w, jw, err = p.acquireReadyWorkerAndRegister(ctx, id, pend)
		if err != nil {
			if errors.Is(err, errFallbackToMain) {
				p.execStreamFallback(ctx, r, in, onMsg, onErr)
				return
			}
			onErr(err)
			return
		}

		w.postRun(jw, id, name, payload, transferable, true)

		select {
		case err := <-endCh:
			if errors.Is(err, errFallbackToMain) {
				p.execStreamFallback(ctx, r, in, onMsg, onErr)
				return
			}
			if err != nil {
				onErr(err)
			}
		case <-ctx.Done():
			w.mu.Lock()
			delete(w.pending, id)
			w.mu.Unlock()
			w.postCancel(id)
			onErr(ctx.Err())
		case <-p.quit:
			w.mu.Lock()
			delete(w.pending, id)
			w.mu.Unlock()
			onErr(ErrRejected)
		}
	}()
}
