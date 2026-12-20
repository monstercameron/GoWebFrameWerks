// Package parallel provides true multi-core CPU parallelism with identical
// semantics on native Go (bounded OS-thread worker goroutines) and js/wasm
// (same-binary self-spawning Web Worker pool with zero extra .wasm downloads).
package parallel

import (
	"context"
	"errors"
	"math"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Sentinel errors returned by Pool, TaskDef, StreamDef, and SharedRing operations.
var (
	ErrWorkerDied  = errcode.New(errcode.ParallelWorkerDied, "parallel worker crashed or terminated", nil)
	ErrUnknownTask = errors.New("parallel: unknown task")
	ErrRejected    = errors.New("parallel: task rejected")
	ErrCOIRequired = errcode.New(errcode.ParallelCOIRequired, "SharedArrayBuffer requires cross-origin isolation", nil)
	ErrNoCodec     = errcode.New(errcode.ParallelNoCodec, "parallel: task payload requires WithCodec for wire round-trip", ErrRejected)
)

// Bytes is a byte slice whose ownership transfers on send across worker boundaries.
// On js/wasm it is sent as a Transferable ArrayBuffer; on both native and js/wasm
// the sender slice is cleared on send to prevent post-transfer reuse or data races.
type Bytes []byte

// takeBytes clones b for the receiver and clears b's backing storage on the sender.
func takeBytes(b Bytes) Bytes {
	if len(b) == 0 {
		return nil
	}
	cp := make(Bytes, len(b))
	copy(cp, b)
	clear(b)
	return cp
}

// transferInput transfers ownership of Bytes (or *Bytes) on send so callers cannot
// observe or mutate sent buffers after dispatch on either native or js/wasm.
func transferInput[In any](in In) In {
	switch v := any(in).(type) {
	case Bytes:
		cp := takeBytes(v)
		return any(cp).(In)
	case *Bytes:
		if v == nil {
			return in
		}
		cp := takeBytes(*v)
		*v = nil
		return any(&cp).(In)
	default:
		return in
	}
}

type poolContextKey struct{}
type interceptorContextKey struct{}

// TaskInterceptor intercepts TaskDef execution for deterministic testing
// (such as testkit.MockTask and testkit.DeferredTask). Returning handled=true
// short-circuits Pool execution and returns (out, err).
type TaskInterceptor func(ctx context.Context, name string, in any) (out any, err error, handled bool)

// WithTaskInterceptor attaches a TaskInterceptor to ctx.
// Multiple interceptors chain in LIFO order (innermost/latest runs first).
func WithTaskInterceptor(ctx context.Context, fn TaskInterceptor) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	prev, _ := ctx.Value(interceptorContextKey{}).(TaskInterceptor)
	if prev == nil {
		return context.WithValue(ctx, interceptorContextKey{}, fn)
	}
	chained := func(c context.Context, name string, in any) (any, error, bool) {
		if out, err, handled := fn(c, name, in); handled {
			return out, err, true
		}
		return prev(c, name, in)
	}
	return context.WithValue(ctx, interceptorContextKey{}, TaskInterceptor(chained))
}

func poolFromContext(ctx context.Context) (*Pool, bool) {
	if ctx == nil {
		return nil, false
	}
	p, ok := ctx.Value(poolContextKey{}).(*Pool)
	return p, ok && p != nil
}

// TaskOption configures a TaskDef or StreamDef created by Define / DefineStream.
type TaskOption interface {
	taskOption(*taskConfig)
}

type taskConfig struct {
	codec rx.Codec
}

type taskOptionFn func(*taskConfig)

func (f taskOptionFn) taskOption(c *taskConfig) { f(c) }

// WithCodec attaches a zero-reflection rx.Codec for custom In/Out wire encoding
// across js/wasm Web Worker boundaries.
func WithCodec(c rx.Codec) TaskOption {
	return taskOptionFn(func(cfg *taskConfig) {
		cfg.codec = c
	})
}

// PoolOption configures a *Pool created by NewPool.
type PoolOption interface {
	poolOption(*poolConfig)
}

const maxMinWorkers = 16

type poolConfig struct {
	maxWorkers        int
	maxWorkersSet     bool
	minWorkers        int
	warmWorkers       int
	warmWorkersSet    bool
	codecRoundTrip    bool
	codecRoundTripSet bool
}

