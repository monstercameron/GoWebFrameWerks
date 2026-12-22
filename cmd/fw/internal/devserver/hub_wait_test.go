package devserver

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// TestWaitNoPendingResources checks that noPendingResources holds only while no
// request is in flight: it returns at once when the network is clear, waits out
// a pending request, and holds once that request finishes.
func TestWaitNoPendingResources(t *testing.T) {
	req := telemetry.WaitRequest{Condition: telemetry.WaitNoPendingResources, TimeoutMs: 1000}
	wait := func(ctx context.Context, s *telemetry.Store) error {
		var res telemetry.WaitResult
		return waitOnStore(ctx, s, req, &res)
	}

	t.Run("clear network holds at once", func(t *testing.T) {
		if err := wait(context.Background(), telemetry.NewStore()); err != nil {
			t.Fatalf("waitOnStore = %v, want it to hold", err)
		}
	})

	t.Run("a pending request blocks until it finishes", func(t *testing.T) {
		s := telemetry.NewStore()
		s.BeginRequest("r1", telemetry.NetworkEntry{URL: "/slow"}, 0, false)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := wait(ctx, s); err == nil {
			t.Fatal("waitOnStore held with a request in flight")
		}
		go s.FinishRequest("r1", nil)
		if err := wait(context.Background(), s); err != nil {
			t.Fatalf("waitOnStore after the request finished = %v, want it to hold", err)
		}
	})
}
