package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue26Recover runs fn and returns the value it panicked with, or nil.
func bugfixIssue26Recover(fn func()) (got any) {
	defer func() { got = recover() }()
	fn()
	return nil
}

// bugfixIssue26Closed reports whether ch is closed without blocking.
func bugfixIssue26Closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// bugfixIssue26Equal reports whether a and b hold the same strings in order.
func bugfixIssue26Equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestBugfixIssue26OwnerDisposeRunsEveryCleanup guards RX-03: a panicking cleanup must not
// stop the remaining cleanups or the Done channel. Every cleanup runs exactly once in LIFO
// order, and the propagated panic is one of the raised values (Go chains a later panic
// raised while an earlier one unwinds, so the later value is the one recover returns).
func TestBugfixIssue26OwnerDisposeRunsEveryCleanup(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())

	var ran []string
	root.OnCleanup(func() { ran = append(ran, "first-registered") })
	root.OnCleanup(func() { ran = append(ran, "panics-middle"); panic("middle") })
	root.OnCleanup(func() { ran = append(ran, "panics-last"); panic("last") })

	got := bugfixIssue26Recover(root.Dispose)

	wantRan := []string{"panics-last", "panics-middle", "first-registered"}
	if !bugfixIssue26Equal(ran, wantRan) {
		t.Fatalf("cleanups ran = %v, want %v", ran, wantRan)
	}
	if got != "last" && got != "middle" {
		t.Fatalf("propagated panic = %v, want one of the raised values %q or %q", got, "last", "middle")
	}
	if !bugfixIssue26Closed(ctx.Done()) {
		t.Fatalf("ctx.Done() open after Dispose panicked, want closed")
	}
	if !root.Disposed() {
		t.Fatalf("root.Disposed() = false, want true")
	}
}

// TestBugfixIssue26OwnerDisposeChildrenSurvivePanic checks that a panicking parent cleanup
// still tears down child owners and closes their Done channels.
func TestBugfixIssue26OwnerDisposeChildrenSurvivePanic(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	child := root.NewChild()
	childCtx := rx.WithOwner(ctx, child)

	var childRan bool
	child.OnCleanup(func() { childRan = true })
	root.OnCleanup(func() { panic("parent") })

	got := bugfixIssue26Recover(root.Dispose)

	if got != "parent" {
		t.Fatalf("propagated panic = %v, want %q", got, "parent")
	}
	if !childRan {
		t.Fatalf("child cleanup ran = false, want true")
	}
	if !child.Disposed() {
		t.Fatalf("child.Disposed() = false, want true")
	}
	if !bugfixIssue26Closed(childCtx.Done()) {
		t.Fatalf("child ctx.Done() open after parent Dispose, want closed")
	}
	if !bugfixIssue26Closed(ctx.Done()) {
		t.Fatalf("root ctx.Done() open after Dispose, want closed")
	}
}

// TestBugfixIssue26OwnerDisposeComputationCleanupPanic checks that when a computation's
// cleanup panics during owner teardown, the other computations of that owner still run
// their cleanups exactly once, and the owner's Done channel still closes.
func TestBugfixIssue26OwnerDisposeComputationCleanupPanic(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	child := root.NewChild()
	childCtx := rx.WithOwner(ctx, child)
	s := rx.New(0)

	var ran []string
	rx.WatchSync(childCtx, func(tr *rx.Track) {
		_ = s.Get(tr)
		tr.OnCleanup(func() { ran = append(ran, "first-watcher") })
	})
	rx.WatchSync(childCtx, func(tr *rx.Track) {
		_ = s.Get(tr)
		tr.OnCleanup(func() { ran = append(ran, "panics-watcher"); panic("watcher") })
	})

	got := bugfixIssue26Recover(root.Dispose)

	if got != "watcher" {
		t.Fatalf("propagated panic = %v, want %q", got, "watcher")
	}
	wantRan := []string{"panics-watcher", "first-watcher"}
	if !bugfixIssue26Equal(ran, wantRan) {
		t.Fatalf("computation cleanups ran = %v, want %v", ran, wantRan)
	}
	if !bugfixIssue26Closed(childCtx.Done()) {
		t.Fatalf("child ctx.Done() open after parent Dispose, want closed")
	}
}
