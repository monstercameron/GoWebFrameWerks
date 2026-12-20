package rx_test

import (
	"context"
	"errors"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type stringCodec struct{}

func (stringCodec) Marshal(v any) ([]byte, error) {
	return []byte(v.(string)), nil
}

func (stringCodec) Unmarshal(data []byte, dst any) error {
	*(dst.(*string)) = string(data)
	return nil
}

func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	if p := pprof.Lookup("goroutineleak"); p != nil {
		if p.Count() > 0 {
			t.Fatalf("goroutineleak profile reported %d leaked goroutines", p.Count())
		}
	}
}

func TestResourceLifecycleAndBootHydration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// 1. SSR Boot hydration skips initial fetch.
		rxinternal.SetBootData(root.Runtime(), "user:1", []byte("alice"))
		bootFetched := false
		hydratedRes := rx.NewResource(ctx, func(_ context.Context) (string, error) {
			bootFetched = true
			return "network", nil
		}, rx.WithKey[string]("user:1"), rx.WithCodec[string](stringCodec{}))

		if bootFetched {
			t.Fatalf("hydrated Resource should not fire initial fetch")
		}
		if v, ok := hydratedRes.Data(rx.Untracked()); !ok || v != "alice" {
			t.Fatalf("hydrated Resource got (%q, %v), want (\"alice\", true)", v, ok)
		}

		// 2. Reactive ResourceSource cancels stale fetch when source changes.
		src := rx.New(1)
		started := make(chan int, 4)
		release := make(chan struct{})
		res := rx.NewResourceSource(ctx, src.Get, func(fctx context.Context, id int) (string, error) {
			started <- id
			if id == 1 {
				<-fctx.Done()
				return "", fctx.Err()
			}
			<-release
			return "ok-2", nil
		})

		synctest.Wait()
		if got := <-started; got != 1 {
			t.Fatalf("first fetch id got %d, want 1", got)
		}

		src.Set(2)
		synctest.Wait()
		if got := <-started; got != 2 {
			t.Fatalf("second fetch id got %d, want 2", got)
		}
		if !res.IsLoading(rx.Untracked()) {
			t.Fatalf("expected Resource to be loading")
		}

		close(release)
		synctest.Wait()
		if v, ok := res.Data(rx.Untracked()); !ok || v != "ok-2" {
			t.Fatalf("Ready got (%q, %v), want (\"ok-2\", true)", v, ok)
		}
		if res.Get(rx.Untracked()) != "ok-2" {
			t.Fatalf("Value got %q, want ok-2", res.Get(rx.Untracked()))
		}
		if v, ok := res.PeekData(); !ok || v != "ok-2" {
			t.Fatalf("Peek got (%q, %v), want (\"ok-2\", true)", v, ok)
		}
		if res.Err(rx.Untracked()) != nil {
			t.Fatalf("Err got %v, want nil", res.Err(rx.Untracked()))
		}

		res.Mutate("mutated")
		if v, ok := res.PeekData(); !ok || v != "mutated" {
			t.Fatalf("after Mutate Peek got (%q, %v), want (\"mutated\", true)", v, ok)
		}

		// WithInitial + WithKeepPrevious + Refetch
		var calls atomic.Int32
		initRes := rx.NewResource(ctx, func(_ context.Context) (string, error) {
			calls.Add(1)
			return "refetched", nil
		}, rx.WithInitial("init"), rx.WithKeepPrevious[string]())
		if v, ok := initRes.Data(rx.Untracked()); !ok || v != "init" {
			t.Fatalf("WithInitial Ready got (%q, %v), want (\"init\", true)", v, ok)
		}
		initRes.Refetch()
		synctest.Wait()
		if calls.Load() != 1 || initRes.Get(rx.Untracked()) != "refetched" {
			t.Fatalf("after Refetch got calls=%d val=%q", calls.Load(), initRes.Get(rx.Untracked()))
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestResourceDisposalAndErrorBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())

		var caught error
		root.SetErrorHandler(func(err error) bool {
			caught = err
			return true
		})

		// Panic inside fetch routes to Owner.ReportError.
		panicRes := rx.NewResource(ctx, func(_ context.Context) (int, error) {
			panic(errors.New("fetch exploded"))
		})
		synctest.Wait()
		if panicRes.State(rx.Untracked()) != rx.ResourceErrored || caught == nil {
			t.Fatalf("expected ResourceErrored and caught error, got state=%v err=%v", panicRes.State(rx.Untracked()), caught)
		}

		// Disposing Owner cancels in-flight fetch.
		cancelled := make(chan struct{})
		_ = rx.NewResource(ctx, func(fctx context.Context) (int, error) {
			<-fctx.Done()
			close(cancelled)
			return 0, fctx.Err()
		})
		synctest.Wait()
		root.Dispose()
		synctest.Wait()

		select {
		case <-cancelled:
		default:
			t.Fatalf("expected in-flight Resource fetch to be cancelled on Dispose")
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestActionConcurrencyModes(t *testing.T) {
	t.Run("Drop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			gate := make(chan struct{})
			var calls atomic.Int32
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				calls.Add(1)
				<-gate
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionDrop))

			act.Submit(1)
			act.Submit(2) // dropped while 1 is pending
			synctest.Wait()
			if !act.IsPending(rx.Untracked()) {
				t.Fatalf("expected Pending=true")
			}

			close(gate)
			synctest.Wait()
			if calls.Load() != 1 {
				t.Fatalf("ActionDrop calls got %d, want 1", calls.Load())
			}
			if v, ok := act.Data(rx.Untracked()); !ok || v != 10 {
				t.Fatalf("ActionDrop value got (%d, %v), want (10, true)", v, ok)
			}
		})
	})

	t.Run("Latest", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			gate2 := make(chan struct{})
			act := rx.NewAction(ctx, func(actCtx context.Context, in int) (int, error) {
				if in == 1 {
					<-actCtx.Done()
					return 0, actCtx.Err()
				}
				<-gate2
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionLatest))

			act.Submit(1)
			synctest.Wait()
			act.Submit(2)
			synctest.Wait()
			close(gate2)
			synctest.Wait()

			if v, ok := act.Data(rx.Untracked()); !ok || v != 20 {
				t.Fatalf("ActionLatest value got (%d, %v), want (20, true)", v, ok)
			}
		})
	})

	t.Run("Queue", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			var orderMu sync.Mutex
			var orderRaw []int
			act := rx.NewAction(ctx, func(_ context.Context, in int) (int, error) {
				orderMu.Lock()
				orderRaw = append(orderRaw, in)
				orderMu.Unlock()
				return in, nil
			}, rx.WithConcurrency(rx.ActionQueue))

			act.Submit(1)
			act.Submit(2)
			act.Submit(3)
			synctest.Wait()

			orderMu.Lock()
			order := append([]int(nil), orderRaw...)
			orderMu.Unlock()
			if len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
				t.Fatalf("ActionQueue order got %v, want [1 2 3]", order)
			}
			if act.IsPending(rx.Untracked()) {
				t.Fatalf("expected Pending=false after queue drained")
			}

			act.Reset()
			if _, ok := act.Data(rx.Untracked()); ok {
				t.Fatalf("expected Value ok=false after Reset")
			}
		})
	})
	assertNoGoroutineLeaks(t)
}

