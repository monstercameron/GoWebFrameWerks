package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// ResourceState describes the lifecycle state of an async Resource.
type ResourceState uint8

const (
	// ResourceUnresolved means the resource has not started loading.
	ResourceUnresolved ResourceState = iota
	// ResourcePending means the first load is in flight.
	ResourcePending
	// ResourceReady means the resource holds a value.
	ResourceReady
	// ResourceRefreshing means a reload is in flight while the previous value is kept.
	ResourceRefreshing
	// ResourceErrored means the last load failed.
	ResourceErrored
)

type resourceConfig[T any] struct {
	key          string
	initial      T
	hasInitial   bool
	keepPrevious bool
	keepOnError  bool
	throwError   bool
	codec        Codec
	typedCodec   TypedCodec[T]
}

// ResourceOption configures a Resource.
type ResourceOption[T any] interface {
	resourceOption(*resourceConfig[T])
}

type resourceOptionFn[T any] func(*resourceConfig[T])

func (f resourceOptionFn[T]) resourceOption(c *resourceConfig[T]) { f(c) }

// WithKey names a Resource in the page's boot data, so a value rendered on the
// server is reused at hydration and not fetched again. The value is written and
// read with the Resource's codec: pass WithCodec or WithTypedCodec too. An rpc
// query's Resource supplies its own codec. Without one the key has no effect.
func WithKey[T any](key string) ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) { c.key = key })
}

// WithInitial seeds a Resource with an initial value before its first fetch completes.
func WithInitial[T any](v T) ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) {
		c.initial = v
		c.hasInitial = true
	})
}

// WithKeepPrevious preserves the previous ready value while refetching. It covers
// loading only: when the refetch fails, Data reports ok == false and Err holds
// the error. Add WithKeepOnError to keep the value after a failure too.
//
// With NewResourceSource the value shown while loading can belong to the source
// key before the current one. IsLoading is true for as long as that is so.
func WithKeepPrevious[T any]() ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) { c.keepPrevious = true })
}

// WithKeepOnError keeps the last value available after a failed refetch, next to
// the error: Data returns (value, true), Err returns the error and State is
// ResourceErrored. It includes WithKeepPrevious, so a retry does not blank the
// content either. Err is cleared when a retry starts.
//
// Code that uses this option must read Err by itself. A switch that tests Data
// first never reaches its error branch once a value has loaded.
//
// The kept value is the last one loaded, hydrated, passed to WithInitial or set
// with Mutate. It is kept only for the source key it belongs to: when the load
// for another key of NewResourceSource fails, the Resource drops the old value
// and reports only the error. NewResource knows no key, so use NewResourceSource
// when the input of fetch can change.
//
// The error still reaches an ErrorBoundary through h.Await and WithThrowError.
// Read Data and Err directly to show the old content with a message above it.
func WithKeepOnError[T any]() ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) {
		c.keepPrevious = true
		c.keepOnError = true
	})
}

// WithThrowError escalates fetch errors to the owning ErrorBoundary when read.
func WithThrowError[T any]() ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) { c.throwError = true })
}

// WithCodec attaches a Codec used to decode SSR boot data for this Resource.
func WithCodec[T any](codec Codec) ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) { c.codec = codec })
}

// WithTypedCodec attaches a TypedCodec[T] used to decode SSR boot data for this Resource.
func WithTypedCodec[T any](codec TypedCodec[T]) ResourceOption[T] {
	return resourceOptionFn[T](func(c *resourceConfig[T]) { c.typedCodec = codec })
}

// Resource manages an asynchronous value bound to an Owner lifetime.
type Resource[T any] struct {
	ctx          context.Context
	owner        *Owner
	keepPrevious bool
	keepOnError  bool
	throwError   bool

	stateSig *Signal[ResourceState]
	valSig   *Signal[T]
	hasSig   *Signal[bool]
	errSig   *Signal[error]

	mu      mutex
	pubMu   mutex
	cancel  context.CancelFunc
	reqID   atomicUint64
	refetch func()

	// src is the current source key, guarded by mu. valSrc is the key the held
	// value belongs to, guarded by pubMu. Both stay nil for a Resource without a
	// source.
	src    any
	valSrc any

	// bootKey and bootEnc let a Resource resolved during SSR publish its payload for client replay.
	bootKey string
	bootEnc func(T) ([]byte, error)
}

