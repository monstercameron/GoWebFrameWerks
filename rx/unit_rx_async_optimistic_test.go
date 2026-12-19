package rx_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitRxAsyncOptimisticNilAndNoOwnerGuards(t *testing.T) {
	t.Run("nil receiver is safe across all methods", func(t *testing.T) {
		var opt *rx.OptimisticValue[string, string]
		if got := opt.Get(rx.Untracked()); got != "" {
			t.Fatalf("nil Get got %q, want \"\"", got)
		}
		if got := opt.Peek(); got != "" {
			t.Fatalf("nil Peek got %q, want \"\"", got)
		}
		if got := opt.IsPending(rx.Untracked()); got {
			t.Fatalf("nil Pending got %v, want false", got)
		}
		if got := opt.PendingCount(rx.Untracked()); got != 0 {
			t.Fatalf("nil PendingCount got %d, want 0", got)
		}
		commit, rollback := opt.Add("+x")
		commit()
		rollback()
	})

	t.Run("nil base and nil apply", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		nilBase := rx.Optimistic(ctx, nil, func(cur string, p string) string {
			return cur + p
		})
		if got := nilBase.Peek(); got != "" {
			t.Fatalf("nil-base initial Peek got %q, want \"\"", got)
		}
		commit, rollback := nilBase.Add("hi")
		if got := nilBase.Peek(); got != "hi" {
			t.Fatalf("nil-base after Add Peek got %q, want %q", got, "hi")
		}
		rollback()
		commit()
		if got := nilBase.Peek(); got != "" {
			t.Fatalf("nil-base after rollback Peek got %q, want \"\"", got)
		}

		base := rx.New("base")
		nilApply := rx.Optimistic[string, string](ctx, base.Get, nil)
		c2, r2 := nilApply.Add("ignored")
		if got := nilApply.Get(rx.Untracked()); got != "base" {
			t.Fatalf("nil-apply Get got %q, want %q", got, "base")
		}
		if got := nilApply.PendingCount(rx.Untracked()); got != 1 {
			t.Fatalf("nil-apply PendingCount got %d, want 1", got)
		}
		c2()
		r2()
		if got := nilApply.PendingCount(rx.Untracked()); got != 0 {
			t.Fatalf("nil-apply PendingCount after commit got %d, want 0", got)
		}
	})

	t.Run("context without owner works without memo", func(t *testing.T) {
		base := rx.New(10)
		opt := rx.Optimistic(context.Background(), base.Get, func(cur, delta int) int {
			return cur + delta
		})

		if got := opt.Get(rx.Untracked()); got != 10 {
			t.Fatalf("Get got %d, want 10", got)
		}
		if got := opt.Peek(); got != 10 {
			t.Fatalf("Peek got %d, want 10", got)
		}
		commit, rollback := opt.Add(5)
		if got := opt.Get(rx.Untracked()); got != 15 {
			t.Fatalf("after Add Get got %d, want 15", got)
		}
		if got := opt.PendingCount(rx.Untracked()); got != 1 {
			t.Fatalf("PendingCount got %d, want 1", got)
		}
		rollback()
		commit()
		if got := opt.Peek(); got != 10 || opt.IsPending(rx.Untracked()) {
			t.Fatalf("after rollback got (%d, %v), want (10, false)", opt.Peek(), opt.IsPending(rx.Untracked()))
		}
	})

	t.Run("already disposed owner makes Add a no-op", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		root.Dispose()

		base := rx.New("orig")
		opt := rx.Optimistic(ctx, base.Get, func(cur, p string) string { return cur + p })
		commit, rollback := opt.Add("+x")
		commit()
		rollback()
		if opt.IsPending(rx.Untracked()) || opt.PendingCount(rx.Untracked()) != 0 {
			t.Fatalf("disposed Optimistic pending got (%v, %d), want (false, 0)",
				opt.IsPending(rx.Untracked()), opt.PendingCount(rx.Untracked()))
		}
		if got := opt.Peek(); got != "orig" {
			t.Fatalf("disposed Optimistic Peek got %q, want %q", got, "orig")
		}
	})
}

