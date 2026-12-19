package pagelife

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// registerCleanup removes its listener only when ctx is cancellable or carries
// an Owner. A context.Background registration is never removed, which is the
// lifetime the exported OnPageHide and OnBeforeUnload document.
func TestRegisterCleanupLifetime(t *testing.T) {
	tests := []struct {
		name string
		// scope returns the context to register with and the action that ends
		// the scope.
		scope func(t *testing.T) (context.Context, func())
		// wantRun reports whether the cleanup should run once the scope ends.
		wantRun bool
	}{
		{
			name: "background context never runs cleanup",
			scope: func(*testing.T) (context.Context, func()) {
				return context.Background(), func() {}
			},
			wantRun: false,
		},
		{
			name: "cancelled context runs cleanup",
			scope: func(*testing.T) (context.Context, func()) {
				ctx, cancel := context.WithCancel(context.Background())
				return ctx, cancel
			},
			wantRun: true,
		},
		{
			name: "owner dispose runs cleanup",
			scope: func(t *testing.T) (context.Context, func()) {
				t.Helper()
				ctx, owner := rx.NewRootContext(context.Background())
				return ctx, owner.Dispose
			},
			wantRun: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, end := tc.scope(t)
			var runs atomic.Int32
			done := make(chan struct{}, 1)
			registerCleanup(ctx, func() {
				runs.Add(1)
				done <- struct{}{}
			})

			end()
			if tc.wantRun {
				// context.AfterFunc runs the cleanup on its own goroutine, so wait
				// for it rather than sleeping.
				<-done
			}
			if got, want := runs.Load(), int32(boolToInt(tc.wantRun)); got != want {
				t.Fatalf("cleanup runs = %d, want %d", got, want)
			}
		})
	}
}

// boolToInt is test-only: 1 for true, 0 for false.
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
