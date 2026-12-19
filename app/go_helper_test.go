package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestGoAsyncCompletion(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	done := make(chan context.Context, 1)
	Go(ctx, func(runCtx context.Context) {
		done <- runCtx
	})

	select {
	case gotCtx := <-done:
		if gotCtx != ctx {
			t.Fatalf("Go passed unexpected context")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Go callback")
	}
}

func TestGoNilContextAndNilFn(t *testing.T) {
	// Nil fn must be a safe no-op.
	Go(context.Background(), nil)

	done := make(chan bool, 1)
	Go(nil, func(runCtx context.Context) {
		done <- runCtx != nil && runCtx.Err() == nil
	})

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("expected non-nil active background context for nil ctx")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Go(nil, ...) callback")
	}

	// Panic under nil context (no owner) must be recovered safely without crashing.
	panicked := make(chan struct{}, 1)
	Go(nil, func(context.Context) {
		defer func() { panicked <- struct{}{} }()
		panic("unowned panic")
	})
	select {
	case <-panicked:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unowned panic recovery")
	}
}

func TestGoNonBlockingReturn(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	gate := make(chan struct{})
	finished := make(chan struct{}, 1)

	Go(ctx, func(context.Context) {
		<-gate
		finished <- struct{}{}
	})

	// Go must have returned immediately even while gate is blocked.
	close(gate)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unblocked Go goroutine")
	}
}

func TestGoPanicRecoveryToOwner(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	errCh := make(chan error, 1)
	owner.SetErrorHandler(func(err error) bool {
		errCh <- err
		return true
	})

	cause := errors.New("boom")
	Go(ctx, func(context.Context) {
		panic(cause)
	})

	select {
	case gotErr := <-errCh:
		var pe *PanicError
		if !errors.As(gotErr, &pe) {
			t.Fatalf("expected *PanicError, got %T (%v)", gotErr, gotErr)
		}
		if !errors.Is(gotErr, cause) {
			t.Fatalf("expected errors.Is(err, cause) to be true, got %v", gotErr)
		}
		if len(pe.Stack) == 0 {
			t.Fatal("expected non-empty stack trace from runtime.Stack")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for panic recovery")
	}
}

func TestGoPreCancelledContextAndDisposedOwnerSkip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		var ran atomic.Bool
		Go(cancelledCtx, func(context.Context) {
			ran.Store(true)
		})
		time.Sleep(25 * time.Millisecond)
		if ran.Load() {
			t.Fatal("expected Go not to execute fn when ctx is pre-cancelled")
		}

		// Disposed rx.Owner must also skip execution and ignore late panics safely.
		disposedCtx, owner := rx.NewRootContext(context.Background())
		var errHandlerCalls atomic.Int32
		owner.SetErrorHandler(func(error) bool {
			errHandlerCalls.Add(1)
			return true
		})
		owner.Dispose()

		Go(disposedCtx, func(context.Context) {
			ran.Store(true)
		})
		time.Sleep(25 * time.Millisecond)
		if ran.Load() {
			t.Fatal("expected Go not to execute fn when owner is already disposed")
		}

		// If owner is disposed mid-flight before panic, ReportError must be skipped safely.
		liveCtx, liveOwner := rx.NewRootContext(context.Background())
		var lateCalls atomic.Int32
		liveOwner.SetErrorHandler(func(error) bool {
			lateCalls.Add(1)
			return true
		})
		started := make(chan struct{})
		proceed := make(chan struct{})
		done := make(chan struct{})
		Go(liveCtx, func(context.Context) {
			defer close(done)
			close(started)
			<-proceed
			panic("late panic after disposal")
		})
		<-started
		liveOwner.Dispose()
		close(proceed)
		<-done
		if lateCalls.Load() != 0 || errHandlerCalls.Load() != 0 {
			t.Fatalf("expected 0 error handler calls on disposed owners, got live=%d pre=%d", lateCalls.Load(), errHandlerCalls.Load())
		}
	})
}
