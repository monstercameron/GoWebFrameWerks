package rx_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestEveryWaitsAfterSlowCallback guards that the delay of Every runs from the end of fn, so a
// callback slower than the period is never followed at once by the next call.
func TestEveryWaitsAfterSlowCallback(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		d     time.Duration
		work  time.Duration
		gap   time.Duration
		calls int
	}{
		{name: "slow callback", d: 20 * time.Millisecond, work: 50 * time.Millisecond, gap: 70 * time.Millisecond, calls: 4},
		{name: "fast callback", d: 20 * time.Millisecond, work: 0, gap: 20 * time.Millisecond, calls: 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, root := rx.NewRootContext(context.Background())
				defer root.Dispose()
				var starts []time.Time
				done := make(chan struct{})
				rx.Every(ctx, tc.d, func() {
					starts = append(starts, time.Now())
					time.Sleep(tc.work)
					if len(starts) == tc.calls {
						close(done)
					}
				})
				<-done
				for i := 1; i < len(starts); i++ {
					if got := starts[i].Sub(starts[i-1]); got != tc.gap {
						t.Errorf("gap before call %d = %v, want %v", i, got, tc.gap)
					}
				}
			})
		})
	}
}
