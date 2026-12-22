// Package parallel provides true multi-core CPU parallelism with identical
// semantics on native Go (bounded OS-thread worker goroutines) and js/wasm
// (same-binary self-spawning Web Worker pool with zero extra .wasm downloads).
package parallel

import (
	"context"
	"errors"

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