func publishRxBatch(ctx context.Context, pubMu *mutex, check func() bool, fn func()) {
	rt, _ := RuntimeFromContext(ctx)
	if rt != nil {
		rt.mu.Lock()
		rt.batchDepth++
		rt.mu.Unlock()
		defer func() {
			rt.mu.Lock()
			defer rt.unlockAndNotify()
			rt.batchDepth--
			if rt.batchDepth == 0 && !rt.flushing && rt.evaluating == 0 && (rt.queue.len() > 0 || len(rt.inbox) > 0) {
				rt.flushLocked()
			}
		}()
	}
	pubMu.Lock()
	defer pubMu.Unlock()
	if check == nil || check() {
		fn()
	}
}

func newBaseResource[T any](ctx context.Context, opts ...ResourceOption[T]) (*Resource[T], *resourceConfig[T]) {
	o := mustOwner(ctx)
	var cfg resourceConfig[T]
	for _, opt := range opts {
		if opt != nil {
			opt.resourceOption(&cfg)
		}
	}

	var zero T
	r := &Resource[T]{
		ctx:          ctx,
		owner:        o,
		keepPrevious: cfg.keepPrevious,
		keepOnError:  cfg.keepOnError,
		throwError:   cfg.throwError,
		stateSig:     New(ResourceUnresolved),
		valSig:       NewEqual(zero, func(_, _ T) bool { return false }),
		hasSig:       New(false),
		errSig:       NewEqual[error](nil, sameNilErr),
	}

	o.OnCleanup(r.abortFetch)
	if enc := bootEncoder(&cfg); enc != nil {
		r.bootKey, r.bootEnc = cfg.key, enc
	}

	// Check SSR boot hydration payload.
	if cfg.key != "" && o.rt != nil {
		if raw, ok := o.rt.takeBootData(cfg.key); ok {
			var decoded T
			var err error
			if cfg.typedCodec != nil {
				decoded, err = cfg.typedCodec.Decode(raw)
			} else if cfg.codec != nil {
				err = cfg.codec.Unmarshal(raw, &decoded)
			}
			if err == nil && (cfg.typedCodec != nil || cfg.codec != nil) {
				r.valSig.Set(decoded)
				r.hasSig.Set(true)
				r.stateSig.Set(ResourceReady)
				return r, &cfg
			}
		}
	}

	if cfg.hasInitial {
		r.valSig.Set(cfg.initial)
		r.hasSig.Set(true)
		r.stateSig.Set(ResourceReady)
	}

	return r, &cfg
}

// NewResource creates an async Resource that fetches immediately unless hydrated from SSR boot data.
func NewResource[T any](ctx context.Context, fetch func(context.Context) (T, error), opts ...ResourceOption[T]) *Resource[T] {
	r, _ := newBaseResource[T](ctx, opts...)
	r.refetch = func() {
		if fetch == nil {
			return
		}
		r.startFetch(nil, func(fctx context.Context) (T, error) {
			return fetch(fctx)
		})
	}
	if r.stateSig.Peek() != ResourceReady && fetch != nil {
		r.refetch()
	} else if r.stateSig.Peek() == ResourceReady {
		// If hydrated from boot data, don't refetch; if seeded only with WithInitial and no boot key,
		// keep ResourceReady until Refetch() is called.
	}
	return r
}

