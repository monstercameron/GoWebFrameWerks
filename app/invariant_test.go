package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestInvariantRegisterPassFail(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	if got := CheckInvariants(); got != nil {
		t.Fatalf("expected nil with no invariants registered, got %+v", got)
	}

	broken := false
	unregPass := Invariant(ctx, "always-ok", func() error { return nil })
	defer unregPass()
	unregCond := Invariant(ctx, "non-negative", func() error {
		if broken {
			return errors.New("count went negative")
		}
		return nil
	})
	defer unregCond()

	if got := CheckInvariants(); got != nil {
		t.Fatalf("expected nil when all invariants pass, got %+v", got)
	}

	broken = true
	got := CheckInvariants()
	if len(got) != 1 {
		t.Fatalf("expected 1 failure, got %+v", got)
	}
	if got[0].Name != "non-negative" || got[0].Err != "count went negative" {
		t.Fatalf("unexpected failure payload: %+v", got[0])
	}
}

func TestInvariantPanicRecovery(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	unreg1 := Invariant(ctx, "panic-err", func() error {
		panic(errors.New("boom-err"))
	})
	defer unreg1()
	unreg2 := Invariant(ctx, "panic-str", func() error {
		panic("boom-str")
	})
	defer unreg2()
	unreg3 := Invariant(ctx, "panic-val", func() error {
		panic(42)
	})
	defer unreg3()
	unreg4 := Invariant(ctx, "after-panics", func() error {
		return errors.New("still ran")
	})
	defer unreg4()

	got := CheckInvariants()
	if len(got) != 4 {
		t.Fatalf("expected 4 failures, got %+v", got)
	}
	if got[0].Name != "panic-err" || !strings.Contains(got[0].Err, "boom-err") {
		t.Fatalf("unexpected error panic failure: %+v", got[0])
	}
	if got[1].Name != "panic-str" || !strings.Contains(got[1].Err, "boom-str") {
		t.Fatalf("unexpected string panic failure: %+v", got[1])
	}
	if got[2].Name != "panic-val" || got[2].Err != "panic recovered" {
		t.Fatalf("unexpected value panic failure: %+v", got[2])
	}
	if got[3].Name != "after-panics" || got[3].Err != "still ran" {
		t.Fatalf("expected subsequent invariants to still run, got %+v", got[3])
	}
}

func TestInvariantOwnerDisposalCleanup(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	childOwner := owner.NewChild()
	childCtx := rx.WithOwner(ctx, childOwner)
	defer owner.Dispose()

	calls := 0
	Invariant(childCtx, "child-inv", func() error {
		calls++
		return errors.New("child failed")
	})

	if got := CheckInvariants(); len(got) != 1 || calls != 1 {
		t.Fatalf("expected active child invariant to fail once, got=%+v calls=%d", got, calls)
	}

	childOwner.Dispose()

	if got := CheckInvariants(); got != nil || calls != 1 {
		t.Fatalf("expected disposed child invariant to unregister, got=%+v calls=%d", got, calls)
	}

	// Registering on an already-disposed owner must be a no-op.
	unreg := Invariant(childCtx, "post-dispose", func() error {
		return errors.New("should never register")
	})
	unreg()
	unreg()
	if got := CheckInvariants(); got != nil {
		t.Fatalf("expected nil after registering on disposed owner, got %+v", got)
	}
}

func TestInvariantContextCancelAndIdempotentUnregister(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())

		calls := 0
		unreg := Invariant(ctx, "ctx-inv", func() error {
			calls++
			return errors.New("ctx failed")
		})

		if got := CheckInvariants(); len(got) != 1 || calls != 1 {
			t.Fatalf("expected 1 failure before cancel, got=%+v calls=%d", got, calls)
		}

		cancel()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if CheckInvariants() == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if got := CheckInvariants(); got != nil {
			t.Fatalf("expected invariant to unregister after ctx cancel, got %+v", got)
		}

		// Idempotent unregister calls must never panic.
		unreg()
		unreg()

		// Pre-cancelled context and nil check are safe no-ops.
		Invariant(ctx, "already-cancelled", func() error { return errors.New("nope") })()
		Invariant(context.Background(), "nil-check", nil)()
		if got := CheckInvariants(); got != nil {
			t.Fatalf("expected nil after no-op registrations, got %+v", got)
		}
	})
}

func TestInvariantReentrantAndConcurrentSafety(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var unregSelf func()
	unregSelf = Invariant(ctx, "self-unreg", func() error {
		unregSelf()
		return nil
	})

	if got := CheckInvariants(); got != nil {
		t.Fatalf("expected nil on self-unregistering invariant, got %+v", got)
	}
	unregSelf()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				u := Invariant(ctx, "concurrent", func() error { return nil })
				_ = CheckInvariants()
				u()
				u()
			}
		}()
	}
	wg.Wait()
	if got := CheckInvariants(); got != nil {
		t.Fatalf("expected nil after concurrent churn, got %+v", got)
	}
}
