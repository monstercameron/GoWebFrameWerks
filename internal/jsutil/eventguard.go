package jsutil

import (
	"context"
	"errors"
	"sync/atomic"
)

// ErrBlockingInEventHandler is returned when a Promise-backed or async browser
// API is awaited synchronously inside a DOM event handler in js/wasm, which
// would otherwise deadlock the single-threaded Go Wasm runtime.
var ErrBlockingInEventHandler = errors.New("gowebframewerks: cannot await a JS Promise synchronously inside a DOM event handler; wrap the async call in app.Go(ctx, func(ctx context.Context) { ... })")

// dispatchScope counts the synchronous DOM event handlers running in one
// dispatch domain. A domain is the set of goroutines whose contexts descend
// from the same scope, so a handler blocked in one domain never marks work
// that the framework moved into another (app.Go, rx.Action, rx.Resource and
// the like start their work in a fresh domain).
type dispatchScope struct {
	depth atomic.Int32
}

type dispatchScopeKey struct{}

func scopeOf(ctx context.Context) *dispatchScope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(dispatchScopeKey{}).(*dispatchScope)
	return s
}

// WithDispatchScope returns ctx unchanged if it already carries a dispatch
// scope, and otherwise a context carrying a new, idle one. The framework
// installs it on each mounted application's root context.
func WithDispatchScope(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if scopeOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, dispatchScopeKey{}, &dispatchScope{})
}

// WithEventDispatch returns a context that reports InEventDispatch == true
// until the returned release function is called. Use it where the caller
// holds a context but no scope was installed on it.
func WithEventDispatch(ctx context.Context) (context.Context, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	s := &dispatchScope{}
	s.depth.Add(1)
	ctx = context.WithValue(ctx, dispatchScopeKey{}, s)
	return ctx, func() { exitScope(s) }
}

// WithoutEventDispatch returns a context for work that outlives or runs apart
// from the current handler (goroutines started by app.Go, rx.Action,
// rx.Resource and similar). It reports InEventDispatch == false even while the
// handler that created it is still running. A context without a scope is
// returned unchanged.
func WithoutEventDispatch(ctx context.Context) context.Context {
	if scopeOf(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, dispatchScopeKey{}, &dispatchScope{})
}

// EnterEventDispatch marks the start of a synchronous DOM event handler in the
// dispatch scope of ctx and returns the function that marks its end. It is a
// no-op when ctx carries no scope.
func EnterEventDispatch(ctx context.Context) (exit func()) {
	s := scopeOf(ctx)
	if s == nil {
		return noopExit
	}
	s.depth.Add(1)
	return func() { exitScope(s) }
}

func noopExit() {}

func exitScope(s *dispatchScope) {
	for {
		cur := s.depth.Load()
		if cur <= 0 {
			return
		}
		if s.depth.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// InEventDispatch reports whether ctx belongs to a dispatch scope with a
// synchronous DOM event handler running. It cannot see a context that was not
// derived from the application's root context (for example a bare
// context.Background captured earlier); such a call is never reported.
func InEventDispatch(ctx context.Context) bool {
	s := scopeOf(ctx)
	return s != nil && s.depth.Load() > 0
}