// NewResourceSource creates a reactive Resource that re-fetches whenever src(t) changes.
func NewResourceSource[S comparable, T any](ctx context.Context, src Getter[S], fetch func(context.Context, S) (T, error), opts ...ResourceOption[T]) *Resource[T] {
	r, _ := newBaseResource[T](ctx, opts...)
	var (
		hasSrc  bool
		lastSrc S
	)
	skipInitial := r.stateSig.Peek() == ResourceReady
	r.refetch = func() {
		r.mu.Lock()
		if fetch == nil || !hasSrc {
			r.mu.Unlock()
			return
		}
		cur := lastSrc
		r.mu.Unlock()
		r.startFetch(cur, func(fctx context.Context) (T, error) {
			return fetch(fctx, cur)
		})
	}

	WatchSync(ctx, func(t *Track) {
		next := src(t)
		r.mu.Lock()
		if hasSrc && next == lastSrc {
			r.mu.Unlock()
			return
		}
		wasInitial := !hasSrc
		lastSrc = next
		hasSrc = true
		r.src = next
		r.mu.Unlock()
		if wasInitial && skipInitial {
			// The hydrated or initial value stands in for the first key's load.
			r.pubMu.Lock()
			r.valSrc = next
			r.pubMu.Unlock()
			return
		}
		if fetch != nil {
			cur := next
			r.startFetch(cur, func(fctx context.Context) (T, error) {
				return fetch(fctx, cur)
			})
		}
	})

	return r
}

// startFetch runs fn for the source key src, or nil when there is no source.
func (r *Resource[T]) startFetch(src any, fn func(context.Context) (T, error)) {
	r.mu.Lock()
	if r.owner.Disposed() {
		r.mu.Unlock()
		return
	}
	// Retire the old load before cancelling it. In the other order its
	// context.Canceled could still be published as a failure.
	id := r.reqID.Add(1)
	if r.cancel != nil {
		r.cancel()
	}
	fetchCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(r.ctx))
	r.cancel = cancel
	r.mu.Unlock()

	stillCurrent := false
	publishRxBatch(r.ctx, &r.pubMu, func() bool {
		stillCurrent = r.reqID.Load() == id && !r.owner.Disposed()
		return stillCurrent
	}, func() {
		r.forgetBoot()
		r.errSig.Set(nil)
		if r.hasSig.Peek() && r.keepPrevious {
			r.stateSig.Set(ResourceRefreshing)
		} else {
			r.stateSig.Set(ResourcePending)
		}
	})
	if !stillCurrent {
		cancel()
		return
	}

	go func() {
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				rerr := errcode.FromPanic("panic in rx.Resource fetch", rec)
				reported := false
				publishRxBatch(r.ctx, &r.pubMu, func() bool {
					if r.reqID.Load() != id || r.owner.Disposed() {
						return false
					}
					reported = true
					return true
				}, func() {
					r.publishError(src, rerr)
				})
				if reported {
					r.owner.ReportError(rerr)
				}
			}
		}()

		val, err := fn(fetchCtx)
		if r.reqID.Load() != id || r.owner.Disposed() {
			return
		}

		publishRxBatch(r.ctx, &r.pubMu, func() bool {
			return r.reqID.Load() == id && !r.owner.Disposed()
		}, func() {
			if err != nil {
				r.forgetBoot()
				r.publishError(src, err)
				return
			}
			r.recordBoot(val)
			r.valSrc = src
			r.valSig.Set(val)
			r.hasSig.Set(true)
			r.errSig.Set(nil)
			r.stateSig.Set(ResourceReady)
		})
	}()
}

// publishError settles a failed load for the source key src. The caller holds pubMu.
func (r *Resource[T]) publishError(src any, err error) {
	if r.keepOnError && r.hasSig.Peek() && r.valSrc != src {
		// The value belongs to another key. Drop it, so that neither this error
		// nor a later retry or Cancel presents it as the current key's value.
		var zero T
		r.hasSig.Set(false)
		r.valSig.Set(zero)
	}
	r.errSig.Set(err)
	r.stateSig.Set(ResourceErrored)
}

// showsValue reports whether a held value is offered to readers in state st.
func (r *Resource[T]) showsValue(st ResourceState) bool {
	switch st {
	case ResourceReady:
		return true
	case ResourceRefreshing:
		return r.keepPrevious
	case ResourceErrored:
		return r.keepOnError
	default:
		return false
	}
}

// Get returns the current value (or zero value if unresolved) and subscribes t.
func (r *Resource[T]) Get(t *Track) T {
	if r.throwError {
		if err := r.errSig.Get(t); err != nil {
			r.owner.ReportError(err)
		}
	}
	r.stateSig.Get(t)
	return r.valSig.Get(t)
}

