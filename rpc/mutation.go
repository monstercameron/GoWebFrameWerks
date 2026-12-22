package rpc

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ============================================================================
// UseMutation / MutationHandle
// ============================================================================

type mutationBaseConfig struct {
	client      *Client
	cache       *QueryCache
	invalidates []string
}

type mutationConfig[In, Out any] struct {
	mutationBaseConfig
	optimistic func(in In) (rollback func())
	onSuccess  func(in In, out Out)
	onError    func(in In, err error)
}

// UseMutationOption configures a MutationHandle created by UseMutation.
type UseMutationOption[In, Out any] interface {
	applyMutationAny(any)
}

type commonMutationOpt func(*mutationBaseConfig)

func (f commonMutationOpt) applyMutationAny(dst any) {
	if base, ok := dst.(*mutationBaseConfig); ok {
		f(base)
	}
}

type typedMutationOpt[In, Out any] func(*mutationConfig[In, Out])

func (f typedMutationOpt[In, Out]) applyMutationAny(dst any) {
	if cfg, ok := dst.(*mutationConfig[In, Out]); ok {
		f(cfg)
	}
}

// WithMutationClient attaches an RPC Client to requests executed by the MutationHandle.
func WithMutationClient(c *Client) commonMutationOpt {
	return commonMutationOpt(func(cfg *mutationBaseConfig) {
		cfg.client = c
	})
}

// WithMutationCache overrides the QueryCache invalidated on mutation success.
// When omitted, the cache from ctx (via QueryCacheFromContext) is used.
func WithMutationCache(cache *QueryCache) commonMutationOpt {
	return commonMutationOpt(func(cfg *mutationBaseConfig) {
		cfg.cache = cache
	})
}

// WithInvalidates schedules cache tag invalidation on the active QueryCache
// whenever the mutation succeeds, triggering matching mounted UseQuery handles
// to refetch.
func WithInvalidates(tags ...string) commonMutationOpt {
	return commonMutationOpt(func(cfg *mutationBaseConfig) {
		cfg.invalidates = append(cfg.invalidates, tags...)
	})
}

// WithOptimistic registers a synchronous optimistic update run immediately
// before the RPC action. If the RPC fails, panics, or its context is cancelled,
// the returned rollback closure is invoked automatically (idempotently).
func WithOptimistic[In, Out any](fn func(in In) (rollback func())) UseMutationOption[In, Out] {
	return typedMutationOpt[In, Out](func(cfg *mutationConfig[In, Out]) {
		cfg.optimistic = fn
	})
}

// WithOnSuccess registers a callback invoked after the mutation succeeds and
// configured cache tags have been invalidated.
func WithOnSuccess[In, Out any](fn func(in In, out Out)) UseMutationOption[In, Out] {
	return typedMutationOpt[In, Out](func(cfg *mutationConfig[In, Out]) {
		cfg.onSuccess = fn
	})
}

// WithMutationOnError registers a callback invoked after automatic rollback when the
// mutation fails, panics, or its context is cancelled.
func WithMutationOnError[In, Out any](fn func(in In, err error)) UseMutationOption[In, Out] {
	return typedMutationOpt[In, Out](func(cfg *mutationConfig[In, Out]) {
		cfg.onError = fn
	})
}

// MutationHandle provides a unified reactive handle around an RPC ActionDef
// with automatic tag invalidation and optimistic rollback on failure.
type MutationHandle[In, Out any] struct {
	ctx         context.Context
	scopeCtx    context.Context
	owner       *rx.Owner
	def         *ActionDef[In, Out]
	client      *Client
	cache       *QueryCache
	invalidates []string
	optimistic  func(in In) (rollback func())
	onSuccess   func(in In, out Out)
	onError     func(in In, err error)

	pubMu      sync.Mutex
	inFlight   int
	pendingSig *rx.Signal[bool]
	valSig     *rx.Signal[Out]
	hasSig     *rx.Signal[bool]
	errSig     *rx.Signal[error]
}

