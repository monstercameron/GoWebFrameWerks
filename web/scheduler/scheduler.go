// Package scheduler provides cooperative main-thread yielding, prioritized
// task scheduling, idle-callback waiting, and chunked slice processing backed
// by browser Prioritized Task Scheduling APIs on js/wasm and lightweight
// Go scheduler primitives on native builds.
package scheduler

import (
	"context"
	"time"
)

// Priority specifies the scheduling priority for PostTask.
type Priority string

const (
	// PriorityUserBlocking is for work that blocks user input.
	PriorityUserBlocking Priority = "user-blocking"
	// PriorityUserVisible is for work the user is waiting on.
	PriorityUserVisible Priority = "user-visible"
	// PriorityBackground is for work that can wait.
	PriorityBackground Priority = "background"
)

const defaultChunkSize = 64

// IdleDeadline describes the remaining idle time budget reported by
// RequestIdle.
type IdleDeadline struct {
	TimeRemainingMs float64
	DidTimeout      bool
}

func normalizePriority(p Priority) Priority {
	switch p {
	case PriorityUserBlocking, PriorityUserVisible, PriorityBackground:
		return p
	default:
		return PriorityUserVisible
	}
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// yieldImpl allows white-box tests to observe exact Yield calls without
// changing production behavior.
var yieldImpl = yieldPlatform

// Yield cooperatively yields control back to the browser event loop (on
// js/wasm) or the Go scheduler (on native builds) so pending user input and
// rendering frames can be processed.
//
// On js/wasm, Yield prefers scheduler.yield(), falling back to
// scheduler.postTask(..., {priority: "user-visible"}) and then setTimeout(0).
func Yield(ctx context.Context) error {
	ctx = normalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	return yieldImpl(ctx)
}

// PostTask schedules fn at the requested Priority and waits for it to finish
// or for ctx to be cancelled.
//
// On js/wasm, PostTask uses scheduler.postTask with an AbortController bound
// to ctx.Done(), falling back to requestIdleCallback (for PriorityBackground)
// or setTimeout(0). On native builds, PostTask checks ctx.Err() and runs fn.
func PostTask(ctx context.Context, priority Priority, fn func()) error {
	ctx = normalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if fn == nil {
		return nil
	}
	return postTaskPlatform(ctx, normalizePriority(priority), fn)
}

// RequestIdle waits until the browser reports an idle period (or timeout
// elapses) and returns the resulting IdleDeadline.
//
// On js/wasm, RequestIdle wraps window.requestIdleCallback with a
// setTimeout(1) fallback for unsupported browsers. On native builds, it checks
// ctx.Err() and returns IdleDeadline{TimeRemainingMs: 16, DidTimeout: false}.
func RequestIdle(ctx context.Context, timeout time.Duration) (IdleDeadline, error) {
	ctx = normalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return IdleDeadline{}, err
	}
	return requestIdlePlatform(ctx, timeout)
}

// ForEachChunked processes items in chunks of chunkSize, cooperatively yielding
// via Yield(ctx) between chunks so long-running Go loops do not starve browser
// input or paint frames.
//
// If chunkSize <= 0, a default chunk size of 64 is used. Processing stops
// immediately and returns the error if ctx is cancelled or fn returns a
// non-nil error.
func ForEachChunked[T any](ctx context.Context, items []T, chunkSize int, fn func(index int, item T) error) error {
	ctx = normalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(items) == 0 || fn == nil {
		return nil
	}
	if chunkSize <= 0 {
		chunkSize = defaultChunkSize
	}

	for start := 0; start < len(items); start += chunkSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + chunkSize
		if end > len(items) {
			end = len(items)
		}
		for i := start; i < end; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := fn(i, items[i]); err != nil {
				return err
			}
		}
		if end < len(items) {
			if err := Yield(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}
