//go:build !js || !wasm

package scheduler

import (
	"context"
	"runtime"
	"time"
)

func yieldPlatform(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	runtime.Gosched()
	return ctx.Err()
}

func postTaskPlatform(ctx context.Context, _ Priority, fn func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fn()
	return nil
}

func requestIdlePlatform(ctx context.Context, _ time.Duration) (IdleDeadline, error) {
	if err := ctx.Err(); err != nil {
		return IdleDeadline{}, err
	}
	return IdleDeadline{
		TimeRemainingMs: 16,
		DidTimeout:      false,
	}, nil
}
