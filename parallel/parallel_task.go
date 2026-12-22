package parallel

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
		mu    sync.Mutex
		curIn In
		ver   uint64
	)

	// In need not be comparable, so each run of in counts as a new source key.
	// The Resource can then tell a changed input from a Refetch of the same one.
	inputVersion := func(tr *rx.Track) uint64 {
		if in == nil {
			return 0
		}
		next := in(tr)
		mu.Lock()
		defer mu.Unlock()
		curIn = next
		ver++
		return ver
	}

	return rx.NewResourceSource(ctx, inputVersion, func(fctx context.Context, _ uint64) (Out, error) {
		mu.Lock()
		arg := curIn
		mu.Unlock()
		return t.Run(fctx, arg)
	}, opts...)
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