func TestNewResourceSourceHydrationPreserved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		rxinternal.SetBootData(root.Runtime(), "user:src", []byte("hydrated-alice"))
		src := rx.New(1)
		fetches := 0
		res := rx.NewResourceSource(ctx, src.Get, func(_ context.Context, id int) (string, error) {
			fetches++
			if id == 1 {
				return "refetched-1", nil
			}
			return "fetched-2", nil
		}, rx.WithKey[string]("user:src"), rx.WithCodec[string](stringCodec{}))

		synctest.Wait()
		if fetches != 0 {
			t.Fatalf("hydrated ResourceSource fired initial fetch: fetches=%d, want 0", fetches)
		}
		if v, ok := res.Data(rx.Untracked()); !ok || v != "hydrated-alice" {
			t.Fatalf("hydrated ResourceSource Ready = (%q, %v), want (\"hydrated-alice\", true)", v, ok)
		}
		if st := res.State(rx.Untracked()); st != rx.ResourceReady {
			t.Fatalf("hydrated ResourceSource State = %v, want ResourceReady", st)
		}

		// Refetch on hydrated ResourceSource must still use initial src (1).
		res.Refetch()
		synctest.Wait()
		if fetches != 1 {
			t.Fatalf("after Refetch fetches=%d, want 1", fetches)
		}
		if v, ok := res.Data(rx.Untracked()); !ok || v != "refetched-1" {
			t.Fatalf("after Refetch Ready = (%q, %v), want (\"refetched-1\", true)", v, ok)
		}

		// Changing src must trigger a new fetch for 2.
		src.Set(2)
		synctest.Wait()
		if fetches != 2 {
			t.Fatalf("after src.Set(2) fetches=%d, want 2", fetches)
		}
		if v, ok := res.Data(rx.Untracked()); !ok || v != "fetched-2" {
			t.Fatalf("after src.Set(2) Ready = (%q, %v), want (\"fetched-2\", true)", v, ok)
		}
	})
	assertNoGoroutineLeaks(t)
}

