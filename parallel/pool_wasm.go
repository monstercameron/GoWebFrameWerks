//go:build js && wasm

package parallel

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var errFallbackToMain = errors.New("parallel: fallback to main thread")

type wasmLoaderSpec struct {
	loader      js.Value
	hasSpawnFn  bool
	workerURL   string
	wasmModule  js.Value
	wasmExecURL string
}

func defaultMapConcurrency() int {
	nav := js.Global().Get("navigator")
	if !nav.IsUndefined() && !nav.IsNull() {
		hc := nav.Get("hardwareConcurrency")
		if hc.Type() == js.TypeNumber {
			n := hc.Int() - 1
			if n > 4 {
				n = 4
			}
			if n >= 1 {
				return n
			}
		}
	}
	return 1
}

// detectLoaderConfig detects real Web Worker support via window.__FW_LOADER__
// without requiring crossOriginIsolated (COI is only required for SharedRing).
// It supports both window.__FW_LOADER__.spawnWorker() and the explicit
// workerURL/loaderURL + wasmModule/module + wasmExecURL fields.
func detectLoaderConfig() (spec wasmLoaderSpec, fallbackReason string) {
	workerCtor := js.Global().Get("Worker")
	if workerCtor.IsUndefined() || workerCtor.IsNull() {
		return wasmLoaderSpec{}, "worker_unavailable"
	}
	l := js.Global().Get("__FW_LOADER__")
	if l.IsUndefined() || l.IsNull() {
		win := js.Global().Get("window")
		if !win.IsUndefined() && !win.IsNull() {
			l = win.Get("__FW_LOADER__")
		}
	}
	if l.IsUndefined() || l.IsNull() {
		return wasmLoaderSpec{}, "no_loader"
	}

	if fn := l.Get("spawnWorker"); fn.Type() == js.TypeFunction {
		spec.loader = l
		spec.hasSpawnFn = true
	}

	var urlVal js.Value
	if v := l.Get("workerURL"); v.Type() == js.TypeString && v.String() != "" {
		urlVal = v
	} else if v := l.Get("loaderURL"); v.Type() == js.TypeString && v.String() != "" {
		urlVal = v
	}
	var modVal js.Value
	if v := l.Get("wasmModule"); !v.IsUndefined() && !v.IsNull() {
		modVal = v
	} else if v := l.Get("module"); !v.IsUndefined() && !v.IsNull() {
		modVal = v
	} else if v := js.Global().Get("__FW_WASM_MODULE__"); !v.IsUndefined() && !v.IsNull() {
		modVal = v
	}
	execVal := l.Get("wasmExecURL")
	if !urlVal.IsUndefined() && !modVal.IsUndefined() && execVal.Type() == js.TypeString && execVal.String() != "" {
		spec.loader = l
		spec.workerURL = urlVal.String()
		spec.wasmModule = modVal
		spec.wasmExecURL = execVal.String()
	}

	if !spec.hasSpawnFn && spec.workerURL == "" {
		return wasmLoaderSpec{}, "no_loader"
	}
	return spec, ""
}

func spawnJSWorker(spec wasmLoaderSpec) (worker js.Value, needsInit bool, ok bool) {
	if spec.hasSpawnFn {
		func() {
			defer func() {
				_ = recover()
			}()
			w := spec.loader.Call("spawnWorker")
			if !w.IsUndefined() && !w.IsNull() && w.Type() == js.TypeObject {
				worker = w
				needsInit = false
				ok = true
			}
		}()
		if ok {
			return worker, needsInit, true
		}
	}

	if spec.workerURL != "" && !spec.wasmModule.IsUndefined() && !spec.wasmModule.IsNull() && spec.wasmExecURL != "" {
		func() {
			defer func() {
				_ = recover()
			}()
			w := js.Global().Get("Worker").New(spec.workerURL)
			if !w.IsUndefined() && !w.IsNull() && w.Type() == js.TypeObject {
				worker = w
				needsInit = true
				ok = true
			}
		}()
		if ok {
			return worker, needsInit, true
		}
	}

	return js.Undefined(), false, false
}

type wasmPending struct {
	isStream bool
	done     chan wasmTaskRes
	onMsg    func([]byte)
	onEnd    func(error)
}

type wasmTaskRes struct {
	payload []byte
	err     error
}

const maxWorkerRestartRetries = 6