// Data returns (value, true) when the Resource has a resolved value, and subscribes t.
// While a refetch runs it does so only with WithKeepPrevious, and after a failed
// load only with WithKeepOnError.
func (r *Resource[T]) Data(t *Track) (T, bool) {
	st := r.stateSig.Get(t)
	has := r.hasSig.Get(t)
	if !has || !r.showsValue(st) {
		var zero T
		return zero, false
	}
	return r.valSig.Get(t), true
}

// Peek returns the current value (or the zero value if unresolved) without
// tracking dependencies.
func (r *Resource[T]) Peek() T {
	return r.valSig.Peek()
}

// PeekData returns (value, hasValue) without tracking dependencies.
func (r *Resource[T]) PeekData() (T, bool) {
	if !r.hasSig.Peek() {
		var zero T
		return zero, false
	}
	return r.valSig.Peek(), true
}

// State returns the current ResourceState and subscribes t.
func (r *Resource[T]) State(t *Track) ResourceState {
	return r.stateSig.Get(t)
}

// IsLoading reports whether a fetch is currently in flight and subscribes t.
func (r *Resource[T]) IsLoading(t *Track) bool {
	st := r.stateSig.Get(t)
	return st == ResourcePending || st == ResourceRefreshing
}

// Err returns the last fetch error, if any, and subscribes t.
func (r *Resource[T]) Err(t *Track) error {
	return r.errSig.Get(t)
}

// Mutate optimistically sets the Resource value and marks it ResourceReady,
// cancelling any in-flight fetch.
func (r *Resource[T]) Mutate(v T) {
	publishRxBatch(r.ctx, &r.pubMu, func() bool {
		r.abortFetch()
		return true
	}, func() {
		r.mu.Lock()
		r.valSrc = r.src
		r.mu.Unlock()
		r.valSig.Set(v)
		r.hasSig.Set(true)
		r.errSig.Set(nil)
		r.stateSig.Set(ResourceReady)
	})
}

// Refetch triggers a new fetch, cancelling any prior in-flight fetch.
func (r *Resource[T]) Refetch() {
	if r.refetch != nil {
		r.refetch()
	}
}

// Cancel cancels any in-flight fetch and discards its result. The Resource then returns to
// its last settled state: ResourceReady with the previous value if it had one, otherwise
// ResourceUnresolved. It is never left ResourcePending or ResourceRefreshing. Cancel is a
// no-op on a settled Resource and on a disposed one.
func (r *Resource[T]) Cancel() {
	publishRxBatch(r.ctx, &r.pubMu, func() bool {
		r.abortFetch()
		return !r.owner.Disposed()
	}, func() {
		st := r.stateSig.Peek()
		if st != ResourcePending && st != ResourceRefreshing {
			return
		}
		if r.hasSig.Peek() {
			r.stateSig.Set(ResourceReady)
		} else {
			r.stateSig.Set(ResourceUnresolved)
		}
	})
}

// abortFetch cancels any in-flight fetch and invalidates its result without touching the
// published state. Callers that publish their own state use it, and so does owner disposal.
func (r *Resource[T]) abortFetch() {
	r.mu.Lock()
	r.reqID.Add(1)
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.mu.Unlock()
}

// ActionConcurrency controls how concurrent Submit calls behave on an Action.
type ActionConcurrency uint8

const (
	// ActionDrop ignores new Submit calls while an execution is already pending (default).
	ActionDrop ActionConcurrency = iota
	// ActionLatest cancels any in-flight execution and runs the latest Submit.
	ActionLatest
	// ActionQueue executes Submit calls sequentially in FIFO order.
	ActionQueue
)

type actionConfig struct {
	mode ActionConcurrency
}

// ActionOption configures an Action.
type ActionOption interface {
	actionOption(*actionConfig)
}

type actionOptionFn func(*actionConfig)

func (f actionOptionFn) actionOption(c *actionConfig) { f(c) }

// WithConcurrency sets the ActionConcurrency mode for an Action.
func WithConcurrency(mode ActionConcurrency) ActionOption {
	return actionOptionFn(func(c *actionConfig) { c.mode = mode })
}

