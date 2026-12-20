//go:build !js || !wasm

package parallel

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func defaultMapConcurrency() int {
	n := runtime.GOMAXPROCS(0)
	if n < 1 {
		return 1
	}
	return n
}

type nativeResult struct {
	val any
	err error
}

type nativeJob struct {
	ctx  context.Context
	run  func() (any, error)
	done chan nativeResult
}

// Pool executes TaskDef and StreamDef workloads on bounded OS-thread worker
// goroutines on native Go, and satisfies app.ParallelRunner structurally.
type Pool struct {
	reg               *Registry
	maxWorkers        int
	warmWorkers       int
	codecRoundTrip    bool
	codecRoundTripSet bool
	fallbackSig       *rx.Signal[bool]

	mu        sync.Mutex
	spawned   int
	jobs      chan nativeJob
	quit      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// NewPool creates a new native worker Pool backed by reg.
func NewPool(reg *Registry, opts ...PoolOption) *Pool {
	var cfg poolConfig
	for _, opt := range opts {
		if opt != nil {
			opt.poolOption(&cfg)
		}
	}
	maxW, warmW := resolvePoolSizing(cfg, defaultMapConcurrency(), false)

	p := &Pool{
		reg:               reg,
		maxWorkers:        maxW,
		warmWorkers:       warmW,
		codecRoundTrip:    cfg.codecRoundTrip,
		codecRoundTripSet: cfg.codecRoundTripSet,
		fallbackSig:       rx.New(false),
		jobs:              make(chan nativeJob, maxW*4),
		quit:              make(chan struct{}),
	}
	for i := 0; i < p.warmWorkers; i++ {
		p.spawnWorkerLocked()
	}
	return p
}

func (p *Pool) spawnWorkerLocked() {
	p.spawned++
	p.wg.Add(1)
	go p.workerLoop()
}

func (p *Pool) ensureWorker() {
	p.mu.Lock()
	if !p.closed.Load() && p.spawned < p.maxWorkers {
		p.spawnWorkerLocked()
	}
	p.mu.Unlock()
}

func (p *Pool) workerLoop() {
	defer p.wg.Done()
	for {
		select {
		case <-p.quit:
			return
		case job := <-p.jobs:
			p.runJob(job)
		}
	}
}

func (p *Pool) runJob(job nativeJob) {
	if job.ctx.Err() != nil {
		job.done <- nativeResult{err: job.ctx.Err()}
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			job.done <- nativeResult{err: panicToWorkerDied(rec)}
		}
	}()
	val, err := job.run()
	job.done <- nativeResult{val: val, err: err}
}

// BindRuntime attaches this Pool to ctx so TaskDef.Run, Map, StreamDef.Subscribe,
// and SyncList dispatch through it.
func (p *Pool) BindRuntime(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, poolContextKey{}, p)
}

// WorkerCount returns the number of live OS goroutine workers currently spawned
// in this pool, or 0 if the pool is nil or closed.
func (p *Pool) WorkerCount() int {
	if p == nil || p.closed.Load() {
		return 0
	}
	p.mu.Lock()
	n := p.spawned
	p.mu.Unlock()
	return n
}

// IsUsingWebWorkers reports whether the pool is backed by real browser Web Workers.
// On native Go builds this always returns false.
func (p *Pool) IsUsingWebWorkers() bool {
	return false
}

// Size returns the current number of active workers in this pool.
func (p *Pool) Size() int {
	return p.WorkerCount()
}

// IsFallbackActive reports whether the pool fell back to single-threaded execution.
// Native Go pools run on multi-core OS goroutines, so this returns false unless p is nil.
func (p *Pool) IsFallbackActive() bool {
	if p == nil {
		return true
	}
	if p.fallbackSig != nil {
		return p.fallbackSig.Peek()
	}
	return false
}

// fallbackSignalGetter returns a reactive getter reflecting IsFallbackActive().
func (p *Pool) fallbackSignalGetter() rx.Getter[bool] {
	if p == nil || p.fallbackSig == nil {
		return func(_ *rx.Track) bool { return true }
	}
	return p.fallbackSig.Get
}

// FallbackReason returns the reason the pool is not using browser Web Workers.
// On native Go builds this always returns "native".
func (p *Pool) FallbackReason() string {
	return "native"
}

// ServeWorker is a no-op on native Go (worker event loop is only used in js/wasm Web Workers).
func (p *Pool) ServeWorker(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// Close shuts down the Pool and waits for all worker goroutines and active streams to exit.
func (p *Pool) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		close(p.quit)
		p.mu.Unlock()
	})
	p.wg.Wait()
	return nil
}

