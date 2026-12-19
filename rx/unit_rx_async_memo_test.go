package rx_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitRxAsyncSuspenseBoundaryEdgeCases(t *testing.T) {
	t.Run("nil safety and missing context", func(t *testing.T) {
		var nilSB *rx.SuspenseBoundary
		if got := nilSB.PendingCount(rx.Untracked()); got != 0 {
			t.Fatalf("nil PendingCount got %d, want 0", got)
		}
		if got := nilSB.IsPending(rx.Untracked()); got {
			t.Fatalf("nil Pending got %v, want false", got)
		}
		if got := nilSB.PeekPending(); got != 0 {
			t.Fatalf("nil PeekPending got %d, want 0", got)
		}
		if sb, ok := rx.SuspenseBoundaryFromContext(nil); ok || sb != nil {
			t.Fatalf("SuspenseBoundaryFromContext(nil) got (%v, %v), want (nil, false)", sb, ok)
		}
		if sb, ok := rx.SuspenseBoundaryFromContext(context.Background()); ok || sb != nil {
			t.Fatalf("SuspenseBoundaryFromContext(bg) got (%v, %v), want (nil, false)", sb, ok)
		}

		ctx, sb := rx.WithSuspenseBoundary(nil)
		if ctx == nil || sb == nil {
			t.Fatalf("WithSuspenseBoundary(nil) got (%v, %v), want non-nil", ctx, sb)
		}
		gotSB, ok := rx.SuspenseBoundaryFromContext(ctx)
		if !ok || gotSB != sb {
			t.Fatalf("SuspenseBoundaryFromContext got (%v, %v), want (%v, true)", gotSB, ok, sb)
		}

		// Nested boundary shadows outer boundary.
		innerCtx, innerSB := rx.WithSuspenseBoundary(ctx)
		gotInner, ok := rx.SuspenseBoundaryFromContext(innerCtx)
		if !ok || gotInner != innerSB {
			t.Fatalf("nested SuspenseBoundaryFromContext got (%v, %v), want (%v, true)", gotInner, ok, innerSB)
		}
	})

	t.Run("aggregates multiple AsyncMemos and decrements on dispose error and panic", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			root.SetErrorHandler(func(_ error) bool { return true })

			sbCtx, sb := rx.WithSuspenseBoundary(rootCtx)
			childOwner := root.NewChild()
			childCtx := rx.WithOwner(sbCtx, childOwner)

			gateErr := make(chan struct{})
			gatePanic := make(chan struct{})
			gateDispose := make(chan struct{})

			_ = rx.NewAsyncMemo(sbCtx, func(_ *rx.Track, _ context.Context) (int, error) {
				<-gateErr
				return 0, errors.New("boom")
			})
			_ = rx.NewAsyncMemo(sbCtx, func(_ *rx.Track, _ context.Context) (int, error) {
				<-gatePanic
				panic("kaboom")
			})
			_ = rx.NewAsyncMemo(childCtx, func(_ *rx.Track, asyncCtx context.Context) (int, error) {
				select {
				case <-gateDispose:
					return 1, nil
				case <-asyncCtx.Done():
					return 0, asyncCtx.Err()
				}
			})

			// Nil fetch does not increment boundary.
			nilAM := rx.NewAsyncMemo[int](sbCtx, nil)
			if nilAM.IsPendingInitial(rx.Untracked()) {
				t.Fatal("nil-fetch AsyncMemo PendingInitial got true, want false")
			}

			if got := sb.PeekPending(); got != 3 {
				t.Fatalf("PeekPending got %d, want 3", got)
			}

			// Disposing child owner decrements count (and double dispose must not double-decrement).
			childOwner.Dispose()
			childOwner.Dispose()
			synctest.Wait()
			if got := sb.PeekPending(); got != 2 {
				t.Fatalf("after child dispose PeekPending got %d, want 2", got)
			}

			close(gateErr)
			synctest.Wait()
			if got := sb.PeekPending(); got != 1 {
				t.Fatalf("after error PeekPending got %d, want 1", got)
			}

			close(gatePanic)
			synctest.Wait()
			if got := sb.PeekPending(); got != 0 {
				t.Fatalf("after panic PeekPending got %d, want 0", got)
			}
			if sb.IsPending(rx.Untracked()) {
				t.Fatal("Pending got true, want false")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("re-entrant PendingCount watcher sees updated count", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			sbCtx, sb := rx.WithSuspenseBoundary(rootCtx)

			var seen []int
			spawned := false
			gate := make(chan struct{})
			rx.WatchSync(sbCtx, func(tr *rx.Track) {
				c := sb.PendingCount(tr)
				seen = append(seen, c)
				if c == 1 && !spawned {
					spawned = true
					_ = rx.NewAsyncMemo(sbCtx, func(_ *rx.Track, _ context.Context) (int, error) {
						<-gate
						return 2, nil
					})
				}
			})

			_ = rx.NewAsyncMemo(sbCtx, func(_ *rx.Track, _ context.Context) (int, error) {
				<-gate
				return 1, nil
			})
			synctest.Wait()
			if got := sb.PeekPending(); got != 2 {
				t.Fatalf("PeekPending got %d, want 2", got)
			}
			if len(seen) < 2 || seen[len(seen)-1] != 2 {
				t.Fatalf("watcher seen got %v, want last element 2", seen)
			}

			close(gate)
			synctest.Wait()
			if got := sb.PeekPending(); got != 0 {
				t.Fatalf("after settle PeekPending got %d, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncMemoNilAndGuards(t *testing.T) {
	t.Run("nil receiver is safe across all methods", func(t *testing.T) {
		var am *rx.AsyncMemo[string]
		v, ready, err := am.Result(rx.Untracked())
		if v != "" || ready || err != nil {
			t.Fatalf("nil Get got (%q, %v, %v), want (\"\", false, nil)", v, ready, err)
		}
		if got := am.Get(rx.Untracked()); got != "" {
			t.Fatalf("nil Value got %q, want \"\"", got)
		}
		if got := am.Peek(); got != "" {
			t.Fatalf("nil Peek got %q, want \"\"", got)
		}
		if got := am.IsReady(rx.Untracked()); got {
			t.Fatalf("nil Ready got %v, want false", got)
		}
		if got := am.IsLoading(rx.Untracked()); got {
			t.Fatalf("nil Loading got %v, want false", got)
		}
		if got := am.IsPendingInitial(rx.Untracked()); got {
			t.Fatalf("nil PendingInitial got %v, want false", got)
		}
		if got := am.Err(rx.Untracked()); got != nil {
			t.Fatalf("nil Err got %v, want nil", got)
		}
		am.Refetch()
	})

	t.Run("no owner panics with RXNoOwner", func(t *testing.T) {
		unitRxAsyncAssertErrCode(t, func() {
			rx.NewAsyncMemo(context.Background(), func(_ *rx.Track, _ context.Context) (int, error) {
				return 1, nil
			})
		}, errcode.RXNoOwner)
	})

	t.Run("already disposed owner or cancelled ctx skips fetch and suspense", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)
			sbCtx, sb := rx.WithSuspenseBoundary(rootCtx)

			cancelBase, cancel := context.WithCancel(sbCtx)
			cancel()
			var fetched atomic.Int32
			am := rx.NewAsyncMemo(cancelBase, func(_ *rx.Track, _ context.Context) (int, error) {
				fetched.Add(1)
				return 1, nil
			}, nil)
			am.Refetch()
			synctest.Wait()

			if got := fetched.Load(); got != 0 {
				t.Fatalf("fetched got %d, want 0", got)
			}
			if got := sb.PeekPending(); got != 0 {
				t.Fatalf("suspense count got %d, want 0", got)
			}
			if am.IsPendingInitial(rx.Untracked()) || am.IsLoading(rx.Untracked()) || am.IsReady(rx.Untracked()) {
				t.Fatal("dead AsyncMemo should have PendingInitial=false Loading=false Ready=false")
			}

			root.Dispose()
			amDead := rx.NewAsyncMemo(sbCtx, func(_ *rx.Track, _ context.Context) (int, error) {
				fetched.Add(1)
				return 2, nil
			})
			amDead.Refetch()
			synctest.Wait()
			if got := fetched.Load(); got != 0 {
				t.Fatalf("disposed-owner fetched got %d, want 0", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}

func TestUnitRxAsyncMemoLifecycleCancellationAndDynamicDeps(t *testing.T) {
	t.Run("independent context cancellation stops in-flight and prevents refetch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rootCtx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			ctx, cancel := context.WithCancel(rootCtx)
			started := make(chan struct{})
			cancelled := make(chan struct{})
			var runs atomic.Int32
			src := rx.New(1)

			am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, asyncCtx context.Context) (int, error) {
				_ = src.Get(tr)
				if runs.Add(1) == 1 {
					close(started)
				}
				<-asyncCtx.Done()
				close(cancelled)
				return 0, asyncCtx.Err()
			})

			<-started
			cancel()
			synctest.Wait()

			select {
			case <-cancelled:
			default:
				t.Fatal("expected asyncCtx to be cancelled when ctx cancelled")
			}
			src.Set(2)
			am.Refetch()
			synctest.Wait()
			if got := runs.Load(); got != 1 {
				t.Fatalf("runs after ctx cancel got %d, want 1", got)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("out-of-order stale value error and panic are discarded", func(t *testing.T) {
		cases := []struct {
			name        string
			staleAction func() (string, error)
		}{
			{
				name:        "stale value",
				staleAction: func() (string, error) { return "stale-1", nil },
			},
			{
				name:        "stale error",
				staleAction: func() (string, error) { return "", errors.New("stale error") },
			},
			{
				name:        "stale panic",
				staleAction: func() (string, error) { panic("stale panic") },
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, root := rx.NewRootContext(context.Background())
					t.Cleanup(root.Dispose)

					var reported atomic.Int32
					root.SetErrorHandler(func(_ error) bool {
						reported.Add(1)
						return true
					})

					id := rx.New(1)
					gate1 := make(chan struct{})
					am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, _ context.Context) (string, error) {
						v := id.Get(tr)
						if v == 1 {
							<-gate1
							return tc.staleAction()
						}
						return "winner-2", nil
					})

					synctest.Wait()
					id.Set(2)
					synctest.Wait()

					if val, ready, err := am.Result(rx.Untracked()); !ready || err != nil || val != "winner-2" {
						t.Fatalf("winner Get got (%q, %v, %v), want (\"winner-2\", true, nil)", val, ready, err)
					}

					close(gate1)
					synctest.Wait()

					if val, ready, err := am.Result(rx.Untracked()); !ready || err != nil || val != "winner-2" {
						t.Fatalf("after stale completion Get got (%q, %v, %v), want (\"winner-2\", true, nil)", val, ready, err)
					}
					if got := reported.Load(); got != 0 {
						t.Fatalf("stale panic reported %d errors, want 0", got)
					}
				})
			})
		}
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("dynamic dependency switching unsubscribes inactive branch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			useA := rx.New(true)
			a := rx.New("a1")
			b := rx.New("b1")
			var runs atomic.Int32

			am := rx.NewAsyncMemo(ctx, func(tr *rx.Track, _ context.Context) (string, error) {
				runs.Add(1)
				if useA.Get(tr) {
					return a.Get(tr), nil
				}
				return b.Get(tr), nil
			})

			synctest.Wait()
			if am.Peek() != "a1" || runs.Load() != 1 {
				t.Fatalf("initial got (%q, runs=%d), want (\"a1\", 1)", am.Peek(), runs.Load())
			}

			// Mutating inactive branch b must not re-run.
			b.Set("b2")
			synctest.Wait()
			if runs.Load() != 1 {
				t.Fatalf("mutating inactive b triggered runs=%d, want 1", runs.Load())
			}

			// Switch to branch b -> tracks b, unsubscribes from a.
			useA.Set(false)
			synctest.Wait()
			if am.Peek() != "b2" || runs.Load() != 2 {
				t.Fatalf("after switch got (%q, runs=%d), want (\"b2\", 2)", am.Peek(), runs.Load())
			}

			a.Set("a2")
			synctest.Wait()
			if runs.Load() != 2 {
				t.Fatalf("mutating now-inactive a triggered runs=%d, want 2", runs.Load())
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("refetch error keepPrevious true vs false", func(t *testing.T) {
		cases := []struct {
			name      string
			keepPrev  bool
			wantReady bool
			wantVal   string
		}{
			{
				name:      "keepPrevious true keeps prior ready value on refetch error",
				keepPrev:  true,
				wantReady: true,
				wantVal:   "v1",
			},
			{
				name:      "keepPrevious false clears ready value on refetch error",
				keepPrev:  false,
				wantReady: false,
				wantVal:   "",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, root := rx.NewRootContext(context.Background())
					t.Cleanup(root.Dispose)

					boom := errors.New("refetch failed")
					var fail atomic.Bool
					am := rx.NewAsyncMemo(ctx, func(_ *rx.Track, _ context.Context) (string, error) {
						if fail.Load() {
							return "", boom
						}
						return "v1", nil
					}, rx.WithAsyncKeepPrevious[string](tc.keepPrev))

					synctest.Wait()
					fail.Store(true)
					am.Refetch()
					synctest.Wait()

					val, ready, err := am.Result(rx.Untracked())
					if ready != tc.wantReady || val != tc.wantVal || !errors.Is(err, boom) {
						t.Fatalf("Get got (%q, %v, %v), want (%q, %v, %v)",
							val, ready, err, tc.wantVal, tc.wantReady, boom)
					}
					if am.IsLoading(rx.Untracked()) || am.IsPendingInitial(rx.Untracked()) {
						t.Fatal("expected Loading=false and PendingInitial=false after error")
					}
				})
			})
		}
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("panic with error wraps cause and reports ConcPanic", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var caught error
			root.SetErrorHandler(func(err error) bool {
				caught = err
				return true
			})

			cause := errors.New("inner failure")
			_ = rx.NewAsyncMemo(ctx, func(_ *rx.Track, _ context.Context) (string, error) {
				panic(cause)
			})
			synctest.Wait()

			if code, ok := errcode.CodeOf(caught); !ok || code != errcode.ConcPanic {
				t.Fatalf("code got (%v, %v), want (%s, true)", code, ok, errcode.ConcPanic)
			}
			if !errors.Is(caught, cause) {
				t.Fatalf("caught got %v, want wrapped %v", caught, cause)
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})

	t.Run("consecutive uncomparable errors recover because Refetch clears Err", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			t.Cleanup(root.Dispose)

			var n atomic.Int32
			am := rx.NewAsyncMemo(ctx, func(_ *rx.Track, _ context.Context) (string, error) {
				if n.Add(1) == 1 {
					return "", unitRxAsyncUncomparableErr{tags: []string{"a"}}
				}
				return "", unitRxAsyncUncomparableErr{tags: []string{"b"}}
			})
			synctest.Wait()
			am.Refetch()
			synctest.Wait()
			if err := am.Err(rx.Untracked()); err == nil || err.Error() != "b" {
				t.Fatalf("Err got %v, want %q", err, "b")
			}
		})
		unitRxAsyncAssertNoLeaks(t)
	})
}
