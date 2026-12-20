//go:build !js || !wasm

package restaurant

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestStartRunsOneServiceLoop checks that calling Start again, as the shell does
// on every navigation, does not start a second loop: two loops would play the
// same evening twice as fast and double the work of every tick.
func TestStartRunsOneServiceLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *Store
		testkit.Mount(t, func(ctx context.Context) h.Node {
			s = NewStore(ctx)
			return h.None()
		})
		s.Running.Set(true)
		s.Speed.Set(1)
		// Read the clock before the loop starts: after that it belongs to the
		// loop goroutine until synctest.Wait.
		start := s.W.Now
		for range 4 {
			s.Start()
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		elapsed := s.W.Now - start
		// One loop at x1 plays baseRate restaurant seconds a second; four would play four times as many.
		if want := int64(10 * baseRate); elapsed < want-2*baseRate || elapsed > want+2*baseRate {
			t.Errorf("got %d restaurant seconds in 10 s, want about %d from a single loop", elapsed, want)
		}
	})
}
