package rx

import (
	"context"
	"testing"
)

// TestBugfixIssue26SlimReRegisteredCleanupRunsOnce registers a cleanup on a computation's
// Track from inside its own cleanup while the owner is disposed. The public Track.OnCleanup
// panics on a stale Track in dev builds, so the registration is made directly, which is
// what a production build (guard compiled out) does. The new cleanup must not run in the
// same pass, Dispose must not loop, and the released node must not keep it.
func TestBugfixIssue26SlimReRegisteredCleanupRunsOnce(t *testing.T) {
	t.Parallel()
	ctx, root := NewRootContext(context.Background())
	const limit = 1000
	var node *compNode
	n := 0
	var again func()
	again = func() {
		n++
		if n < limit {
			node.cleanups = append(node.cleanups, again)
		}
	}
	WatchSync(ctx, func(tr *Track) {
		node = tr.node
		tr.OnCleanup(again)
	})

	root.Dispose()

	if n != 1 {
		t.Fatalf("cleanup ran %d times during Dispose, want 1", n)
	}
	// The released node may be pooled and reused: no stale cleanup may stay on it.
	if len(node.cleanups) != 0 {
		t.Fatalf("released node holds %d stale cleanups, want 0", len(node.cleanups))
	}
}
