package locks_test

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/web/locks"
)

func isolatedCtx() context.Context {
	return locks.WithManager(context.Background(), locks.NewManager())
}

func TestSupportedNative(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "js" && locks.Supported() {
		t.Fatalf("Supported() on %s = true, want false", runtime.GOOS)
	}
}

func TestRequestValidation(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()
	noop := func(context.Context) error { return nil }

	if err := locks.Request(ctx, "", locks.Options{}, noop); !errors.Is(err, locks.ErrInvalidName) {
		t.Fatalf("empty name: got %v, want ErrInvalidName", err)
	}
	if err := locks.Request(ctx, "x", locks.Options{}, nil); !errors.Is(err, locks.ErrInvalidOptions) {
		t.Fatalf("nil fn: got %v, want ErrInvalidOptions", err)
	}
	if err := locks.Request(ctx, "x", locks.Options{Mode: "bogus"}, noop); !errors.Is(err, locks.ErrInvalidOptions) {
		t.Fatalf("invalid mode: got %v, want ErrInvalidOptions", err)
	}
	if err := locks.Request(ctx, "x", locks.Options{Steal: true, IfAvailable: true}, noop); !errors.Is(err, locks.ErrInvalidOptions) {
		t.Fatalf("steal+ifAvailable: got %v, want ErrInvalidOptions", err)
	}
	if err := locks.Request(ctx, "x", locks.Options{Mode: locks.ModeShared, Steal: true}, noop); !errors.Is(err, locks.ErrInvalidOptions) {
		t.Fatalf("steal+shared: got %v, want ErrInvalidOptions", err)
	}
}

func TestRequestErrorAndPanicRelease(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()
	wantErr := errors.New("boom")

	err := locks.Request(ctx, "doc", locks.Options{}, func(context.Context) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("expected panic to propagate")
			}
		}()
		_ = locks.Request(ctx, "doc", locks.Options{}, func(context.Context) error {
			panic("callback panic")
		})
	}()

	// Lock must be released after both error and panic.
	if err := locks.Request(ctx, "doc", locks.Options{IfAvailable: true}, func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("lock leaked after panic: %v", err)
	}
}

