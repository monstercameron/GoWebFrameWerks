package rx

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type spyController struct {
	connected    atomic.Int32
	disconnected atomic.Int32
	childCleanup atomic.Int32
}

func (s *spyController) Connect(ctx context.Context) {
	s.connected.Add(1)
	if o, ok := OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			s.childCleanup.Add(1)
		})
	}
}

func (s *spyController) Disconnect() {
	s.disconnected.Add(1)
}

func TestUseControllerWithOwner(t *testing.T) {
	ctx, owner := NewRootContext(context.Background())
	spy := UseController(ctx, &spyController{})

	if spy.connected.Load() != 1 {
		t.Fatalf("expected Connect called once, got %d", spy.connected.Load())
	}
	if spy.disconnected.Load() != 0 {
		t.Fatalf("expected Disconnect not yet called, got %d", spy.disconnected.Load())
	}

	owner.Dispose()

	if spy.disconnected.Load() != 1 {
		t.Fatalf("expected Disconnect called on Owner.Dispose, got %d", spy.disconnected.Load())
	}
	if spy.childCleanup.Load() != 1 {
		t.Fatalf("expected child owner cleanup called on Owner.Dispose, got %d", spy.childCleanup.Load())
	}
}

func TestUseControllerWithoutOwnerUsesContextCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		ctrl := &callbackController{
			onConnect: func(context.Context) {},
			onDisconnect: func() {
				close(done)
			},
		}
		ret := UseController(ctx, ctrl)
		if ret != ctrl {
			t.Fatalf("UseController must return the controller instance")
		}

		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for Disconnect via context.AfterFunc")
		}
	})
}

type callbackController struct {
	onConnect    func(context.Context)
	onDisconnect func()
}

func (c *callbackController) Connect(ctx context.Context) {
	if c.onConnect != nil {
		c.onConnect(ctx)
	}
}

func (c *callbackController) Disconnect() {
	if c.onDisconnect != nil {
		c.onDisconnect()
	}
}

func TestClockControllerTicksAndStopsOnDispose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		clock := UseController(ctx, NewClockController(10*time.Millisecond))

		ticks := make(chan time.Time, 8)
		WatchSync(ctx, func(tr *Track) {
			now := clock.Now(tr)
			select {
			case ticks <- now:
			default:
			}
		})

		// Drain initial synchronous watch value.
		initial := <-ticks
		select {
		case next := <-ticks:
			if next.Before(initial) {
				t.Fatalf("clock moved backwards: %v < %v", next, initial)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for ClockController tick")
		}

		owner.Dispose()
		// Drain any tick queued right before disposal.
		for {
			select {
			case <-ticks:
			default:
				goto drained
			}
		}
	drained:
		time.Sleep(40 * time.Millisecond)
		select {
		case unexpected := <-ticks:
			t.Fatalf("expected no ticks after Dispose, got %v", unexpected)
		default:
		}
	})
}

func TestAsyncTaskControllerSuccessErrorAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		defer owner.Dispose()

		var shouldFail atomic.Bool
		boom := errors.New("task failed")
		done := make(chan struct{}, 4)

		task := UseController(ctx, NewAsyncTaskController(func(tctx context.Context) (string, error) {
			defer func() { done <- struct{}{} }()
			if err := tctx.Err(); err != nil {
				return "", err
			}
			if shouldFail.Load() {
				return "", boom
			}
			return "ok", nil
		}))

		if task.IsLoading(Untracked()) || task.Err(Untracked()) != nil || task.Get(Untracked()) != "" {
			t.Fatalf("expected idle initial state")
		}

		task.Run()
		waitChan(t, done)
		waitUntil(t, func() bool { return !task.IsLoading(Untracked()) })

		if got := task.Get(Untracked()); got != "ok" {
			t.Fatalf("got value %q, want %q", got, "ok")
		}
		if err := task.Err(Untracked()); err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}

		shouldFail.Store(true)
		task.Run()
		waitChan(t, done)
		waitUntil(t, func() bool { return !task.IsLoading(Untracked()) })

		if !errors.Is(task.Err(Untracked()), boom) {
			t.Fatalf("expected boom error, got %v", task.Err(Untracked()))
		}
	})
}

func TestAsyncTaskControllerAutoCancelsOnDisconnect(t *testing.T) {
	ctx, owner := NewRootContext(context.Background())
	started := make(chan struct{})
	cancelled := make(chan struct{})

	task := UseController(ctx, NewAsyncTaskController(func(tctx context.Context) (int, error) {
		close(started)
		<-tctx.Done()
		close(cancelled)
		return 123, tctx.Err()
	}))

	task.Run()
	waitChan(t, started)
	if !task.IsLoading(Untracked()) {
		t.Fatalf("expected Loading=true while task is running")
	}

	owner.Dispose()
	waitChan(t, cancelled)
	if task.IsLoading(Untracked()) {
		t.Fatalf("expected Loading=false after Owner.Dispose")
	}
	if task.Get(Untracked()) != 0 {
		t.Fatalf("expected cancelled run not to overwrite Value, got %d", task.Get(Untracked()))
	}
}

func TestAsyncTaskControllerManualCancelAndSupersede(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := NewRootContext(context.Background())
		defer owner.Dispose()

		var attempt atomic.Int32
		firstStarted := make(chan struct{})
		firstCancelled := make(chan struct{})
		secondDone := make(chan struct{})

		task := UseController(ctx, NewAsyncTaskController(func(tctx context.Context) (string, error) {
			n := attempt.Add(1)
			if n == 1 {
				close(firstStarted)
				<-tctx.Done()
				close(firstCancelled)
				return "stale", nil
			}
			defer close(secondDone)
			return "fresh", nil
		}))

		task.Run()
		waitChan(t, firstStarted)
		// Second Run cancels the first and supersedes its result.
		task.Run()
		waitChan(t, firstCancelled)
		waitChan(t, secondDone)
		waitUntil(t, func() bool { return !task.IsLoading(Untracked()) })

		if got := task.Get(Untracked()); got != "fresh" {
			t.Fatalf("got %q, want %q", got, "fresh")
		}
	})
}

func waitChan(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting on channel")
	}
}

// waitUntil lets every goroutine in the synctest bubble run until it is durably
// blocked, then requires cond to hold. It must be called inside synctest.Test.
func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	synctest.Wait()
	if !cond() {
		t.Fatalf("condition not satisfied once the bubble is idle")
	}
}

func TestAsyncTaskControllerRunAfterDisconnectDoesNotInvoke(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var calls atomic.Int32
		atc := NewAsyncTaskController(func(context.Context) (int, error) {
			calls.Add(1)
			return 1, nil
		})
		UseController(ctx, atc)
		cancel()
		synctest.Wait()

		atc.Run()
		synctest.Wait()
		if got := calls.Load(); got != 0 {
			t.Fatalf("got %d task invocations after the owning ctx was cancelled, want 0", got)
		}

		atc.Connect(context.Background())
		atc.Run()
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("got %d task invocations after Connect, want 1", got)
		}
	})
}