// Action manages an imperative async mutation bound to an Owner lifetime.
type Action[In, Out any] struct {
	ctx   context.Context
	owner *Owner
	fn    func(context.Context, In) (Out, error)
	mode  ActionConcurrency

	pendingSig *Signal[bool]
	valSig     *Signal[Out]
	hasSig     *Signal[bool]
	errSig     *Signal[error]

	mu      mutex
	pubMu   mutex
	cancel  context.CancelFunc
	reqID   atomicUint64
	queue   []In
	running bool
}

// NewAction creates an Action bound to ctx's Owner.
func NewAction[In, Out any](ctx context.Context, fn func(context.Context, In) (Out, error), opts ...ActionOption) *Action[In, Out] {
	o := mustOwner(ctx)
	var cfg actionConfig
	for _, opt := range opts {
		if opt != nil {
			opt.actionOption(&cfg)
		}
	}
	var zeroOut Out
	a := &Action[In, Out]{
		ctx:        ctx,
		owner:      o,
		fn:         fn,
		mode:       cfg.mode,
		pendingSig: New(false),
		valSig:     NewEqual(zeroOut, func(_, _ Out) bool { return false }),
		hasSig:     New(false),
		errSig:     NewEqual[error](nil, sameNilErr),
	}
	o.OnCleanup(a.dispose)
	return a
}

func (a *Action[In, Out]) dispose() {
	a.mu.Lock()
	a.reqID.Add(1)
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.queue = nil
	a.running = false
	a.mu.Unlock()
}

// Submit dispatches the Action with input in according to its ActionConcurrency mode.
func (a *Action[In, Out]) Submit(in In) {
	if a.fn == nil || a.owner.Disposed() {
		return
	}

	a.mu.Lock()
	if a.owner.Disposed() {
		a.mu.Unlock()
		return
	}
	switch a.mode {
	case ActionDrop:
		if a.running {
			a.mu.Unlock()
			return
		}
		if a.cancel != nil {
			a.cancel()
			a.cancel = nil
		}
		actCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(a.ctx))
		a.cancel = cancel
		id := a.reqID.Add(1)
		a.running = true
		a.mu.Unlock()
		a.runOne(in, id, actCtx, cancel)

	case ActionLatest:
		if a.cancel != nil {
			a.cancel()
			a.cancel = nil
		}
		actCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(a.ctx))
		a.cancel = cancel
		id := a.reqID.Add(1)
		a.running = true
		a.mu.Unlock()
		a.runOne(in, id, actCtx, cancel)

	case ActionQueue:
		a.queue = append(a.queue, in)
		if a.running {
			a.mu.Unlock()
			return
		}
		if a.cancel != nil {
			a.cancel()
			a.cancel = nil
		}
		actCtx, cancel := context.WithCancel(jsutil.WithoutEventDispatch(a.ctx))
		a.cancel = cancel
		id := a.reqID.Add(1)
		a.running = true
		a.mu.Unlock()
		a.runQueue(id, actCtx, cancel)

	default:
		a.mu.Unlock()
		return
	}
}

func (a *Action[In, Out]) runOne(in In, id uint64, actCtx context.Context, cancel context.CancelFunc) {
	stillCurrent := false
	publishRxBatch(a.ctx, &a.pubMu, func() bool {
		a.mu.Lock()
		stillCurrent = a.reqID.Load() == id && !a.owner.Disposed()
		a.mu.Unlock()
		return stillCurrent
	}, func() {
		a.errSig.Set(nil)
		a.pendingSig.Set(true)
	})
	if !stillCurrent {
		cancel()
		return
	}

	go func() {
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				aerr := errcode.FromPanic("panic in rx.Action", rec)
				reported := false
				publishRxBatch(a.ctx, &a.pubMu, func() bool {
					a.mu.Lock()
					ok := a.reqID.Load() == id && !a.owner.Disposed()
					if ok {
						a.running = false
						reported = true
					}
					a.mu.Unlock()
					return ok
				}, func() {
					a.errSig.Set(aerr)
					a.pendingSig.Set(false)
				})
				if reported {
					a.owner.ReportError(aerr)
				}
			}
		}()

		out, err := a.fn(actCtx, in)
		if a.reqID.Load() != id || a.owner.Disposed() {
			return
		}

		publishRxBatch(a.ctx, &a.pubMu, func() bool {
			a.mu.Lock()
			ok := a.reqID.Load() == id && !a.owner.Disposed()
			if ok {
				a.running = false
			}
			a.mu.Unlock()
			return ok
		}, func() {
			if err != nil {
				a.errSig.Set(err)
				a.pendingSig.Set(false)
				return
			}
			a.valSig.Set(out)
			a.hasSig.Set(true)
			a.errSig.Set(nil)
			a.pendingSig.Set(false)
		})
	}()
}

