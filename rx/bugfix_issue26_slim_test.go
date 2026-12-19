package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue26SlimPanicPosition panics in each position of a cleanup list. A single
// resumable teardown walk must run every cleanup exactly once whichever one panics, first
// to run, last to run or both ends.
func TestBugfixIssue26SlimPanicPosition(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		panics map[string]bool
	}{
		{name: "first to run", panics: map[string]bool{"c3": true}},
		{name: "last to run", panics: map[string]bool{"c1": true}},
		{name: "both ends", panics: map[string]bool{"c3": true, "c1": true}},
		{name: "middle", panics: map[string]bool{"c2": true}},
		{name: "none", panics: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, root := rx.NewRootContext(context.Background())
			var ran []string
			for _, name := range []string{"c1", "c2", "c3"} {
				root.OnCleanup(func() {
					ran = append(ran, name)
					if tc.panics[name] {
						panic(name)
					}
				})
			}

			got := bugfixIssue26Recover(root.Dispose)

			if want := []string{"c3", "c2", "c1"}; !bugfixIssue26Equal(ran, want) {
				t.Fatalf("cleanups ran = %v, want %v", ran, want)
			}
			if (got != nil) != (len(tc.panics) > 0) {
				t.Fatalf("propagated panic = %v, want panic iff a cleanup panics (%d do)", got, len(tc.panics))
			}
			if got != nil && !tc.panics[got.(string)] {
				t.Fatalf("propagated panic = %v, want one of the raised values", got)
			}
			if !bugfixIssue26Closed(ctx.Done()) {
				t.Fatalf("ctx.Done() open after Dispose, want closed")
			}
			if again := bugfixIssue26Recover(root.Dispose); again != nil || len(ran) != 3 {
				t.Fatalf("second Dispose: panic = %v, cleanups ran = %d, want a no-op", again, len(ran))
			}
		})
	}
}

// TestBugfixIssue26SlimTwoOwnersPanic checks a subtree whose owners both have a panicking
// cleanup: every cleanup of every owner runs exactly once and every Done channel closes.
func TestBugfixIssue26SlimTwoOwnersPanic(t *testing.T) {
	t.Parallel()
	rootCtx, root := rx.NewRootContext(context.Background())
	child := root.NewChild()
	childCtx := rx.WithOwner(rootCtx, child)
	grand := child.NewChild()
	grandCtx := rx.WithOwner(rootCtx, grand)

	var ran []string
	record := func(name string, panics bool) func() {
		return func() {
			ran = append(ran, name)
			if panics {
				panic(name)
			}
		}
	}
	root.OnCleanup(record("root-ok", false))
	root.OnCleanup(record("root-panic", true))
	child.OnCleanup(record("child-panic", true))
	child.OnCleanup(record("child-ok", false))
	grand.OnCleanup(record("grand-ok", false))

	got := bugfixIssue26Recover(root.Dispose)

	counts := make(map[string]int, len(ran))
	for _, name := range ran {
		counts[name]++
	}
	for _, name := range []string{"root-ok", "root-panic", "child-panic", "child-ok", "grand-ok"} {
		if counts[name] != 1 {
			t.Errorf("cleanup %q ran %d times, want 1 (order %v)", name, counts[name], ran)
		}
	}
	if got != "root-panic" && got != "child-panic" {
		t.Fatalf("propagated panic = %v, want one of the raised values", got)
	}
	for name, ctx := range map[string]context.Context{"root": rootCtx, "child": childCtx, "grandchild": grandCtx} {
		if !bugfixIssue26Closed(ctx.Done()) {
			t.Errorf("%s ctx.Done() open after Dispose, want closed", name)
		}
	}
}