func (p *Pool) resolveRoundTrip(inOK, outOK bool) (rtIn, rtOut bool, err error) {
	if p.codecRoundTripSet {
		if !p.codecRoundTrip {
			return false, false, nil
		}
		if !inOK || !outOK {
			return false, false, ErrNoCodec
		}
		return true, true, nil
	}
	return inOK, outOK, nil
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

	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("Workers", "parallel."+name, "tertiary-light", startMs, "native")
		}()
	}

	rtIn, rtOut, err := p.resolveRoundTrip(r.supportsWire())
	if err != nil {
		return nil, err
	}

	var inPayload []byte
	if rtIn {
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			return nil, err
		}
	}

	p.ensureWorker()

	job := nativeJob{
		ctx: ctx,
		run: func() (any, error) {
			switch {
			case rtIn && rtOut:
				outPayload, _, err := r.decodeAndRun(ctx, inPayload)
				if err != nil {
					return nil, err
				}
				return outPayload, nil
			case rtIn:
				din, err := r.decodeInput(inPayload)
				if err != nil {
					return nil, err
				}
				return r.runLocal(ctx, din)
			case rtOut:
				out, err := r.runLocal(ctx, in)
				if err != nil {
					return nil, err
				}
				outPayload, _, err := r.encodeOutput(out)
				if err != nil {
					return nil, err
				}
				return outPayload, nil
			default:
				return r.runLocal(ctx, in)
			}
		},
		done: make(chan nativeResult, 1),
	}

	select {
	case p.jobs <- job:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.quit:
		return nil, ErrRejected
	}

	select {
	case res := <-job.done:
		if res.err != nil {
			return nil, res.err
		}
		if rtOut {
			outPayload, _ := res.val.([]byte)
			return r.decodeOutput(outPayload)
		}
		return res.val, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.quit:
		return nil, ErrRejected
	}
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
		defer func() {
			if rec := recover(); rec != nil {
				onErr(panicToWorkerDied(rec))
			}
		}()

		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		stopWatch := context.AfterFunc(streamCtx, func() {})
		defer stopWatch()

		doneCh := make(chan struct{})
		defer close(doneCh)
		go func() {
			select {
			case <-p.quit:
				cancel()
			case <-doneCh:
			}
		}()

		emitLocal := func(msg any) error {
			if streamCtx.Err() != nil {
				return streamCtx.Err()
			}
			onMsg(msg)
			return nil
		}

		var runErr error
		switch {
		case rtIn && rtOut:
			runErr = r.decodeAndStream(streamCtx, inPayload, func(out []byte, _ bool) error {
				if streamCtx.Err() != nil {
					return streamCtx.Err()
				}
				msg, derr := r.decodeOutput(out)
				if derr != nil {
					return derr
				}
				onMsg(msg)
				return nil
			})
		case rtIn:
			din, derr := r.decodeInput(inPayload)
			if derr != nil {
				runErr = derr
			} else {
				runErr = r.runStreamLocal(streamCtx, din, emitLocal)
			}
		case rtOut:
			runErr = r.runStreamLocal(streamCtx, in, func(msg any) error {
				if streamCtx.Err() != nil {
					return streamCtx.Err()
				}
				raw, _, eerr := r.encodeOutput(msg)
				if eerr != nil {
					return eerr
				}
				decoded, derr := r.decodeOutput(raw)
				if derr != nil {
					return derr
				}
				onMsg(decoded)
				return nil
			})
		default:
			runErr = r.runStreamLocal(streamCtx, in, emitLocal)
		}
		if runErr != nil {
			onErr(runErr)
		}
	}()
}

// SharedRing is a bounded byte ring buffer providing parity between native Go
// (mutex-synchronized) and js/wasm (SharedArrayBuffer + Atomics).
type SharedRing struct {
	mu    sync.Mutex
	buf   []byte
	head  int
	tail  int
	count int
}

// NewSharedRing allocates a SharedRing with the given byte capacity.
func NewSharedRing(capacity int) (*SharedRing, error) {
	if capacity <= 0 {
		return nil, errcode.New(errcode.ParallelCOIRequired, "parallel: ring capacity must be positive", nil)
	}
	return &SharedRing{
		buf: make([]byte, capacity),
	}, nil
}

// Capacity returns the total byte capacity of the ring buffer.
func (r *SharedRing) Capacity() int {
	if r == nil {
		return 0
	}
	return len(r.buf)
}

// Len returns the number of unread bytes currently stored in the ring buffer.
func (r *SharedRing) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	n := r.count
	r.mu.Unlock()
	return n
}

// Write copies up to len(p) bytes into the ring buffer, returning the number of
// bytes written. If the ring is full and len(p) > 0, it returns (0, ErrRejected).
func (r *SharedRing) Write(p []byte) (int, error) {
	if r == nil {
		return 0, ErrRejected
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	avail := len(r.buf) - r.count
	if avail == 0 {
		return 0, ErrRejected
	}
	n := len(p)
	if n > avail {
		n = avail
	}
	first := len(r.buf) - r.tail
	if first > n {
		first = n
	}
	copy(r.buf[r.tail:r.tail+first], p[:first])
	if n > first {
		copy(r.buf[0:n-first], p[first:n])
	}
	r.tail = (r.tail + n) % len(r.buf)
	r.count += n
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
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.count == 0 {
		return 0, nil
	}
	n := len(p)
	if n > r.count {
		n = r.count
	}
	first := len(r.buf) - r.head
	if first > n {
		first = n
	}
	copy(p[:first], r.buf[r.head:r.head+first])
	if n > first {
		copy(p[first:n], r.buf[0:n-first])
	}
	r.head = (r.head + n) % len(r.buf)
	r.count -= n
	return n, nil
}

// Reset empties the ring buffer.
func (r *SharedRing) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.head = 0
	r.tail = 0
	r.count = 0
	r.mu.Unlock()
}