func TestExclusiveMutualExclusion(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()

	const workers = 16
	const iters = 20
	var active atomic.Int32
	var maxActive atomic.Int32
	var total atomic.Int32

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < iters; j++ {
				err := locks.Request(ctx, "counter", locks.Options{Mode: locks.ModeExclusive}, func(context.Context) error {
					cur := active.Add(1)
					for {
						prev := maxActive.Load()
						if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
							break
						}
					}
					runtime.Gosched()
					total.Add(1)
					active.Add(-1)
					return nil
				})
				if err != nil {
					t.Errorf("Request failed: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("exclusive max concurrent holders = %d, want 1", got)
	}
	if got := total.Load(); got != workers*iters {
		t.Fatalf("total executions = %d, want %d", got, workers*iters)
	}
}

func TestSharedConcurrentAndExclusiveBlocks(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()

	const readers = 4
	allHolding := make(chan struct{})
	releaseReaders := make(chan struct{})
	var holding atomic.Int32

	var wg sync.WaitGroup
	wg.Add(readers)
	for i := 0; i < readers; i++ {
		go func() {
			defer wg.Done()
			err := locks.Request(ctx, "sheet", locks.Options{Mode: locks.ModeShared}, func(context.Context) error {
				if holding.Add(1) == readers {
					close(allHolding)
				}
				<-releaseReaders
				holding.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("shared Request failed: %v", err)
			}
		}()
	}

	select {
	case <-allHolding:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %d concurrent shared readers (got %d)", readers, holding.Load())
	}

	// Exclusive IfAvailable must fail while readers hold the lock.
	if err := locks.Request(ctx, "sheet", locks.Options{Mode: locks.ModeExclusive, IfAvailable: true}, func(context.Context) error {
		t.Error("exclusive callback should not run while shared readers hold lock")
		return nil
	}); !errors.Is(err, locks.ErrLockUnavailable) {
		t.Fatalf("exclusive IfAvailable while shared held: got %v, want ErrLockUnavailable", err)
	}

	// Another shared IfAvailable must succeed while only readers hold the lock.
	ranShared := false
	if err := locks.Request(ctx, "sheet", locks.Options{Mode: locks.ModeShared, IfAvailable: true}, func(context.Context) error {
		ranShared = true
		return nil
	}); err != nil || !ranShared {
		t.Fatalf("shared IfAvailable while shared held: err=%v ran=%v", err, ranShared)
	}

	// Start a waiting exclusive writer; verify it blocks until all readers release.
	writerEntered := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		writerDone <- locks.Request(ctx, "sheet", locks.Options{Mode: locks.ModeExclusive}, func(context.Context) error {
			if holding.Load() != 0 {
				t.Errorf("writer entered while %d readers still active", holding.Load())
			}
			close(writerEntered)
			return nil
		})
	}()

	// Wait until Query shows the writer pending.
	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		snap, err := locks.Query(ctx)
		if err != nil {
			t.Fatalf("Query failed: %v", err)
		}
		if len(snap.Held) == readers && len(snap.Pending) == 1 && snap.Pending[0].Mode == locks.ModeExclusive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d held + 1 pending exclusive, got held=%+v pending=%+v", readers, snap.Held, snap.Pending)
		}
		<-tick.C
	}

	select {
	case <-writerEntered:
		t.Fatal("writer entered before readers released")
	default:
	}

	close(releaseReaders)
	wg.Wait()

	select {
	case err := <-writerDone:
		if err != nil {
			t.Fatalf("writer failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for writer")
	}

	// After everything finishes, snapshot should be empty.
	snap, err := locks.Query(ctx)
	if err != nil {
		t.Fatalf("final Query failed: %v", err)
	}
	if len(snap.Held) != 0 || len(snap.Pending) != 0 {
		t.Fatalf("expected empty snapshot after release, got held=%+v pending=%+v", snap.Held, snap.Pending)
	}
}