func TestUnitRxAsyncOptimisticHeapSnapshotBaseChangeAndReentrancy(t *testing.T) {
	t.Run("more than 4 stacked patches uses heap snapshot and preserves order", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		base := rx.New("")
		opt := rx.Optimistic(ctx, base.Get, func(cur, p string) string { return cur + p })

		labels := []string{"a", "b", "c", "d", "e", "f"}
		rollbacks := make([]func(), len(labels))
		for i, lbl := range labels {
			_, rollbacks[i] = opt.Add(lbl)
		}
		if got := opt.Peek(); got != "abcdef" {
			t.Fatalf("6 patches Peek got %q, want %q", got, "abcdef")
		}
		if got := opt.PendingCount(rx.Untracked()); got != 6 {
			t.Fatalf("PendingCount got %d, want 6", got)
		}

		// Roll back first, last, and middle patches.
		rollbacks[0]()
		rollbacks[5]()
		rollbacks[2]()
		if got := opt.Peek(); got != "bde" {
			t.Fatalf("after partial rollbacks Peek got %q, want %q", got, "bde")
		}

		// Authoritative base change re-folds active patches onto new base.
		base.Set("Z:")
		if got := opt.Peek(); got != "Z:bde" {
			t.Fatalf("after base update Peek got %q, want %q", got, "Z:bde")
		}

		// Roll back remaining patches returns to exact new base.
		rollbacks[1]()
		rollbacks[3]()
		rollbacks[4]()
		if got := opt.Peek(); got != "Z:" || opt.IsPending(rx.Untracked()) {
			t.Fatalf("after all rollbacks got (%q, %v), want (\"Z:\", false)", got, opt.IsPending(rx.Untracked()))
		}
	})

	t.Run("re-entrant Add inside WatchSync converges cleanly", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		base := rx.New(0)
		opt := rx.Optimistic(ctx, base.Get, func(cur, d int) int { return cur + d })

		addedSecond := false
		var seenCounts []int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			c := opt.PendingCount(tr)
			seenCounts = append(seenCounts, c)
			if c == 1 && !addedSecond {
				addedSecond = true
				opt.Add(20)
			}
		})

		opt.Add(10)
		if got := opt.PendingCount(rx.Untracked()); got != 2 {
			t.Fatalf("PendingCount got %d, want 2", got)
		}
		if got := opt.Peek(); got != 30 {
			t.Fatalf("Peek got %d, want 30", got)
		}
		if seenCounts[len(seenCounts)-1] != 2 {
			t.Fatalf("seenCounts got %v, want last element 2", seenCounts)
		}
	})

	t.Run("concurrent Add commit rollback and reads", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		base := rx.New(100)
		opt := rx.Optimistic(ctx, base.Get, func(cur, d int) int { return cur + d })

		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 40; i++ {
					commit, rollback := opt.Add(1)
					_ = opt.Peek()
					_ = opt.Get(rx.Untracked())
					if i%2 == 0 {
						commit()
						rollback() // duplicate idempotent
					} else {
						rollback()
					}
				}
			}()
		}
		wg.Wait()

		if got := opt.PendingCount(rx.Untracked()); got != 0 {
			t.Fatalf("final PendingCount got %d, want 0", got)
		}
		if got := opt.Peek(); got != 100 {
			t.Fatalf("final Peek got %d, want 100", got)
		}
	})
}

func TestUnitRxAsyncUseResourceAdditionalStates(t *testing.T) {
	t.Run("unresolved resource snapshot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			res := rx.NewResource[string](ctx, nil)
			snap := rx.UseResource(ctx, res)
			if snap.Ready || snap.Loading || snap.Err != nil || snap.Value != "" {
				t.Fatalf("unresolved snapshot got %+v, want zero snapshot", snap)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("refreshing without keepPrevious clears Ready and Value", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			gate := make(chan struct{})
			first := true
			res := rx.NewResource(ctx, func(_ context.Context) (string, error) {
				if first {
					first = false
					return "v1", nil
				}
				<-gate
				return "v2", nil
			})
			synctest.Wait()
			if s := rx.UseResource(ctx, res); !s.Ready || s.Loading || s.Value != "v1" {
				t.Fatalf("initial snapshot got %+v, want ready v1", s)
			}

			res.Refetch()
			synctest.Wait()
			if s := rx.UseResource(ctx, res); s.Ready || !s.Loading || s.Value != "" {
				t.Fatalf("refetch snapshot got %+v, want {Value:\"\" Ready:false Loading:true}", s)
			}

			close(gate)
			synctest.Wait()
			if s := rx.UseResource(ctx, res); !s.Ready || s.Loading || s.Value != "v2" {
				t.Fatalf("final snapshot got %+v, want ready v2", s)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}
