package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type connectOnlyController struct {
	connected atomic.Int32
}

func (c *connectOnlyController) Connect(context.Context) {
	c.connected.Add(1)
}

func TestUnitSelectorO1AndLifecycleEdges(t *testing.T) {
	t.Parallel()

	t.Run("same-value set notifies zero watchers and zero key works", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		selected := rx.New(0)
		sel := rx.NewSelector(ctx, selected.Get)

		runs0, runs1 := 0, 0
		var active0, active1 bool
		rx.WatchSync(ctx, func(tr *rx.Track) {
			runs0++
			active0 = sel.IsSelected(tr, 0)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			runs1++
			active1 = sel.IsSelected(tr, 1)
		})

		if !active0 || active1 || !sel.PeekSelected(0) || sel.PeekSelected(1) {
			t.Fatalf("initial active=(%v,%v), want (true,false)", active0, active1)
		}
		selected.Set(0)
		if runs0 != 1 || runs1 != 1 {
			t.Fatalf("same-value set got runs=(%d,%d), want (1,1)", runs0, runs1)
		}

		// Transition to unsubscribed key 999 notifies only old key 0.
		selected.Set(999)
		if runs0 != 2 || runs1 != 1 || active0 || !sel.PeekSelected(999) {
			t.Fatalf("to unsubscribed got runs=(%d,%d) active0=%v, want (2,1,false)", runs0, runs1, active0)
		}

		// Transition from unsubscribed 999 to subscribed 1 notifies only key 1.
		selected.Set(1)
		if runs0 != 2 || runs1 != 2 || !active1 {
			t.Fatalf("from unsubscribed got runs=(%d,%d) active1=%v, want (2,2,true)", runs0, runs1, active1)
		}
	})

	t.Run("multiple subscribers on same key and partial disposal", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		selected := rx.New("a")
		sel := rx.NewSelector(ctx, selected.Get)

		child1 := rx.NewChildOwner(root)
		child2 := rx.NewChildOwner(root)

		var runs1, runs2 int
		rx.WatchSync(rx.WithOwner(ctx, child1), func(tr *rx.Track) {
			runs1++
			_ = sel.IsSelected(tr, "b")
		})
		rx.WatchSync(rx.WithOwner(ctx, child2), func(tr *rx.Track) {
			runs2++
			_ = sel.IsSelected(tr, "b")
		})

		// Disposing one subscriber keeps the other active.
		child1.Dispose()
		selected.Set("b")
		if runs1 != 1 || runs2 != 2 {
			t.Fatalf("got runs=(%d,%d), want (1,2)", runs1, runs2)
		}

		child2.Dispose()
		selected.Set("a")
		if runs1 != 1 || runs2 != 2 {
			t.Fatalf("after both disposed got runs=(%d,%d), want (1,2)", runs1, runs2)
		}
	})

	t.Run("slab rollover boundary across 63 64 65 128 keys", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		selected := rx.New(-1)
		sel := rx.NewSelector(ctx, selected.Get)

		const n = 130
		runs := make([]int, n)
		active := make([]bool, n)
		for i := range n {
			k := i
			rx.WatchSync(ctx, func(tr *rx.Track) {
				runs[k]++
				active[k] = sel.IsSelected(tr, k)
			})
		}

		for _, target := range []int{0, 63, 64, 65, 127, 128, 129} {
			selected.Set(target)
			if !active[target] || !sel.PeekSelected(target) {
				t.Fatalf("target %d not active", target)
			}
		}
		totalExtra := 0
		for i := range n {
			totalExtra += runs[i] - 1
		}
		// 1st transition: +1; next 6 transitions: +2 each = 13.
		if totalExtra != 13 {
			t.Fatalf("got totalExtra=%d, want 13", totalExtra)
		}
	})

	t.Run("Is nil track panics RXStaleTrack", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		selected := rx.New(1)
		sel := rx.NewSelector(ctx, selected.Get)
		assertUnitErrCode(t, func() {
			_ = sel.IsSelected(nil, 1)
		}, errcode.RXStaleTrack)
	})

	t.Run("disposing selector owner stops notifications", func(t *testing.T) {
		selCtx, selOwner := rx.NewRootContext(context.Background())
		subCtx, subOwner := rx.NewRootContext(context.Background())
		t.Cleanup(subOwner.Dispose)

		selected := rx.New(1)
		sel := rx.NewSelector(selCtx, selected.Get)

		runs := 0
		rx.WatchSync(subCtx, func(tr *rx.Track) {
			runs++
			_ = sel.IsSelected(tr, 2)
		})

		selOwner.Dispose()
		selected.Set(2)
		if runs != 1 || sel.PeekSelected(2) {
			t.Fatalf("got (runs=%d, peek2=%v), want (1, false)", runs, sel.PeekSelected(2))
		}
	})

	t.Run("comparable struct keys and dynamic key switching", func(t *testing.T) {
		type key struct{ Group, ID int }
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		selected := rx.New(key{1, 1})
		watchKey := rx.New(key{1, 1})
		sel := rx.NewSelector(ctx, selected.Get)

		var seen []bool
		rx.WatchSync(ctx, func(tr *rx.Track) {
			k := watchKey.Get(tr)
			seen = append(seen, sel.IsSelected(tr, k))
		})

		watchKey.Set(key{1, 2}) // switches subscription from {1,1} to {1,2} -> false
		selected.Set(key{1, 1}) // no change
		selected.Set(key{1, 2}) // notifies {1,2} -> true
		selected.Set(key{2, 1}) // leaves {1,2} -> false

		want := []bool{true, false, true, false}
		if len(seen) != len(want) {
			t.Fatalf("got seen=%v, want %v", seen, want)
		}
		for i := range want {
			if seen[i] != want[i] {
				t.Fatalf("seen[%d] got %v, want %v (all=%v)", i, seen[i], want[i], seen)
			}
		}
	})
}

