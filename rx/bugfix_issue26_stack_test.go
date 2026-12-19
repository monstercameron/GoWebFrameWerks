package rx_test

import (
	"context"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue26PanickingCleanup is a named callback so that its frame is findable in a stack.
func bugfixIssue26PanickingCleanup() {
	panic("stack probe")
}

// TestBugfixIssue26PropagatedPanicKeepsStack guards the design of the panic boundaries: the
// panic that reaches the caller is the original one, so its stack still contains the user
// callback that raised it.
func TestBugfixIssue26PropagatedPanicKeepsStack(t *testing.T) {
	t.Parallel()
	_, root := rx.NewRootContext(context.Background())
	root.OnCleanup(bugfixIssue26PanickingCleanup)

	var stack string
	var got any
	func() {
		defer func() {
			got = recover()
			stack = string(debug.Stack())
		}()
		root.Dispose()
	}()

	if got != "stack probe" {
		t.Fatalf("propagated panic = %v, want %q", got, "stack probe")
	}
	if !strings.Contains(stack, "bugfixIssue26PanickingCleanup") {
		t.Fatalf("stack of propagated panic lacks the user callback frame:\n%s", stack)
	}
}