func (a *Action[In, Out]) runQueue(id uint64, actCtx context.Context, cancel context.CancelFunc) {
	stillCurrent := false
	publishRxBatch(a.ctx, &a.pubMu, func() bool {
		a.mu.Lock()
		stillCurrent = a.reqID.Load() == id && !a.owner.Disposed()
		a.mu.Unlock()
		return stillCurrent
	}, func() {
		a.errSig.Set(nil)
		a.pendingSig.Set(true)
	})
	if !stillCurrent {
		cancel()
		return
	}

	go func() {
		defer cancel()
		defer func() {
			if rec := recover(); rec != nil {
				aerr := errcode.FromPanic("panic in rx.Action", rec)
				reported := false
				publishRxBatch(a.ctx, &a.pubMu, func() bool {
					a.mu.Lock()
					ok := a.reqID.Load() == id && !a.owner.Disposed()
					if ok {
						a.queue = nil
						a.running = false
						reported = true
					}
					a.mu.Unlock()
					return ok
				}, func() {
					a.errSig.Set(aerr)
					a.pendingSig.Set(false)
				})
				if reported {
					a.owner.ReportError(aerr)
				}
			}
		}()

		for {
			a.mu.Lock()
			if a.reqID.Load() != id || a.owner.Disposed() {
				a.mu.Unlock()
				return
			}
			if len(a.queue) > 0 {
				in := a.queue[0]
				copy(a.queue, a.queue[1:])
				a.queue = a.queue[:len(a.queue)-1]
				a.mu.Unlock()

				out, err := a.fn(actCtx, in)
				if a.reqID.Load() != id || a.owner.Disposed() {
					return
				}
				publishRxBatch(a.ctx, &a.pubMu, func() bool {
					return a.reqID.Load() == id && !a.owner.Disposed()
				}, func() {
					if err != nil {
						a.errSig.Set(err)
						return
					}
					a.valSig.Set(out)
					a.hasSig.Set(true)
					a.errSig.Set(nil)
				})
				continue
			}
			a.mu.Unlock()

			done := false
			publishRxBatch(a.ctx, &a.pubMu, func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				if a.reqID.Load() != id || a.owner.Disposed() {
					done = true
					return false
				}
				if len(a.queue) > 0 {
					return false
				}
				a.running = false
				done = true
				return true
			}, func() {
				a.pendingSig.Set(false)
			})
			if done {
				return
			}
		}
	}()
}

// IsPending reports whether the Action currently has an in-flight execution.
func (a *Action[In, Out]) IsPending(t *Track) bool {
	return a.pendingSig.Get(t)
}

// Err returns the most recent Action error, if any.
func (a *Action[In, Out]) Err(t *Track) error {
	return a.errSig.Get(t)
}

// Data returns the most recent successful Action output and whether one exists.
func (a *Action[In, Out]) Data(t *Track) (Out, bool) {
	if !a.hasSig.Get(t) {
		var zero Out
		return zero, false
	}
	return a.valSig.Get(t), true
}

// Reset cancels any in-flight work and resets Value, Err, and Pending to their zero states.
func (a *Action[In, Out]) Reset() {
	var zero Out
	publishRxBatch(a.ctx, &a.pubMu, func() bool {
		a.dispose()
		return true
	}, func() {
		a.pendingSig.Set(false)
		a.valSig.Set(zero)
		a.hasSig.Set(false)
		a.errSig.Set(nil)
	})
}