func TestUnitSelectorConcurrentAccess(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	selected := rx.New(0)
	sel := rx.NewSelector(ctx, selected.Get)

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				k := (id*17 + i) % 16
				child := rx.NewChildOwner(root)
				rx.WatchSync(rx.WithOwner(ctx, child), func(tr *rx.Track) {
					_ = sel.IsSelected(tr, k)
				})
				_ = sel.PeekSelected(k)
				if i%3 == 0 {
					selected.Set(k)
				}
				child.Dispose()
			}
		}(g)
	}
	wg.Wait()

	finalKey := selected.Peek()
	for k := range 16 {
		if got, want := sel.PeekSelected(k), k == finalKey; got != want {
			t.Fatalf("after concurrent access sel.Peek(%d) got %v, want %v (finalKey=%d)", k, got, want, finalKey)
		}
	}

	// Verify O(1) notification still works accurately after concurrent churn.
	const kTarget, kOther = 99, 100
	var targetRuns, otherRuns int
	var targetActive, otherActive bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		targetRuns++
		targetActive = sel.IsSelected(tr, kTarget)
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		otherRuns++
		otherActive = sel.IsSelected(tr, kOther)
	})

	selected.Set(kTarget)
	if !targetActive || otherActive || targetRuns != 2 || otherRuns != 1 {
		t.Fatalf("after Set(%d) got active=(%v,%v) runs=(%d,%d), want (true,false) (2,1)",
			kTarget, targetActive, otherActive, targetRuns, otherRuns)
	}
	selected.Set(kOther)
	if targetActive || !otherActive || targetRuns != 3 || otherRuns != 2 {
		t.Fatalf("after Set(%d) got active=(%v,%v) runs=(%d,%d), want (false,true) (3,2)",
			kOther, targetActive, otherActive, targetRuns, otherRuns)
	}
}

func TestUnitUseControllerEdges(t *testing.T) {
	t.Parallel()

	t.Run("untyped nil Controller is no-op", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		if got := rx.UseController[rx.Controller](ctx, nil); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})

	t.Run("typed nil pointer Controller does not invoke Connect", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		var nilCtrl *connectOnlyController
		_ = rx.UseController(ctx, nilCtrl)
	})

	t.Run("nil ctx and non-disconnectable controller", func(t *testing.T) {
		c := &connectOnlyController{}
		ret := rx.UseController(nil, c)
		if ret != c || c.connected.Load() != 1 {
			t.Fatalf("got (ret==c:%v, connected=%d), want (true, 1)", ret == c, c.connected.Load())
		}
	})

	t.Run("already-disposed owner and already-cancelled ctx skip Connect", func(t *testing.T) {
		dCtx, dOwner := rx.NewRootContext(context.Background())
		dOwner.Dispose()
		c1 := &connectOnlyController{}
		rx.UseController(dCtx, c1)
		if c1.connected.Load() != 0 {
			t.Fatalf("disposed owner got connected=%d, want 0", c1.connected.Load())
		}

		cCtx, cancel := context.WithCancel(context.Background())
		cancel()
		c2 := &connectOnlyController{}
		rx.UseController(cCtx, c2)
		if c2.connected.Load() != 0 {
			t.Fatalf("cancelled ctx got connected=%d, want 0", c2.connected.Load())
		}

		oCtx, owner := rx.NewRootContext(cCtx)
		t.Cleanup(owner.Dispose)
		c3 := &connectOnlyController{}
		rx.UseController(oCtx, c3)
		if c3.connected.Load() != 0 {
			t.Fatalf("cancelled owner ctx got connected=%d, want 0", c3.connected.Load())
		}
	})

	t.Run("owner dispose cancels context watcher without double Disconnect", func(t *testing.T) {
		baseCtx, cancel := context.WithCancel(context.Background())
		ctx, owner := rx.NewRootContext(baseCtx)
		var disconn atomic.Int32
		rx.UseController(ctx, &unitCallbackCtrl{
			onDisconnect: func() { disconn.Add(1) },
		})
		owner.Dispose()
		cancel()
		if got := disconn.Load(); got != 1 {
			t.Fatalf("got Disconnect count=%d, want 1", got)
		}
	})
}