func TestResourceAndActionConcurrentNonClobbering(t *testing.T) {
	t.Run("ResourceRefetchAndMutate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			slowGate := make(chan struct{})
			var call atomic.Int32
			res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
				n := call.Add(1)
				if n == 1 {
					<-slowGate
					return "stale-1", nil
				}
				return "fresh-2", nil
			})

			synctest.Wait()
			// Mutate cancels req 1 and sets authoritative value.
			res.Mutate("mutated")
			close(slowGate)
			synctest.Wait()

			if v, ok := res.Data(rx.Untracked()); !ok || v != "mutated" {
				t.Fatalf("stale fetch clobbered Mutate: got (%q, %v), want (\"mutated\", true)", v, ok)
			}

			// Concurrent Refetch + Mutate stress.
			var wg sync.WaitGroup
			for g := 0; g < 4; g++ {
				wg.Add(1)
				go func(gid int) {
					defer wg.Done()
					for i := 0; i < 20; i++ {
						if (gid+i)%2 == 0 {
							res.Refetch()
						} else {
							res.Mutate("authoritative")
						}
					}
				}(g)
			}
			wg.Wait()
			res.Mutate("final-mutated")
			synctest.Wait()
			if v, ok := res.Data(rx.Untracked()); !ok || v != "final-mutated" {
				t.Fatalf("final Ready = (%q, %v), want (\"final-mutated\", true)", v, ok)
			}
		})
	})

	t.Run("ActionLatestConcurrentSubmit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			gate1 := make(chan struct{})
			gateLast := make(chan struct{})
			act := rx.NewAction(ctx, func(actCtx context.Context, in int) (int, error) {
				if in < 1000 {
					select {
					case <-gate1:
					case <-actCtx.Done():
						return in * 10, actCtx.Err()
					}
					return in * 10, nil
				}
				<-gateLast
				return in * 10, nil
			}, rx.WithConcurrency(rx.ActionLatest))

			var wg sync.WaitGroup
			for g := 0; g < 4; g++ {
				wg.Add(1)
				go func(gid int) {
					defer wg.Done()
					for i := 1; i <= 15; i++ {
						act.Submit(gid*100 + i)
					}
				}(g)
			}
			wg.Wait()

			act.Submit(1001)
			synctest.Wait()
			if !act.IsPending(rx.Untracked()) {
				t.Fatalf("expected Pending=true while 1001 is in flight")
			}

			close(gate1)
			synctest.Wait()
			if !act.IsPending(rx.Untracked()) {
				t.Fatalf("stale goroutine cleared Pending while 1001 is still in flight")
			}

			close(gateLast)
			synctest.Wait()
			if act.IsPending(rx.Untracked()) {
				t.Fatalf("expected Pending=false after 1001 finished")
			}
			if v, ok := act.Data(rx.Untracked()); !ok || v != 10010 {
				t.Fatalf("ActionLatest Value = (%d, %v), want (10010, true)", v, ok)
			}
			if err := act.Err(rx.Untracked()); err != nil {
				t.Fatalf("ActionLatest Err = %v, want nil", err)
			}
		})
	})
	assertNoGoroutineLeaks(t)
}

func TestResourcePanicStringKeepsMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		var caught error
		root.SetErrorHandler(func(err error) bool {
			caught = err
			return true
		})

		res := rx.NewResource(ctx, func(_ context.Context) (int, error) {
			panic("boom")
		})
		synctest.Wait()
		if res.State(rx.Untracked()) != rx.ResourceErrored {
			t.Fatalf("State() = %v, want ResourceErrored", res.State(rx.Untracked()))
		}
		if caught == nil || !strings.Contains(caught.Error(), "boom") {
			t.Fatalf("reported error = %v, want it to contain %q", caught, "boom")
		}
	})
}
