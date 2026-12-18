package rpc

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type lazyConfig struct {
	preload func(context.Context) error
}

// LazyOption configures a LazyQuery or LazyAction.
type LazyOption interface {
	applyLazy(*lazyConfig)
}

type lazyOptFn func(*lazyConfig)

func (f lazyOptFn) applyLazy(c *lazyConfig) { f(c) }

// WithLazyPreloadChunk registers an optional hook invoked before the first Call
// initializes or invokes the underlying procedure (for example, to load a lazy
// Wasm module chunk). If the hook returns an error, the procedure remains
// uninitialized and subsequent calls may retry the preload hook.
func WithLazyPreloadChunk(load func(context.Context) error) LazyOption {
	return lazyOptFn(func(c *lazyConfig) {
		c.preload = load
	})
}

type lazyPreloader struct {
	fn        func(context.Context) error
	done      atomic.Bool
	mu        sync.Mutex
	completed bool
}

func (p *lazyPreloader) ensure(ctx context.Context) error {
	if p == nil || p.fn == nil || p.done.Load() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.completed {
		return nil
	}
	if err := p.fn(ctx); err != nil {
		return err
	}
	p.completed = true
	p.done.Store(true)
	return nil
}

// LazyQuery defers initializing a QueryDef (including its codecs and registry
// metadata) until the first Def or Call invocation. It is the Go equivalent of
// Leptos #[server] #[lazy].
type LazyQuery[In, Out any] struct {
	init        func() *QueryDef[In, Out]
	preload     *lazyPreloader
	once        sync.Once
	def         *QueryDef[In, Out]
	initialized atomic.Bool
}

// NewLazyQuery creates a LazyQuery whose QueryDef is constructed lazily by init
// on first Def or Call.
func NewLazyQuery[In, Out any](init func() *QueryDef[In, Out], opts ...LazyOption) *LazyQuery[In, Out] {
	var cfg lazyConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyLazy(&cfg)
		}
	}
	var preloader *lazyPreloader
	if cfg.preload != nil {
		preloader = &lazyPreloader{fn: cfg.preload}
	}
	return &LazyQuery[In, Out]{
		init:    init,
		preload: preloader,
	}
}

// Initialized reports whether the underlying QueryDef has been initialized.
func (q *LazyQuery[In, Out]) Initialized() bool {
	if q == nil {
		return false
	}
	return q.initialized.Load()
}

// Def initializes (on first call) and returns the underlying QueryDef.
func (q *LazyQuery[In, Out]) Def() *QueryDef[In, Out] {
	if q == nil {
		return nil
	}
	q.once.Do(func() {
		if q.init != nil {
			q.def = q.init()
		}
		q.initialized.Store(true)
	})
	return q.def
}

// Call runs any configured preload hook, lazily initializes the underlying
// QueryDef, attaches client to ctx if non-nil, and executes the query.
func (q *LazyQuery[In, Out]) Call(ctx context.Context, client *Client, in In) (Out, error) {
	var zero Out
	if q == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "lazy rpc query is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := q.preload.ensure(ctx); err != nil {
		return zero, err
	}
	def := q.Def()
	if def == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "lazy rpc query definition is nil", nil)
	}
	if client != nil {
		ctx = WithClient(ctx, client)
	}
	return def.Call(ctx, in)
}

// LazyAction defers initializing an ActionDef (including its codecs and registry
// metadata) until the first Def or Call invocation. It is the Go equivalent of
// Leptos #[server] #[lazy] for mutations.
type LazyAction[In, Out any] struct {
	init        func() *ActionDef[In, Out]
	preload     *lazyPreloader
	once        sync.Once
	def         *ActionDef[In, Out]
	initialized atomic.Bool
}

// NewLazyAction creates a LazyAction whose ActionDef is constructed lazily by
// init on first Def or Call.
func NewLazyAction[In, Out any](init func() *ActionDef[In, Out], opts ...LazyOption) *LazyAction[In, Out] {
	var cfg lazyConfig
	for _, opt := range opts {
		if opt != nil {
			opt.applyLazy(&cfg)
		}
	}
	var preloader *lazyPreloader
	if cfg.preload != nil {
		preloader = &lazyPreloader{fn: cfg.preload}
	}
	return &LazyAction[In, Out]{
		init:    init,
		preload: preloader,
	}
}

// Initialized reports whether the underlying ActionDef has been initialized.
func (a *LazyAction[In, Out]) Initialized() bool {
	if a == nil {
		return false
	}
	return a.initialized.Load()
}

// Def initializes (on first call) and returns the underlying ActionDef.
func (a *LazyAction[In, Out]) Def() *ActionDef[In, Out] {
	if a == nil {
		return nil
	}
	a.once.Do(func() {
		if a.init != nil {
			a.def = a.init()
		}
		a.initialized.Store(true)
	})
	return a.def
}

// Call runs any configured preload hook, lazily initializes the underlying
// ActionDef, attaches client to ctx if non-nil, and executes the action.
func (a *LazyAction[In, Out]) Call(ctx context.Context, client *Client, in In) (Out, error) {
	var zero Out
	if a == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "lazy rpc action is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := a.preload.ensure(ctx); err != nil {
		return zero, err
	}
	def := a.Def()
	if def == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "lazy rpc action definition is nil", nil)
	}
	if client != nil {
		ctx = WithClient(ctx, client)
	}
	return def.Call(ctx, in)
}