type wasmWorker struct {
	id         int
	pool       *Pool
	spec       wasmLoaderSpec
	mu         sync.Mutex
	jsWorker   js.Value
	ready      bool
	everReady  bool
	restarting bool
	readyCh    chan struct{}
	readyErr   error
	pending    map[uint64]*wasmPending
	onMsg      js.Func
	onErr      js.Func
	hasFuncs   bool
	restarts   int
	terminated bool
}

// Pool executes TaskDef and StreamDef workloads on a self-spawning Web Worker
// pool on js/wasm (falling back to in-process goroutines when Web Workers or
// __FW_LOADER__ are unavailable), and satisfies app.ParallelRunner structurally.
type Pool struct {
	reg               *Registry
	maxWorkers        int
	warmWorkers       int
	codecRoundTrip    bool
	codecRoundTripSet bool
	spec              wasmLoaderSpec

	mu             sync.Mutex
	workerMode     bool
	fallbackReason string
	fallbackSig    *rx.Signal[bool]
	workers        []*wasmWorker
	warnOnce       sync.Once
	nextWorker     atomic.Uint64
	nextReqID      atomic.Uint64
	quit           chan struct{}
	closed         atomic.Bool
	closeOnce      sync.Once
	wg             sync.WaitGroup
}

// NewPool creates a new Web Worker Pool backed by reg.
func NewPool(reg *Registry, opts ...PoolOption) *Pool {
	var cfg poolConfig
	for _, opt := range opts {
		if opt != nil {
			opt.poolOption(&cfg)
		}
	}
	maxW, warmW := resolvePoolSizing(cfg, defaultMapConcurrency(), true)

	spec, reason := detectLoaderConfig()
	p := &Pool{
		reg:               reg,
		maxWorkers:        maxW,
		warmWorkers:       warmW,
		workerMode:        reason == "",
		fallbackReason:    reason,
		fallbackSig:       rx.New(reason != ""),
		codecRoundTrip:    cfg.codecRoundTrip,
		codecRoundTripSet: cfg.codecRoundTripSet,
		spec:              spec,
		quit:              make(chan struct{}),
	}
	if !p.workerMode {
		p.warnFallback(p.fallbackReason)
		return p
	}
	if p.warmWorkers > 0 {
		p.mu.Lock()
		for i := 0; i < p.warmWorkers; i++ {
			w := p.newWorkerLocked(i)
			if w.start() {
				p.workers = append(p.workers, w)
			}
		}
		if len(p.workers) == 0 {
			p.workerMode = false
			p.fallbackReason = "spawn_failed"
		}
		fallback := !p.workerMode
		fallbackReason := p.fallbackReason
		p.mu.Unlock()
		if fallback {
			p.fallbackSig.Set(true)
			p.warnFallback(fallbackReason)
		}
	}
	return p
}

func (p *Pool) warnFallback(reason string) {
	if devhook.Enabled {
		devhook.TraceMarker("Workers", string(errcode.ParallelFallbackAlias), "error", reason)
	}
	if isProduction {
		return
	}
	p.warnOnce.Do(func() {
		con := js.Global().Get("console")
		if con.IsUndefined() || con.IsNull() {
			return
		}
		warn := con.Get("warn")
		if warn.Type() != js.TypeFunction {
			return
		}
		con.Call("warn", formatFallbackWarning(reason))
	})
}

// Size returns the current number of active workers in this pool.
func (p *Pool) Size() int {
	return p.WorkerCount()
}

// IsFallbackActive reports whether the pool is running in single-threaded main-thread
// fallback mode because Web Workers are unavailable or failed to spawn.
func (p *Pool) IsFallbackActive() bool {
	if p == nil {
		return true
	}
	if p.fallbackSig != nil {
		return p.fallbackSig.Peek()
	}
	p.mu.Lock()
	fallback := !p.workerMode
	p.mu.Unlock()
	return fallback
}

// fallbackSignalGetter returns a reactive getter that is true when the pool is running
// in single-threaded fallback mode and updates automatically if workers fail at runtime.
func (p *Pool) fallbackSignalGetter() rx.Getter[bool] {
	if p == nil || p.fallbackSig == nil {
		return func(_ *rx.Track) bool { return true }
	}
	return p.fallbackSig.Get
}