// TestBugfixIssue26SlimComputationLastCleanupPanics covers the panic in the last cleanup of
// a computation: the computation is still released (it no longer reacts), and the owner's own
// cleanups and Done channel still follow.
func TestBugfixIssue26SlimComputationLastCleanupPanics(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	child := root.NewChild()
	childCtx := rx.WithOwner(ctx, child)
	s := rx.New(0)

	var runs, ownerCleanups int
	rx.WatchSync(childCtx, func(tr *rx.Track) {
		runs++
		_ = s.Get(tr)
		tr.OnCleanup(func() { panic("only cleanup") })
	})
	child.OnCleanup(func() { ownerCleanups++ })
	root.OnCleanup(func() { ownerCleanups++ })

	got := bugfixIssue26Recover(root.Dispose)

	if got != "only cleanup" {
		t.Fatalf("propagated panic = %v, want %q", got, "only cleanup")
	}
	if ownerCleanups != 2 {
		t.Fatalf("owner cleanups ran = %d, want 2", ownerCleanups)
	}
	if !bugfixIssue26Closed(childCtx.Done()) || !bugfixIssue26Closed(ctx.Done()) {
		t.Fatalf("Done channels not both closed after Dispose")
	}
	before := runs
	s.Set(1)
	if runs != before {
		t.Fatalf("watcher ran %d more times after Dispose, want 0", runs-before)
	}
}

// TestBugfixIssue26SlimCleanupDisposesOtherOwner checks a cleanup that disposes an unrelated
// owner, itself holding a panicking cleanup: both teardowns finish, the outer one resumes
// after the inner panic is handled by its caller.
func TestBugfixIssue26SlimCleanupDisposesOtherOwner(t *testing.T) {
	t.Parallel()
	outerCtx, outer := rx.NewRootContext(context.Background())
	otherCtx, other := rx.NewRootContext(context.Background())

	var ran []string
	other.OnCleanup(func() { ran = append(ran, "other-first") })
	other.OnCleanup(func() { ran = append(ran, "other-panic"); panic("other") })
	outer.OnCleanup(func() { ran = append(ran, "outer-first") })
	outer.OnCleanup(func() {
		ran = append(ran, "outer-disposes-other")
		other.Dispose()
		ran = append(ran, "unreachable")
	})
	outer.OnCleanup(func() { ran = append(ran, "outer-last") })

	got := bugfixIssue26Recover(outer.Dispose)

	want := []string{"outer-last", "outer-disposes-other", "other-panic", "other-first", "outer-first"}
	if !bugfixIssue26Equal(ran, want) {
		t.Fatalf("cleanups ran = %v, want %v", ran, want)
	}
	if got != "other" {
		t.Fatalf("propagated panic = %v, want %q", got, "other")
	}
	if !bugfixIssue26Closed(outerCtx.Done()) || !bugfixIssue26Closed(otherCtx.Done()) {
		t.Fatalf("Done channels not both closed after Dispose")
	}
}

// TestBugfixIssue26SlimDisposeFromOwnTree calls Dispose on the tree from inside one of its
// own cleanups. The nested calls must neither run anything twice nor deadlock, with or
// without a panic after them.
func TestBugfixIssue26SlimDisposeFromOwnTree(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		panicLast bool
	}{
		{name: "no panic"},
		{name: "panic after nested dispose", panicLast: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, root := rx.NewRootContext(context.Background())
			child := root.NewChild()
			childCtx := rx.WithOwner(ctx, child)

			counts := make(map[string]int, 4)
			root.OnCleanup(func() { counts["root"]++ })
			child.OnCleanup(func() { counts["child-a"]++ })
			child.OnCleanup(func() {
				counts["child-b"]++
				root.Dispose()
				child.Dispose()
				if tc.panicLast {
					panic("after nested")
				}
			})
			child.OnCleanup(func() { counts["child-c"]++ })

			got := bugfixIssue26Recover(root.Dispose)

			for _, name := range []string{"root", "child-a", "child-b", "child-c"} {
				if counts[name] != 1 {
					t.Errorf("cleanup %q ran %d times, want 1", name, counts[name])
				}
			}
			if tc.panicLast && got != "after nested" {
				t.Fatalf("propagated panic = %v, want %q", got, "after nested")
			}
			if !tc.panicLast && got != nil {
				t.Fatalf("unexpected panic %v", got)
			}
			if !bugfixIssue26Closed(ctx.Done()) || !bugfixIssue26Closed(childCtx.Done()) {
				t.Fatalf("Done channels not both closed after Dispose")
			}
		})
	}
}