type poolOptionFn func(*poolConfig)

func (f poolOptionFn) poolOption(c *poolConfig) { f(c) }

// WithMaxWorkers sets the upper bound on concurrent workers in the pool.
func WithMaxWorkers(n int) PoolOption {
	return poolOptionFn(func(c *poolConfig) {
		if n > 0 {
			c.maxWorkers = n
			c.maxWorkersSet = true
		}
	})
}

// WithMinWorkers sets the minimum worker floor for the pool (clamped to [1, 16]).
// On 2-core devices where the default cores-1 heuristic yields 1 worker, apps can
// opt into WithMinWorkers(2) when memory permits.
func WithMinWorkers(n int) PoolOption {
	return poolOptionFn(func(c *poolConfig) {
		if n <= 0 {
			return
		}
		if n > maxMinWorkers {
			n = maxMinWorkers
		}
		c.minWorkers = n
	})
}

func resolvePoolSizing(cfg poolConfig, defaultMax int, defaultWarmAll bool) (maxW, warmW int) {
	maxW = defaultMax
	if maxW < 1 {
		maxW = 1
	}
	if cfg.maxWorkersSet && cfg.maxWorkers > 0 {
		maxW = cfg.maxWorkers
	}
	minW := cfg.minWorkers
	if minW > maxMinWorkers {
		minW = maxMinWorkers
	}
	if minW > 0 {
		if !cfg.maxWorkersSet && maxW < minW {
			maxW = minW
		}
		if minW > maxW {
			minW = maxW
		}
	}
	switch {
	case cfg.warmWorkersSet:
		warmW = cfg.warmWorkers
	case defaultWarmAll:
		warmW = maxW
	case minW > 0:
		warmW = minW
	default:
		warmW = 0
	}
	if warmW < 0 {
		warmW = 0
	}
	if warmW > maxW {
		warmW = maxW
	}
	return maxW, warmW
}

func formatFallbackWarning(reason string) string {
	msg := string(errcode.ParallelFallbackAlias) + ": Web Workers unavailable; falling back to single-threaded execution"
	if reason != "" {
		msg += " (reason=" + reason + ")"
	}
	msg += " [" + string(errcode.ParallelFallback) + "]"
	return msg
}

// WithWarmWorkers sets the number of workers to pre-spawn when the pool binds or starts.
func WithWarmWorkers(n int) PoolOption {
	return poolOptionFn(func(c *poolConfig) {
		if n >= 0 {
			c.warmWorkers = n
			c.warmWorkersSet = true
		}
	})
}

// WithCodecRoundTrip controls whether native Pool execution serializes and
// deserializes task inputs and outputs through their wire codecs (matching
// js/wasm Web Worker boundary behavior). By default, tasks with WithCodec or
// built-in binary fast-path types round-trip automatically; setting enabled=true
// enforces round-tripping for all tasks (returning ErrNoCodec when a non-primitive
// type lacks WithCodec), while enabled=false disables native round-tripping.
func WithCodecRoundTrip(enabled bool) PoolOption {
	return poolOptionFn(func(c *poolConfig) {
		c.codecRoundTrip = enabled
		c.codecRoundTripSet = true
	})
}

// MapOption configures parallel.Map execution.
type MapOption interface {
	mapOption(*mapConfig)
}

type mapConfig struct {
	concurrency int
	collectAll  bool
}

type mapOptionFn func(*mapConfig)

func (f mapOptionFn) mapOption(c *mapConfig) { f(c) }

// WithConcurrency bounds the number of concurrent Map workers.
func WithConcurrency(n int) MapOption {
	return mapOptionFn(func(c *mapConfig) {
		if n > 0 {
			c.concurrency = n
		}
	})
}

// WithCollectAll disables fail-fast cancellation in Map so all items run to
// completion and any errors are joined.
func WithCollectAll() MapOption {
	return mapOptionFn(func(c *mapConfig) {
		c.collectAll = true
	})
}

type taskRunner interface {
	runLocal(ctx context.Context, in any) (any, error)
	supportsWire() (inOK, outOK bool)
	encodeInput(in any) (payload []byte, transferable bool, err error)
	decodeInput(payload []byte) (any, error)
	encodeOutput(out any) (payload []byte, transferable bool, err error)
	decodeOutput(payload []byte) (any, error)
	decodeAndRun(ctx context.Context, payload []byte) (out []byte, transferable bool, err error)
}

