//go:build js && wasm

package parallel

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"syscall/js"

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
