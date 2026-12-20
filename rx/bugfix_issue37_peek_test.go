package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue37PeekGetterReadsWithoutTracking guards rx.Peek, the untracked
// read of a Getter that issue #37 asks for in place of spelling out g(rx.Untracked()).
func TestBugfixIssue37PeekGetterReadsWithoutTracking(t *testing.T) {
	t.Parallel()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	s := rx.New(1)
	var getter rx.Getter[int] = s.Get

	tests := []struct {
		name string
		want int
	}{
		{name: "reads current value", want: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := rx.Peek(getter); got != tc.want {
				t.Fatalf("Peek() got %d, want %d", got, tc.want)
			}
		})
	}

	runs := 0
	rx.WatchSync(ctx, func(*rx.Track) {
		runs++
		_ = rx.Peek(getter)
	})
	if runs != 1 {
		t.Fatalf("first run count got %d, want 1", runs)
	}
	s.Set(2)
	if runs != 1 {
		t.Fatalf("Peek subscribed the computation: runs got %d, want 1", runs)
	}
	if got := rx.Peek(rx.Const("x")); got != "x" {
		t.Fatalf("Peek(Const) got %q, want %q", got, "x")
	}
}