type streamRunner interface {
	runStreamLocal(ctx context.Context, in any, emit func(any) error) error
	supportsWire() (inOK, outOK bool)
	encodeInput(in any) (payload []byte, transferable bool, err error)
	decodeInput(payload []byte) (any, error)
	encodeOutput(out any) (payload []byte, transferable bool, err error)
	decodeOutput(payload []byte) (any, error)
	decodeAndStream(ctx context.Context, payload []byte, emit func(payload []byte, transferable bool) error) error
}

// Registry stores typed TaskDef and StreamDef registrations shared between
// the main thread and worker instances.
type Registry struct {
	mu      sync.RWMutex
	tasks   map[string]taskRunner
	streams map[string]streamRunner
}

// NewRegistry creates an empty task and stream Registry.
func NewRegistry() *Registry {
	return &Registry{
		tasks:   make(map[string]taskRunner),
		streams: make(map[string]streamRunner),
	}
}

func isValidTaskName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !isAlphaNum {
				return false
			}
			continue
		}
		if !isAlphaNum && c != '.' && c != '_' && c != '-' && c != '/' && c != ':' {
			return false
		}
	}
	return true
}

func (r *Registry) reserveNameLocked(name string) {
	if !isValidTaskName(name) {
		panic(errcode.New(errcode.ParallelDupTask, "invalid parallel task name: "+name, nil))
	}
	if _, exists := r.tasks[name]; exists {
		panic(errcode.New(errcode.ParallelDupTask, "duplicate parallel task name: "+name, nil))
	}
	if _, exists := r.streams[name]; exists {
		panic(errcode.New(errcode.ParallelDupTask, "duplicate parallel task name: "+name, nil))
	}
}

func (r *Registry) lookupTask(name string) (taskRunner, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	t, ok := r.tasks[name]
	r.mu.RUnlock()
	return t, ok
}

func (r *Registry) lookupStream(name string) (streamRunner, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	s, ok := r.streams[name]
	r.mu.RUnlock()
	return s, ok
}

// TaskDef represents a strongly-typed parallel task registered on a *Registry.
type TaskDef[In, Out any] struct {
	name  string
	fn    func(context.Context, In) (Out, error)
	codec rx.Codec
}

// Define registers a typed parallel task on reg.
// Duplicate or invalid task names panic with errcode.ParallelDupTask.
func Define[In, Out any](reg *Registry, name string, fn func(context.Context, In) (Out, error), opts ...TaskOption) *TaskDef[In, Out] {
	if reg == nil || fn == nil {
		panic(errcode.New(errcode.ParallelDupTask, "nil registry or task function", nil))
	}
	var cfg taskConfig
	for _, opt := range opts {
		if opt != nil {
			opt.taskOption(&cfg)
		}
	}
	td := &TaskDef[In, Out]{
		name:  name,
		fn:    fn,
		codec: cfg.codec,
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.reserveNameLocked(name)
	reg.tasks[name] = td
	return td
}

// Name returns the registered task name.
func (t *TaskDef[In, Out]) Name() string {
	if t == nil {
		return ""
	}
	return t.name
}

func (t *TaskDef[In, Out]) runLocal(ctx context.Context, in any) (any, error) {
	typedIn, ok := in.(In)
	if !ok {
		return nil, ErrRejected
	}
	return t.fn(ctx, typedIn)
}

func (t *TaskDef[In, Out]) supportsWire() (bool, bool) {
	return supportsWireType[In](t.codec), supportsWireType[Out](t.codec)
}

func (t *TaskDef[In, Out]) encodeInput(in any) ([]byte, bool, error) {
	typedIn, ok := in.(In)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedIn, t.codec)
}

func (t *TaskDef[In, Out]) decodeInput(payload []byte) (any, error) {
	return decodeValue[In](payload, t.codec)
}

func (t *TaskDef[In, Out]) encodeOutput(out any) ([]byte, bool, error) {
	if out == nil {
		var zero Out
		return encodeValue(zero, t.codec)
	}
	typedOut, ok := out.(Out)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedOut, t.codec)
}

func (t *TaskDef[In, Out]) decodeOutput(payload []byte) (any, error) {
	return decodeValue[Out](payload, t.codec)
}