type unitCallbackCtrl struct {
	onConnect    func(context.Context)
	onDisconnect func()
}

func (c *unitCallbackCtrl) Connect(ctx context.Context) {
	if c.onConnect != nil {
		c.onConnect(ctx)
	}
}

func (c *unitCallbackCtrl) Disconnect() {
	if c.onDisconnect != nil {
		c.onDisconnect()
	}
}

func TestUnitClockControllerEdges(t *testing.T) {
	t.Parallel()

	var nilClock *rx.ClockController
	nilClock.Connect(context.Background())
	nilClock.Disconnect()
	if got := nilClock.Now(rx.Untracked()); !got.IsZero() {
		t.Fatalf("got %v, want zero time", got)
	}

	// Non-positive intervals update Now once without starting a ticker.
	for _, interval := range []time.Duration{0, -10 * time.Millisecond} {
		clock := rx.NewClockController(interval)
		clock.Connect(nil)
		if got := clock.Now(rx.Untracked()); got.IsZero() {
			t.Fatalf("interval %v got zero timestamp, want non-zero", interval)
		}
		clock.Disconnect()
		clock.Disconnect()
	}

	// Already-cancelled ctx updates Now without starting a ticker.
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	clock := rx.NewClockController(5 * time.Millisecond)
	clock.Connect(cCtx)
	if got := clock.Now(rx.Untracked()); got.IsZero() {
		t.Fatal("got zero timestamp, want non-zero")
	}
	clock.Disconnect()
}

func TestUnitAsyncTaskControllerNilAndErrorCodes(t *testing.T) {
	t.Parallel()

	var nilTask *rx.AsyncTaskController[int]
	nilTask.Connect(context.Background())
	nilTask.Disconnect()
	nilTask.Cancel()
	nilTask.Run()
	if nilTask.Get(rx.Untracked()) != 0 || nilTask.IsLoading(rx.Untracked()) || nilTask.Err(rx.Untracked()) != nil {
		t.Fatal("nil AsyncTaskController getters returned non-zero")
	}

	// Nil runFn is a safe no-op.
	empty := rx.NewAsyncTaskController[string](nil)
	empty.Run()
	if empty.IsLoading(rx.Untracked()) {
		t.Fatal("got Loading=true for nil runFn, want false")
	}

	// Cancel while idle is a safe no-op.
	idle := rx.NewAsyncTaskController(func(context.Context) (string, error) { return "x", nil })
	idle.Connect(nil)
	idle.Cancel()
	idle.Cancel()
	if idle.IsLoading(rx.Untracked()) {
		t.Fatal("got Loading=true after idle Cancel, want false")
	}

	// Run on already-cancelled ctx or disposed owner does not start.
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	started := false
	cTask := rx.NewAsyncTaskController(func(context.Context) (int, error) {
		started = true
		return 1, nil
	})
	cTask.Connect(cCtx)
	cTask.Run()
	if started || cTask.IsLoading(rx.Untracked()) {
		t.Fatalf("got (started=%v, loading=%v), want (false, false)", started, cTask.IsLoading(rx.Untracked()))
	}

	// Verify errcode.ConcPanic metadata helper compiles and matches expectations.
	if spec, ok := errcode.Lookup(errcode.ConcPanic); !ok || spec.Code != errcode.ConcPanic {
		t.Fatalf("got Lookup(ConcPanic)=(%v,%v), want ok=true", spec, ok)
	}
	_ = errors.New("unused guard")
}
