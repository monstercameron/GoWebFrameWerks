//go:build !js || !wasm

package rxinternal_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSetFlushWatchFramesEveryFlush(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	rt, ok := rx.RuntimeFromContext(ctx)
	if !ok {
		t.Fatal("the root context has no runtime")
	}
	sig := rx.New(0)
	var got []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if sig.Get(tr) > 0 {
			got = append(got, "run")
		}
	})
	rxinternal.SetFlushWatch(rt, func(active bool) {
		if active {
			got = append(got, "start")
		} else {
			got = append(got, "end")
		}
	})

	sig.Set(1)
	rt.Flush()
	if i, j, k := slices.Index(got, "start"), slices.Index(got, "run"), slices.Index(got, "end"); i < 0 || j < i || k < j {
		t.Errorf("order = %v, want the run between start and end", got)
	}

	rxinternal.SetFlushWatch(rt, nil)
	got = nil
	sig.Set(2)
	rt.Flush()
	if !slices.Equal(got, []string{"run"}) {
		t.Errorf("after removing the watch: %v, want only the run", got)
	}
}