// UseMutation creates a reactive MutationHandle bound to ctx's *rx.Owner.
func UseMutation[In, Out any](ctx context.Context, def *ActionDef[In, Out], opts ...UseMutationOption[In, Out]) *MutationHandle[In, Out] {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg mutationConfig[In, Out]
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if common, ok := opt.(commonMutationOpt); ok {
			common.applyMutationAny(&cfg.mutationBaseConfig)
		} else {
			opt.applyMutationAny(&cfg)
		}
	}

	cache := cfg.cache
	if cache == nil {
		if c, ok := QueryCacheFromContext(ctx); ok {
			cache = c
		}
	}

	scopeCtx := jsutil.WithoutEventDispatch(ctx)
	owner, hasOwner := rx.OwnerFromContext(ctx)
	if hasOwner && owner != nil {
		var scopeCancel context.CancelFunc
		scopeCtx, scopeCancel = context.WithCancel(scopeCtx)
		if owner.Disposed() {
			scopeCancel()
		} else {
			owner.OnCleanup(scopeCancel)
		}
	}

	var zero Out
	return &MutationHandle[In, Out]{
		ctx:         ctx,
		scopeCtx:    scopeCtx,
		owner:       owner,
		def:         def,
		client:      cfg.client,
		cache:       cache,
		invalidates: dedupNonEmptyStrings(cfg.invalidates),
		optimistic:  cfg.optimistic,
		onSuccess:   cfg.onSuccess,
		onError:     cfg.onError,
		pendingSig:  rx.New(false),
		valSig:      rx.NewEqual(zero, func(_, _ Out) bool { return false }),
		hasSig:      rx.New(false),
		errSig:      rx.NewEqual[error](nil, func(a, b error) bool { return a == b }),
	}
}

func (m *MutationHandle[In, Out]) batch(fn func()) {
	if m.ctx != nil {
		if rt, ok := rx.RuntimeFromContext(m.ctx); ok && rt != nil {
			rt.Batch(fn)
			return
		}
	}
	fn()
}

// Data returns the most recent successful mutation output and whether one exists,
// and subscribes t.
func (m *MutationHandle[In, Out]) Data(t *rx.Track) (Out, bool) {
	if m == nil || !m.hasSig.Get(t) {
		var zero Out
		return zero, false
	}
	return m.valSig.Get(t), true
}

// IsPending reports whether the mutation currently has an in-flight execution,
// and subscribes t.
func (m *MutationHandle[In, Out]) IsPending(t *rx.Track) bool {
	if m == nil {
		return false
	}
	return m.pendingSig.Get(t)
}

// Err returns the most recent mutation error, if any, and subscribes t.
func (m *MutationHandle[In, Out]) Err(t *rx.Track) error {
	if m == nil {
		return nil
	}
	return m.errSig.Get(t)
}

// Run starts a non-blocking owner-scoped execution of the mutation with input in.
func (m *MutationHandle[In, Out]) Run(in In) {
	if m == nil || m.scopeCtx.Err() != nil || (m.owner != nil && m.owner.Disposed()) {
		return
	}
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				var cause error
				if e, ok := rec.(error); ok {
					cause = e
				}
				rerr := errcode.New(errcode.ConcPanic, "panic in rpc.UseMutation", cause)
				if m.owner != nil {
					m.owner.ReportError(rerr)
				}
			}
		}()
		_, _ = m.RunSync(m.scopeCtx, in)
	}()
}

// RunSync executes the mutation synchronously against ctx, updating reactive
// state, running optimistic updates/rollback, invalidating configured tags on
// success, and invoking callbacks.
func (m *MutationHandle[In, Out]) RunSync(ctx context.Context, in In) (Out, error) {
	var zero Out
	if m == nil || m.def == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "rpc mutation is nil", nil)
	}
	if ctx == nil {
		ctx = m.scopeCtx
	}
	callCtx := ctx
	if m.client != nil {
		callCtx = WithClient(callCtx, m.client)
	}
	if m.cache != nil {
		callCtx = ProvideQueryCache(callCtx, m.cache)
	}

	m.pubMu.Lock()
	m.inFlight++
	m.batch(func() {
		m.errSig.Set(nil)
		m.pendingSig.Set(true)
	})
	m.pubMu.Unlock()

	opt := NewOptimisticAction(OptimisticConfig[In, Out]{
		Apply: m.optimistic,
		OnSuccess: func(in In, out Out) {
			m.pubMu.Lock()
			if m.inFlight > 0 {
				m.inFlight--
			}
			pending := m.inFlight > 0
			m.batch(func() {
				m.valSig.Set(out)
				m.hasSig.Set(true)
				m.errSig.Set(nil)
				m.pendingSig.Set(pending)
			})
			m.pubMu.Unlock()

			if m.cache != nil && len(m.invalidates) > 0 {
				m.cache.InvalidateTags(m.invalidates...)
			}
			if m.onSuccess != nil {
				m.onSuccess(in, out)
			}
		},
		OnError: func(in In, err error) {
			m.pubMu.Lock()
			if m.inFlight > 0 {
				m.inFlight--
			}
			pending := m.inFlight > 0
			m.batch(func() {
				m.errSig.Set(err)
				m.pendingSig.Set(pending)
			})
			m.pubMu.Unlock()

			if m.onError != nil {
				m.onError(in, err)
			}
		},
	}, m.def.Call)

	return opt.Call(callCtx, in)
}