func (t *TaskDef[In, Out]) decodeAndRun(ctx context.Context, payload []byte) ([]byte, bool, error) {
	in, err := decodeValue[In](payload, t.codec)
	if err != nil {
		return nil, false, err
	}
	out, err := t.fn(ctx, in)
	if err != nil {
		return nil, false, err
	}
	raw, transferable, err := encodeValue(out, t.codec)
	if err != nil {
		return nil, false, err
	}
	return raw, transferable, nil
}

// Run executes the task on the *Pool bound to ctx, or falls back to a panic-contained
// goroutine when no Pool is bound. If a TaskInterceptor is present on ctx, it runs first.
func (t *TaskDef[In, Out]) Run(ctx context.Context, in In) (Out, error) {
	var zero Out
	if t == nil || t.fn == nil {
		return zero, ErrUnknownTask
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}

	transferred := transferInput(in)

	if ic, ok := ctx.Value(interceptorContextKey{}).(TaskInterceptor); ok && ic != nil {
		if outAny, err, handled := ic(ctx, t.name, transferred); handled {
			if err != nil {
				return zero, err
			}
			if outAny == nil {
				return zero, nil
			}
			out, ok := outAny.(Out)
			if !ok {
				return zero, ErrRejected
			}
			return out, nil
		}
	}

	if p, ok := poolFromContext(ctx); ok {
		outAny, err := p.execTask(ctx, t.name, t, transferred)
		if err != nil {
			return zero, err
		}
		if outAny == nil {
			return zero, nil
		}
		out, ok := outAny.(Out)
		if !ok {
			return zero, ErrRejected
		}
		return out, nil
	}

	outAny, err := runFallbackTask(ctx, t, transferred)
	if err != nil {
		return zero, err
	}
	if outAny == nil {
		return zero, nil
	}
	out, ok := outAny.(Out)
	if !ok {
		return zero, ErrRejected
	}
	return out, nil
}

// Resource binds this TaskDef to an *rx.Resource[Out] that automatically re-runs
// whenever reactive dependencies read by in(tr) change.
func (t *TaskDef[In, Out]) Resource(ctx context.Context, in rx.Getter[In], opts ...rx.ResourceOption[Out]) *rx.Resource[Out] {
	var (
		mu      sync.Mutex
		curIn   In
		hasInit bool
		res     *rx.Resource[Out]
	)

	if in != nil {
		rx.WatchSync(ctx, func(tr *rx.Track) {
			next := in(tr)
			mu.Lock()
			curIn = next
			ready := hasInit && res != nil
			r := res
			mu.Unlock()
			if ready {
				r.Refetch()
			}
		})
	}

	created := rx.NewResource[Out](ctx, func(fctx context.Context) (Out, error) {
		mu.Lock()
		arg := curIn
		mu.Unlock()
		return t.Run(fctx, arg)
	}, opts...)

	mu.Lock()
	res = created
	hasInit = true
	mu.Unlock()
	return created
}

