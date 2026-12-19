package rpc

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// OptimisticConfig configures optimistic UI updates and automatic rollback for
// an OptimisticAction.
type OptimisticConfig[In, Out any] struct {
	// Apply runs synchronously before the RPC executes so the UI reflects the
	// optimistic state immediately. If it returns a non-nil rollback closure,
	// that closure is invoked idempotently (via sync.Once) whenever the RPC
	// fails, panics, or its context is cancelled.
	Apply func(in In) (rollback func())

	// OnSuccess is an optional callback invoked after the RPC succeeds and the
	// optimistic mutation is committed.
	OnSuccess func(in In, out Out)

	// OnError is an optional callback invoked after automatic rollback when the
	// RPC fails, panics, or its context is cancelled.
	OnError func(in In, err error)
}

// OptimisticAction wraps an RPC Action (or mutation function) with synchronous
// optimistic updates and automatic idempotent rollback on error, panic, or
// context cancellation. Overlapping concurrent invocations each track their own
// independent rollback closure.
type OptimisticAction[In, Out any] struct {
	action   *ActionDef[In, Out]
	exec     func(context.Context, In) (Out, error)
	cfg      OptimisticConfig[In, Out]
	inFlight atomic.Int64
}

// UseOptimistic wraps action with optimistic updates and automatic rollback.
func UseOptimistic[In, Out any](action *ActionDef[In, Out], cfg OptimisticConfig[In, Out]) *OptimisticAction[In, Out] {
	var exec func(context.Context, In) (Out, error)
	if action != nil {
		exec = action.Call
	}
	return &OptimisticAction[In, Out]{
		action: action,
		exec:   exec,
		cfg:    cfg,
	}
}

// NewOptimisticAction wraps an arbitrary mutation function with optimistic
// updates and automatic rollback.
func NewOptimisticAction[In, Out any](cfg OptimisticConfig[In, Out], fn func(context.Context, In) (Out, error)) *OptimisticAction[In, Out] {
	return &OptimisticAction[In, Out]{
		exec: fn,
		cfg:  cfg,
	}
}

// Optimistic returns an OptimisticAction bound to this ActionDef.
func (a *ActionDef[In, Out]) Optimistic(cfg OptimisticConfig[In, Out]) *OptimisticAction[In, Out] {
	return UseOptimistic(a, cfg)
}

// InFlight returns the current number of overlapping optimistic mutations in flight.
func (o *OptimisticAction[In, Out]) InFlight() int {
	if o == nil {
		return 0
	}
	return int(o.inFlight.Load())
}

// Call applies the optimistic update synchronously, executes the underlying RPC
// action, and automatically rolls back (idempotently via sync.Once) if the RPC
// fails, panics, or ctx is cancelled.
func (o *OptimisticAction[In, Out]) Call(ctx context.Context, in In) (out Out, err error) {
	var zero Out
	if o == nil || o.exec == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "optimistic action is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var rawRollback func()
	if o.cfg.Apply != nil {
		rawRollback = o.cfg.Apply(in)
	}
	var rollbackOnce sync.Once
	rollback := func() {
		if rawRollback != nil {
			rollbackOnce.Do(rawRollback)
		}
	}

	o.inFlight.Add(1)
	defer o.inFlight.Add(-1)

	committed := false
	defer func() {
		if rec := recover(); rec != nil {
			rollback()
			if o.cfg.OnError != nil {
				var cause error
				if e, ok := rec.(error); ok {
					cause = e
				}
				o.cfg.OnError(in, errcode.New(errcode.RPCInternal, "panic in optimistic action", cause))
			}
			panic(rec)
		}
		if !committed {
			rollback()
		}
	}()

	if cerr := ctx.Err(); cerr != nil {
		rollback()
		if o.cfg.OnError != nil {
			o.cfg.OnError(in, cerr)
		}
		return zero, cerr
	}

	res, callErr := o.exec(ctx, in)
	if callErr == nil {
		if cerr := ctx.Err(); cerr != nil {
			callErr = cerr
		}
	}
	if callErr != nil {
		rollback()
		if o.cfg.OnError != nil {
			o.cfg.OnError(in, callErr)
		}
		return zero, callErr
	}

	committed = true
	if o.cfg.OnSuccess != nil {
		o.cfg.OnSuccess(in, res)
	}
	return res, nil
}

// Bind wraps this OptimisticAction in an *rx.Action[In, Out] scoped to ctx's *rx.Owner.
func (o *OptimisticAction[In, Out]) Bind(ctx context.Context, opts ...rx.ActionOption) *rx.Action[In, Out] {
	return rx.NewAction(ctx, o.Call, opts...)
}
