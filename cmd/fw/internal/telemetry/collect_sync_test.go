package telemetry

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

func TestCollectorSyncEnds(t *testing.T) {
	ended, end := context.WithCancel(context.Background())
	end()
	start := func() *Collector {
		c, _ := newTestCollector()
		c.ctx, c.cancel = context.WithCancel(context.Background())
		c.sub = &cdp.Subscription{} // no events: the loop only answers Sync
		c.syncs = make(chan chan struct{})
		return c
	}

	t.Run("answered by the event loop", func(t *testing.T) {
		c := start()
		c.wg.Add(1)
		go c.loop()
		defer func() {
			c.cancel()
			c.wg.Wait()
		}()
		if err := c.Sync(context.Background()); err != nil {
			t.Errorf("got %v, want nil", err)
		}
	})
	t.Run("a stopped collector has nothing to wait for", func(t *testing.T) {
		c := start()
		c.cancel()
		if err := c.Sync(context.Background()); err != nil {
			t.Errorf("got %v, want nil", err)
		}
	})
	t.Run("the caller's context ends first", func(t *testing.T) {
		c := start()
		defer c.cancel()
		if err := c.Sync(ended); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v, want context.Canceled", err)
		}
	})
}