func TestIfAvailableWhenExclusiveHeld(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- locks.Request(ctx, "db", locks.Options{Mode: locks.ModeExclusive}, func(context.Context) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	for _, mode := range []locks.Mode{locks.ModeExclusive, locks.ModeShared} {
		err := locks.Request(ctx, "db", locks.Options{Mode: mode, IfAvailable: true}, func(context.Context) error {
			t.Errorf("callback should not run for mode=%s when exclusive lock held", mode)
			return nil
		})
		if !errors.Is(err, locks.ErrLockUnavailable) {
			t.Fatalf("IfAvailable mode=%s: got %v, want ErrLockUnavailable", mode, err)
		}
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder failed: %v", err)
	}
}

func TestContextCancellationWhileWaitingUnblocksQueue(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()

	// Pre-cancelled context must fail immediately without calling fn.
	preCtx, preCancel := context.WithCancel(ctx)
	preCancel()
	if err := locks.Request(preCtx, "pre", locks.Options{}, func(context.Context) error {
		t.Error("callback should not run on pre-cancelled context")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled Request: got %v, want context.Canceled", err)
	}

	// Hold a shared lock, queue an exclusive writer, then queue a second shared reader behind the writer.
	// Cancelling the waiting exclusive writer must immediately unblock the queued shared reader!
	r1Entered := make(chan struct{})
	r1Release := make(chan struct{})
	r1Done := make(chan error, 1)
	go func() {
		r1Done <- locks.Request(ctx, "fair", locks.Options{Mode: locks.ModeShared}, func(context.Context) error {
			close(r1Entered)
			<-r1Release
			return nil
		})
	}()
	<-r1Entered

	wCtx, wCancel := context.WithCancel(ctx)
	wDone := make(chan error, 1)
	go func() {
		wDone <- locks.Request(wCtx, "fair", locks.Options{Mode: locks.ModeExclusive}, func(context.Context) error {
			t.Error("cancelled writer should not acquire lock")
			return nil
		})
	}()

	// Wait until writer is pending.
	waitPending(t, ctx, 1)

	r2Entered := make(chan struct{})
	r2Done := make(chan error, 1)
	go func() {
		r2Done <- locks.Request(ctx, "fair", locks.Options{Mode: locks.ModeShared}, func(context.Context) error {
			close(r2Entered)
			return nil
		})
	}()

	// Wait until both writer and r2 are pending (proving writer-starvation prevention).
	waitPending(t, ctx, 2)

	// Cancel the pending writer -> r2 must acquire immediately even while r1 still holds the shared lock!
	wCancel()
	if err := <-wDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled writer err = %v, want context.Canceled", err)
	}

	select {
	case <-r2Entered:
	case <-time.After(2 * time.Second):
		t.Fatal("queued shared reader did not unblock after pending exclusive writer cancelled")
	}
	if err := <-r2Done; err != nil {
		t.Fatalf("r2 failed: %v", err)
	}

	close(r1Release)
	if err := <-r1Done; err != nil {
		t.Fatalf("r1 failed: %v", err)
	}
}

func TestStealBreaksExistingHolder(t *testing.T) {
	t.Parallel()
	ctx := isolatedCtx()

	holderEntered := make(chan struct{})
	holderBroken := make(chan struct{})
	holderDone := make(chan error, 1)
	go func() {
		holderDone <- locks.Request(ctx, "leader", locks.Options{Mode: locks.ModeExclusive}, func(lockCtx context.Context) error {
			close(holderEntered)
			<-lockCtx.Done()
			close(holderBroken)
			return lockCtx.Err()
		})
	}()
	<-holderEntered

	stealerRan := false
	err := locks.Request(ctx, "leader", locks.Options{Mode: locks.ModeExclusive, Steal: true}, func(context.Context) error {
		stealerRan = true
		select {
		case <-holderBroken:
		case <-time.After(2 * time.Second):
			t.Error("stolen holder lockCtx was not cancelled")
		}
		return nil
	})
	if err != nil || !stealerRan {
		t.Fatalf("stealer failed: err=%v ran=%v", err, stealerRan)
	}

	if err := <-holderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("stolen holder err = %v, want context.Canceled", err)
	}

	// Lock must be cleanly available afterward.
	if err := locks.Request(ctx, "leader", locks.Options{IfAvailable: true}, func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("lock unavailable after steal completed: %v", err)
	}
}

func TestWithManagerIsolation(t *testing.T) {
	t.Parallel()
	ctxA := isolatedCtx()
	ctxB := isolatedCtx()

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	doneA := make(chan error, 1)
	go func() {
		doneA <- locks.Request(ctxA, "same-name", locks.Options{Mode: locks.ModeExclusive}, func(context.Context) error {
			close(enteredA)
			<-releaseA
			return nil
		})
	}()
	<-enteredA

	// Manager B must acquire "same-name" immediately without blocking on Manager A.
	ranB := false
	if err := locks.Request(ctxB, "same-name", locks.Options{Mode: locks.ModeExclusive, IfAvailable: true}, func(context.Context) error {
		ranB = true
		return nil
	}); err != nil || !ranB {
		t.Fatalf("isolated manager B blocked on manager A: err=%v ran=%v", err, ranB)
	}

	close(releaseA)
	if err := <-doneA; err != nil {
		t.Fatalf("manager A failed: %v", err)
	}
}

func waitPending(t *testing.T, ctx context.Context, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		snap, err := locks.Query(ctx)
		if err != nil {
			t.Fatalf("Query failed: %v", err)
		}
		if len(snap.Pending) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d pending locks, got %+v", want, snap.Pending)
		}
		<-tick.C
	}
}