// WorkerCount returns the number of live real Web Workers currently active in
// this pool, or 0 if the pool is nil, closed, or fell back to the main thread.
func (p *Pool) WorkerCount() int {
	if p == nil || p.closed.Load() {
		return 0
	}
	p.mu.Lock()
	if !p.workerMode {
		p.mu.Unlock()
		return 0
	}
	workers := make([]*wasmWorker, len(p.workers))
	copy(workers, p.workers)
	p.mu.Unlock()

	live := 0
	for _, w := range workers {
		w.mu.Lock()
		if !w.terminated && !w.jsWorker.IsUndefined() && !w.jsWorker.IsNull() {
			live++
		}
		w.mu.Unlock()
	}
	return live
}

// IsUsingWebWorkers reports whether this pool is executing on real browser Web Workers.
// Returns false on main-thread fallback or after Close.
func (p *Pool) IsUsingWebWorkers() bool {
	if p == nil || p.closed.Load() {
		return false
	}
	p.mu.Lock()
	mode := p.workerMode
	p.mu.Unlock()
	if !mode {
		return false
	}
	return p.WorkerCount() > 0
}

// FallbackReason returns "" when real Web Workers are active, or one of
// "no_loader", "worker_unavailable", or "spawn_failed" when running on
// main-thread fallback goroutines.
func (p *Pool) FallbackReason() string {
	if p == nil {
		return "no_loader"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.workerMode {
		return ""
	}
	return p.fallbackReason
}

// BindRuntime attaches this Pool to ctx so TaskDef.Run, Map, StreamDef.Subscribe,
// and SyncList dispatch through it.
func (p *Pool) BindRuntime(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, poolContextKey{}, p)
}

// Close terminates all spawned Web Workers, releases JS callbacks, and waits
// for any fallback goroutines to exit.
func (p *Pool) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		close(p.quit)
		workers := p.workers
		p.workers = nil
		p.mu.Unlock()

		for _, w := range workers {
			w.terminate(ErrRejected)
		}
	})
	p.wg.Wait()
	return nil
}

func (p *Pool) newWorkerLocked(id int) *wasmWorker {
	return &wasmWorker{
		id:      id,
		pool:    p,
		spec:    p.spec,
		pending: make(map[uint64]*wasmPending),
	}
}

func (p *Pool) isWorkerMode() bool {
	p.mu.Lock()
	mode := p.workerMode
	p.mu.Unlock()
	return mode
}

func (p *Pool) pickWorker() (*wasmWorker, error) {
	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		return nil, ErrRejected
	}
	if !p.workerMode {
		p.mu.Unlock()
		return nil, errFallbackToMain
	}
	if len(p.workers) < p.maxWorkers {
		w := p.newWorkerLocked(len(p.workers))
		if w.start() {
			p.workers = append(p.workers, w)
			p.mu.Unlock()
			return w, nil
		}
		if len(p.workers) == 0 {
			p.workerMode = false
			p.fallbackReason = "spawn_failed"
			p.mu.Unlock()
			p.fallbackSig.Set(true)
			p.warnFallback("spawn_failed")
			return nil, errFallbackToMain
		}
	}
	n := len(p.workers)
	start := p.nextWorker.Add(1) % uint64(n)
	var fallback *wasmWorker
	for i := 0; i < n; i++ {
		cand := p.workers[(int(start)+i)%n]
		cand.mu.Lock()
		ready := cand.ready && !cand.restarting && !cand.terminated && !cand.jsWorker.IsUndefined() && !cand.jsWorker.IsNull()
		restarting := cand.restarting
		cand.mu.Unlock()
		if ready {
			p.mu.Unlock()
			return cand, nil
		}
		if fallback == nil && !restarting {
			fallback = cand
		}
	}
	if fallback == nil {
		fallback = p.workers[start]
	}
	p.mu.Unlock()
	return fallback, nil
}

func (p *Pool) removeWorker(target *wasmWorker) {
	p.mu.Lock()
	removed := false
	for i, w := range p.workers {
		if w == target {
			p.workers = append(p.workers[:i], p.workers[i+1:]...)
			removed = true
			break
		}
	}
	fallback := false
	if removed && len(p.workers) == 0 && !p.closed.Load() && p.workerMode {
		p.workerMode = false
		p.fallbackReason = "spawn_failed"
		fallback = true
	}
	p.mu.Unlock()
	if fallback {
		p.fallbackSig.Set(true)
		p.warnFallback("spawn_failed")
	}
}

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

