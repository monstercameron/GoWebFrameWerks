//go:build !js || !wasm

package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestWriteWhileMemosAreCheckedIsNotMissed guards issue 231: another goroutine writes a signal
// while a flush finds out whether the Memos of a computation changed. The computation has to run
// again, also when the check itself finds no change, and later writes have to reach it.
func TestWriteWhileMemosAreCheckedIsNotMissed(t *testing.T) {
	type getter = rx.Getter[int]
	tests := []struct {
		name string
		// reads combines the Memo that is being evaluated and the one that is written meanwhile.
		reads func(ctx context.Context, quiet, doubled getter) getter
	}{
		{"computation reads both", func(_ context.Context, quiet, doubled getter) getter {
			return func(t *rx.Track) int { return quiet(t) + doubled(t) }
		}},
		{"memo reads both", func(ctx context.Context, quiet, doubled getter) getter {
			return rx.NewMemo(ctx, func(t *rx.Track) int { return quiet(t) + doubled(t) }).Get
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			value, trigger, unrelated := rx.New(0), rx.New(false), rx.New(0)
			doubled := rx.NewMemo(ctx, func(t *rx.Track) int { return 2 * value.Get(t) })
			other := rx.NewMemo(ctx, func(t *rx.Track) int { return unrelated.Get(t) })
			// quiet stays 0, so its evaluation alone gives nobody a reason to run.
			quiet := rx.NewMemo(ctx, func(t *rx.Track) int {
				if trigger.Get(t) {
					written := make(chan struct{})
					go func() { value.Set(1); close(written) }()
					<-written
				}
				return other.Get(t) // reading a Memo takes in what was written meanwhile
			})
			read := tc.reads(ctx, quiet.Get, doubled.Get)
			shown := -1
			rx.WatchSync(ctx, func(t *rx.Track) { shown = read(t) })

			trigger.Set(true)
			rx.Flush(ctx)
			if shown != 2 {
				t.Errorf("after the write during the check: got %d, want 2", shown)
			}
			value.Set(5)
			rx.Flush(ctx)
			if shown != 10 {
				t.Errorf("after a later write: got %d, want 10", shown)
			}
		})
	}
}
