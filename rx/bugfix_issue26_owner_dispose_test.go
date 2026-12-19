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

// TestBugfixIssue26OwnerDisposeRunsEveryCleanup guards RX-03: a panicking cleanup must not
// stop the remaining cleanups or the Done channel, and the first panic (LIFO order) is re-raised.
func TestBugfixIssue26OwnerDisposeRunsEveryCleanup(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())

	var ran []string
	root.OnCleanup(func() { ran = append(ran, "first-registered") })
	root.OnCleanup(func() { ran = append(ran, "panics-middle"); panic("middle") })
	root.OnCleanup(func() { ran = append(ran, "panics-last"); panic("last") })

	got := bugfixIssue26Recover(root.Dispose)

	wantRan := []string{"panics-last", "panics-middle", "first-registered"}
	if len(ran) != len(wantRan) {
		t.Fatalf("cleanups ran = %v, want %v", ran, wantRan)
	}
	for i := range wantRan {
		if ran[i] != wantRan[i] {
			t.Fatalf("cleanups ran = %v, want %v", ran, wantRan)
		}
	}
	if got != "last" {
		t.Fatalf("re-raised panic = %v, want %q (first panic in LIFO order)", got, "last")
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
		t.Fatalf("re-raised panic = %v, want %q", got, "parent")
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
