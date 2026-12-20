package rx_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestResourceCancelRestoresSettledState guards RX-07: Cancel on an in-flight Resource returns
// it to its last settled state instead of leaving it Pending or Refreshing.
func TestResourceCancelRestoresSettledState(t *testing.T) {
	tests := []struct {
		name      string
		prime     bool
		wantState rx.ResourceState
		wantValue string
	}{
		{name: "no previous value returns to unresolved", prime: false, wantState: rx.ResourceUnresolved, wantValue: ""},
		{name: "previous value returns to ready", prime: true, wantState: rx.ResourceReady, wantValue: "old"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)

				block := make(chan struct{})
				t.Cleanup(func() { close(block) })
				var calls int
				res := rx.NewResource(ctx, func(rctx context.Context) (string, error) {
					calls++
					if tc.prime && calls == 1 {
						return "old", nil
					}
					<-rctx.Done()
					<-block
					return "late", nil
				})
				synctest.Wait()
				if tc.prime {
					if got := res.State(rx.Untracked()); got != rx.ResourceReady {
						t.Fatalf("state before refetch = %v, want Ready", got)
					}
					res.Refetch()
					synctest.Wait()
				}
				if got := res.State(rx.Untracked()); got != rx.ResourcePending && got != rx.ResourceRefreshing {
					t.Fatalf("state in flight = %v, want Pending or Refreshing", got)
				}

				res.Cancel()
				synctest.Wait()

				if got := res.State(rx.Untracked()); got != tc.wantState {
					t.Fatalf("state after Cancel = %v, want %v", got, tc.wantState)
				}
				if got := res.Peek(); got != tc.wantValue {
					t.Fatalf("value after Cancel = %q, want %q", got, tc.wantValue)
				}
			})
		})
	}
}