// Map fans out task across items while preserving input order.
// An empty items slice returns (nil, nil) without spawning any workers.
func Map[In, Out any](ctx context.Context, items []In, task *TaskDef[In, Out], opts ...MapOption) ([]Out, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if task == nil || task.fn == nil {
		return nil, ErrUnknownTask
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var cfg mapConfig
	for _, opt := range opts {
		if opt != nil {
			opt.mapOption(&cfg)
		}
	}

	concurrency := cfg.concurrency
	if concurrency <= 0 {
		if p, ok := poolFromContext(ctx); ok && p.maxWorkers > 0 {
			concurrency = p.maxWorkers
		} else {
			concurrency = defaultMapConcurrency()
		}
	}
	if concurrency > len(items) {
		concurrency = len(items)
	}
	if concurrency < 1 {
		concurrency = 1
	}

	// Transfer all inputs up front so caller slices are cleared deterministically.
	inputs := make([]In, len(items))
	for i := range items {
		inputs[i] = transferInput(items[i])
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if !cfg.collectAll {
		runCtx, cancel = context.WithCancel(ctx)
		defer cancel()
	}

	results := make([]Out, len(items))
	var errs []error
	if cfg.collectAll {
		errs = make([]error, len(items))
	}

	var (
		nextIdx  int
		idxMu    sync.Mutex
		firstErr error
		errOnce  sync.Once
		wg       sync.WaitGroup
	)

	wg.Add(concurrency)
	for w := 0; w < concurrency; w++ {
		go func() {
			defer wg.Done()
			for {
				if runCtx.Err() != nil {
					if !cfg.collectAll {
						errOnce.Do(func() { firstErr = runCtx.Err() })
					}
					return
				}

				idxMu.Lock()
				i := nextIdx
				if i >= len(inputs) {
					idxMu.Unlock()
					return
				}
				nextIdx++
				idxMu.Unlock()

				out, err := task.runTransferred(runCtx, inputs[i])
				if err != nil {
					if cfg.collectAll {
						errs[i] = err
					} else {
						errOnce.Do(func() {
							firstErr = err
							cancel()
						})
						return
					}
					continue
				}
				results[i] = out
			}
		}()
	}

	wg.Wait()

	if cfg.collectAll {
		if err := errors.Join(errs...); err != nil {
			return results, err
		}
		if err := ctx.Err(); err != nil {
			return results, err
		}
		return results, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (t *TaskDef[In, Out]) runTransferred(ctx context.Context, transferred In) (Out, error) {
	var zero Out
	if ic, ok := ctx.Value(interceptorContextKey{}).(TaskInterceptor); ok && ic != nil {
		if outAny, err, handled := ic(ctx, t.name, transferred); handled {
			if err != nil {
				return zero, err
			}
			if outAny == nil {
				return zero, nil
			}
			out, ok := outAny.(Out)
			if !ok {
				return zero, ErrRejected
			}
			return out, nil
		}
	}

	if p, ok := poolFromContext(ctx); ok {
		outAny, err := p.execTask(ctx, t.name, t, transferred)
		if err != nil {
			return zero, err
		}
		if outAny == nil {
			return zero, nil
		}
		out, ok := outAny.(Out)
		if !ok {
			return zero, ErrRejected
		}
		return out, nil
	}

	outAny, err := runFallbackTask(ctx, t, transferred)
	if err != nil {
		return zero, err
	}
	if outAny == nil {
		return zero, nil
	}
	out, ok := outAny.(Out)
	if !ok {
		return zero, ErrRejected
	}
	return out, nil
}

// StreamDef represents a strongly-typed streaming parallel task registered on a *Registry.
type StreamDef[In, Out any] struct {
	name  string
	fn    func(context.Context, In, func(Out) error) error
	codec rx.Codec
}

// DefineStream registers a typed streaming task on reg.
// Duplicate or invalid task names panic with errcode.ParallelDupTask.
func DefineStream[In, Out any](reg *Registry, name string, fn func(context.Context, In, func(Out) error) error, opts ...TaskOption) *StreamDef[In, Out] {
	if reg == nil || fn == nil {
		panic(errcode.New(errcode.ParallelDupTask, "nil registry or stream function", nil))
	}
	var cfg taskConfig
	for _, opt := range opts {
		if opt != nil {
			opt.taskOption(&cfg)
		}
	}
	sd := &StreamDef[In, Out]{
		name:  name,
		fn:    fn,
		codec: cfg.codec,
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.reserveNameLocked(name)
	reg.streams[name] = sd
	return sd
}

// Name returns the registered stream name.
func (s *StreamDef[In, Out]) Name() string {
	if s == nil {
		return ""
	}
	return s.name
}

func (s *StreamDef[In, Out]) runStreamLocal(ctx context.Context, in any, emit func(any) error) error {
	typedIn, ok := in.(In)
	if !ok {
		return ErrRejected
	}
	return s.fn(ctx, typedIn, func(out Out) error {
		return emit(out)
	})
}

func (s *StreamDef[In, Out]) supportsWire() (bool, bool) {
	return supportsWireType[In](s.codec), supportsWireType[Out](s.codec)
}

func (s *StreamDef[In, Out]) encodeInput(in any) ([]byte, bool, error) {
	typedIn, ok := in.(In)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedIn, s.codec)
}

func (s *StreamDef[In, Out]) decodeInput(payload []byte) (any, error) {
	return decodeValue[In](payload, s.codec)
}

func (s *StreamDef[In, Out]) encodeOutput(out any) ([]byte, bool, error) {
	if out == nil {
		var zero Out
		return encodeValue(zero, s.codec)
	}
	typedOut, ok := out.(Out)
	if !ok {
		return nil, false, ErrRejected
	}
	return encodeValue(typedOut, s.codec)
}

func (s *StreamDef[In, Out]) decodeOutput(payload []byte) (any, error) {
	return decodeValue[Out](payload, s.codec)
}

func (s *StreamDef[In, Out]) decodeAndStream(ctx context.Context, payload []byte, emit func([]byte, bool) error) error {
	in, err := decodeValue[In](payload, s.codec)
	if err != nil {
		return err
	}
	return s.fn(ctx, in, func(out Out) error {
		raw, transferable, err := encodeValue(out, s.codec)
		if err != nil {
			return err
		}
		return emit(raw, transferable)
	})
}

// Subscribe starts a streaming parallel task and delivers messages to onMsg and
// terminal errors to onErr. Calling the returned stop function (or disposing/cancelling
// ctx) cancels the stream cleanly.
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (stop func()) {
	if s == nil || s.fn == nil {
		if onErr != nil {
			onErr(ErrUnknownTask)
		}
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}

	transferred := transferInput(in)
	subCtx, cancel := context.WithCancel(ctx)
	var stopOnce sync.Once
	stop = func() {
		stopOnce.Do(cancel)
	}
	if o, ok := rx.OwnerFromContext(ctx); ok {
		o.OnCleanup(stop)
	}

	emitTyped := func(msgAny any) {
		if onMsg == nil || subCtx.Err() != nil {
			return
		}
		if msg, ok := msgAny.(Out); ok {
			onMsg(msg)
		}
	}
	reportErr := func(err error) {
		if err == nil || onErr == nil {
			return
		}
		if subCtx.Err() != nil && errors.Is(err, context.Canceled) {
			return
		}
		onErr(err)
	}

	if p, ok := poolFromContext(ctx); ok {
		p.execStream(subCtx, s.name, s, transferred, emitTyped, reportErr)
		return stop
	}

	runFallbackStream(subCtx, s, transferred, emitTyped, reportErr)
	return stop
}

// DeltaOp identifies the mutation kind in a ListDelta.
type DeltaOp uint8

const (
	// DeltaSetAll replaces the entire collection.
	DeltaSetAll DeltaOp = iota
	// DeltaUpsert inserts or replaces one row.
	DeltaUpsert
	// DeltaRemove deletes one row.
	DeltaRemove
	// DeltaMove moves one row to a new position.
	DeltaMove
	// DeltaClear empties the collection.
	DeltaClear
)

// ListDelta describes an incremental mutation to an rx.KeyedList[K, T].
// Key is used by DeltaUpsert (to update an existing row before falling back to Append),
// DeltaRemove, and DeltaMove.
type ListDelta[K comparable, T any] struct {
	Op      DeltaOp
	Items   []T
	Item    T
	Key     K
	ToIndex int
}

// SyncList subscribes to stream and applies each incoming ListDelta to dst
// inside rx.Batch(ctx, ...). It cancels automatically when ctx is cancelled or disposed.
func SyncList[In any, K comparable, T any](ctx context.Context, stream *StreamDef[In, ListDelta[K, T]], req In, dst *rx.KeyedList[K, T], onErr func(error)) (stop func()) {
	if dst == nil {
		if onErr != nil {
			onErr(ErrRejected)
		}
		return func() {}
	}
	return stream.Subscribe(ctx, req, func(d ListDelta[K, T]) {
		rx.Batch(ctx, func() {
			switch d.Op {
			case DeltaSetAll:
				dst.SetAll(d.Items)
			case DeltaUpsert:
				if !dst.UpdateKey(d.Key, func(cur *T) { *cur = d.Item }) {
					dst.Append(d.Item)
				}
			case DeltaRemove:
				dst.RemoveKey(d.Key)
			case DeltaMove:
				dst.MoveKey(d.Key, d.ToIndex)
			case DeltaClear:
				dst.Clear()
			}
		})
	}, onErr)
}

func resolvePoolRoundTrip(codecRoundTrip, codecRoundTripSet, inOK, outOK bool) (rtIn, rtOut bool, err error) {
	if codecRoundTripSet {
		if !codecRoundTrip {
			return false, false, nil
		}
		if !inOK || !outOK {
			return false, false, ErrNoCodec
		}
		return true, true, nil
	}
	return inOK, outOK, nil
}

func runFallbackTask(ctx context.Context, r taskRunner, in any) (any, error) {
	inOK, outOK := r.supportsWire()
	return runFallbackTaskRT(ctx, nil, r, in, inOK, outOK)
}

func runFallbackTaskRT(ctx context.Context, quit <-chan struct{}, r taskRunner, in any, rtIn, rtOut bool) (any, error) {
	devhook.AssertNotInEventDispatch(ctx, "parallel.Run")
	var (
		inPayload []byte
		err       error
	)
	if rtIn {
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			return nil, err
		}
	}
	type res struct {
		val any
		err error
	}
	ch := make(chan res, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				ch <- res{err: panicToWorkerDied(rec)}
			}
		}()
		switch {
		case rtIn && rtOut:
			outPayload, _, rerr := r.decodeAndRun(ctx, inPayload)
			ch <- res{val: outPayload, err: rerr}
		case rtIn:
			din, derr := r.decodeInput(inPayload)
			if derr != nil {
				ch <- res{err: derr}
				return
			}
			v, rerr := r.runLocal(ctx, din)
			ch <- res{val: v, err: rerr}
		case rtOut:
			out, rerr := r.runLocal(ctx, in)
			if rerr != nil {
				ch <- res{err: rerr}
				return
			}
			outPayload, _, eerr := r.encodeOutput(out)
			ch <- res{val: outPayload, err: eerr}
		default:
			v, rerr := r.runLocal(ctx, in)
			ch <- res{val: v, err: rerr}
		}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-quit:
		return nil, ErrRejected
	case out := <-ch:
		if out.err != nil {
			return nil, out.err
		}
		if rtOut {
			outPayload, _ := out.val.([]byte)
			return r.decodeOutput(outPayload)
		}
		return out.val, nil
	}
}

func runFallbackStream(ctx context.Context, r streamRunner, in any, onMsg func(any), onErr func(error)) {
	inOK, outOK := r.supportsWire()
	var inPayload []byte
	if inOK {
		var err error
		inPayload, _, err = r.encodeInput(in)
		if err != nil {
			onErr(err)
			return
		}
	}
	go runFallbackStreamSync(ctx, r, in, inPayload, inOK, outOK, onMsg, onErr)
}

func runFallbackStreamSync(ctx context.Context, r streamRunner, in any, inPayload []byte, rtIn, rtOut bool, onMsg func(any), onErr func(error)) {
	defer func() {
		if rec := recover(); rec != nil {
			onErr(panicToWorkerDied(rec))
		}
	}()
	emitLocal := func(msg any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		onMsg(msg)
		return nil
	}
	var runErr error
	switch {
	case rtIn && rtOut:
		runErr = r.decodeAndStream(ctx, inPayload, func(out []byte, _ bool) error {
			if ctx.Err() != nil {
				return ctx.Err()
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
			runErr = r.runStreamLocal(ctx, din, emitLocal)
		}
	case rtOut:
		runErr = r.runStreamLocal(ctx, in, func(msg any) error {
			if ctx.Err() != nil {
				return ctx.Err()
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
		runErr = r.runStreamLocal(ctx, in, emitLocal)
	}
	if runErr != nil {
		onErr(runErr)
	}
}

func panicToWorkerDied(rec any) error {
	if err, ok := rec.(error); ok {
		return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic: "+err.Error(), errors.Join(ErrWorkerDied, err))
	}
	if s, ok := rec.(string); ok {
		return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic: "+s, ErrWorkerDied)
	}
	return errcode.New(errcode.ParallelWorkerDied, "parallel worker panic", ErrWorkerDied)
}

// Zero-reflect binary wire fast paths for Bytes, []byte, string, int, int64, uint64, float64, bool, struct{}.
const (
	wireTagCodec byte = 0
	wireTagBytes byte = 1
	wireTagSlice byte = 2
	wireTagStr   byte = 3
	wireTagInt   byte = 4
	wireTagInt64 byte = 5
	wireTagUint  byte = 6
	wireTagFloat byte = 7
	wireTagBool  byte = 8
	wireTagUnit  byte = 9
)

func putUint64LE(b []byte, v uint64) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
	b[4] = byte(v >> 32)
	b[5] = byte(v >> 40)
	b[6] = byte(v >> 48)
	b[7] = byte(v >> 56)
}

func uint64LE(b []byte) uint64 {
	return uint64(b[0]) |
		uint64(b[1])<<8 |
		uint64(b[2])<<16 |
		uint64(b[3])<<24 |
		uint64(b[4])<<32 |
		uint64(b[5])<<40 |
		uint64(b[6])<<48 |
		uint64(b[7])<<56
}

func supportsWireType[T any](codec rx.Codec) bool {
	if codec != nil {
		return true
	}
	var zero T
	switch any(zero).(type) {
	case Bytes, []byte, string, int, int64, uint64, float64, bool, struct{}:
		return true
	default:
		return false
	}
}

func encodeValue[T any](v T, codec rx.Codec) ([]byte, bool, error) {
	var zero T
	switch any(zero).(type) {
	case Bytes:
		x := any(v).(Bytes)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagBytes
		copy(buf[1:], x)
		return buf, true, nil
	case []byte:
		x := any(v).([]byte)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagSlice
		copy(buf[1:], x)
		return buf, false, nil
	case string:
		x := any(v).(string)
		buf := make([]byte, 1+len(x))
		buf[0] = wireTagStr
		copy(buf[1:], x)
		return buf, false, nil
	case int:
		x := any(v).(int)
		var buf [9]byte
		buf[0] = wireTagInt
		putUint64LE(buf[1:], uint64(x))
		return buf[:], false, nil
	case int64:
		x := any(v).(int64)
		var buf [9]byte
		buf[0] = wireTagInt64
		putUint64LE(buf[1:], uint64(x))
		return buf[:], false, nil
	case uint64:
		x := any(v).(uint64)
		var buf [9]byte
		buf[0] = wireTagUint
		putUint64LE(buf[1:], x)
		return buf[:], false, nil
	case float64:
		x := any(v).(float64)
		var buf [9]byte
		buf[0] = wireTagFloat
		putUint64LE(buf[1:], math.Float64bits(x))
		return buf[:], false, nil
	case bool:
		x := any(v).(bool)
		var buf [2]byte
		buf[0] = wireTagBool
		if x {
			buf[1] = 1
		}
		return buf[:], false, nil
	case struct{}:
		return []byte{wireTagUnit}, false, nil
	default:
		if codec == nil {
			return nil, false, ErrRejected
		}
		raw, err := codec.Marshal(v)
		if err != nil {
			return nil, false, err
		}
		buf := make([]byte, 1+len(raw))
		buf[0] = wireTagCodec
		copy(buf[1:], raw)
		return buf, false, nil
	}
}

func decodeValue[T any](data []byte, codec rx.Codec) (T, error) {
	var zero T
	if len(data) == 0 {
		return zero, ErrRejected
	}
	tag := data[0]
	body := data[1:]

	switch any(zero).(type) {
	case Bytes:
		if tag != wireTagBytes {
			return zero, ErrRejected
		}
		cp := make(Bytes, len(body))
		copy(cp, body)
		return any(cp).(T), nil
	case []byte:
		if tag != wireTagSlice {
			return zero, ErrRejected
		}
		cp := make([]byte, len(body))
		copy(cp, body)
		return any(cp).(T), nil
	case string:
		if tag != wireTagStr {
			return zero, ErrRejected
		}
		return any(string(body)).(T), nil
	case int:
		if tag != wireTagInt || len(body) != 8 {
			return zero, ErrRejected
		}
		v := int(int64(uint64LE(body)))
		return any(v).(T), nil
	case int64:
		if tag != wireTagInt64 || len(body) != 8 {
			return zero, ErrRejected
		}
		v := int64(uint64LE(body))
		return any(v).(T), nil
	case uint64:
		if tag != wireTagUint || len(body) != 8 {
			return zero, ErrRejected
		}
		v := uint64LE(body)
		return any(v).(T), nil
	case float64:
		if tag != wireTagFloat || len(body) != 8 {
			return zero, ErrRejected
		}
		v := math.Float64frombits(uint64LE(body))
		return any(v).(T), nil
	case bool:
		if tag != wireTagBool || len(body) != 1 {
			return zero, ErrRejected
		}
		return any(body[0] != 0).(T), nil
	case struct{}:
		if tag != wireTagUnit || len(body) != 0 {
			return zero, ErrRejected
		}
		return any(struct{}{}).(T), nil
	default:
		if tag != wireTagCodec || codec == nil {
			return zero, ErrRejected
		}
		var out T
		if err := codec.Unmarshal(body, &out); err != nil {
			return zero, err
		}
		return out, nil
	}
}