// SharedRing is a SharedArrayBuffer + Atomics bounded byte ring buffer on js/wasm.
// NewSharedRing returns ErrCOIRequired when crossOriginIsolated is false.
type SharedRing struct {
	sab     js.Value
	ctrl    js.Value
	data    js.Value
	atomics js.Value
	cap     int
}

const (
	ringHeadIdx  = 0
	ringTailIdx  = 1
	ringCountIdx = 2
	ringLockIdx  = 3
	ringHeaderSz = 16
)

// NewSharedRing allocates a SharedArrayBuffer-backed ring buffer of capacity bytes.
// Returns ErrCOIRequired if !self.crossOriginIsolated or SharedArrayBuffer is unavailable.
func NewSharedRing(capacity int) (*SharedRing, error) {
	if capacity <= 0 {
		return nil, errcode.New(errcode.ParallelCOIRequired, "parallel: ring capacity must be positive", nil)
	}
	if !js.Global().Get("crossOriginIsolated").Truthy() {
		return nil, ErrCOIRequired
	}
	sabCtor := js.Global().Get("SharedArrayBuffer")
	atomics := js.Global().Get("Atomics")
	if sabCtor.IsUndefined() || sabCtor.IsNull() || atomics.IsUndefined() || atomics.IsNull() {
		return nil, ErrCOIRequired
	}

	sab := sabCtor.New(ringHeaderSz + capacity)
	ctrl := js.Global().Get("Int32Array").New(sab, 0, 4)
	data := js.Global().Get("Uint8Array").New(sab, ringHeaderSz, capacity)
	return &SharedRing{
		sab:     sab,
		ctrl:    ctrl,
		data:    data,
		atomics: atomics,
		cap:     capacity,
	}, nil
}

func (r *SharedRing) lock() {
	for r.atomics.Call("compareExchange", r.ctrl, ringLockIdx, 0, 1).Int() != 0 {
		runtime.Gosched()
	}
}

func (r *SharedRing) unlock() {
	r.atomics.Call("store", r.ctrl, ringLockIdx, 0)
}

// Capacity returns the total byte capacity of the ring buffer.
func (r *SharedRing) Capacity() int {
	if r == nil {
		return 0
	}
	return r.cap
}

// Len returns the number of unread bytes currently stored in the ring buffer.
func (r *SharedRing) Len() int {
	if r == nil {
		return 0
	}
	return r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
}

// Write copies up to len(p) bytes into the ring buffer.
func (r *SharedRing) Write(p []byte) (int, error) {
	if r == nil {
		return 0, ErrRejected
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.lock()
	defer r.unlock()

	count := r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
	avail := r.cap - count
	if avail <= 0 {
		return 0, ErrRejected
	}
	n := len(p)
	if n > avail {
		n = avail
	}
	tail := r.atomics.Call("load", r.ctrl, ringTailIdx).Int()
	for i := 0; i < n; i++ {
		r.data.SetIndex((tail+i)%r.cap, p[i])
	}
	r.atomics.Call("store", r.ctrl, ringTailIdx, (tail+n)%r.cap)
	r.atomics.Call("add", r.ctrl, ringCountIdx, n)
	r.atomics.Call("notify", r.ctrl, ringCountIdx, 1)
	return n, nil
}

// Read copies up to len(p) unread bytes from the ring buffer.
func (r *SharedRing) Read(p []byte) (int, error) {
	if r == nil {
		return 0, ErrRejected
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.lock()
	defer r.unlock()

	count := r.atomics.Call("load", r.ctrl, ringCountIdx).Int()
	if count <= 0 {
		return 0, nil
	}
	n := len(p)
	if n > count {
		n = count
	}
	head := r.atomics.Call("load", r.ctrl, ringHeadIdx).Int()
	for i := 0; i < n; i++ {
		p[i] = byte(r.data.Index((head + i) % r.cap).Int())
	}
	r.atomics.Call("store", r.ctrl, ringHeadIdx, (head+n)%r.cap)
	r.atomics.Call("sub", r.ctrl, ringCountIdx, n)
	return n, nil
}

// Reset empties the ring buffer.
func (r *SharedRing) Reset() {
	if r == nil {
		return
	}
	r.lock()
	defer r.unlock()
	r.atomics.Call("store", r.ctrl, ringHeadIdx, 0)
	r.atomics.Call("store", r.ctrl, ringTailIdx, 0)
	r.atomics.Call("store", r.ctrl, ringCountIdx, 0)
}
