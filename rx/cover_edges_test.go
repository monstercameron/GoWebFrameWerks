//go:build !js || !wasm

package rx_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCoverReconcileFastPathsAndSubscribers(t *testing.T) {
	type row struct {
		id  int
		val string
	}
	keyFn := func(r row) int { return r.id }
	eqFn := func(a, b row) bool { return a == b }

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// Fast path B: empty -> populated, plus duplicate key panic in empty -> populated.
	list := rx.NewKeyedList([]row{}, keyFn)
	// The duplicate reconcile runs on a throwaway list so that production, which
	// dedupes instead of panicking, leaves list empty as the dev build does.
	dupTarget := rx.NewKeyedList([]row{}, keyFn)
	code, ok, raw := coverRecoverErrCode(func() {
		rx.ReconcileEqual(ctx, dupTarget, []row{{id: 1, val: "a"}, {id: 1, val: "b"}}, eqFn)
	})
	if isProductionBuild {
		if ok || raw != nil {
			t.Fatalf("empty->populated dup key panic = (%v, %v, %v) in production build, want no panic", raw, ok, code)
		}
	} else if !ok || code != errcode.RXDupKey {
		t.Fatalf("empty->populated dup key panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXDupKey)
	}
	popStats := rx.ReconcileEqual(ctx, list, []row{{id: 1, val: "a"}, {id: 2, val: "b"}, {id: 3, val: "c"}}, eqFn)
	if popStats.Inserted != 3 || list.PeekLen() != 3 {
		t.Fatalf("empty->populated stats = %+v len=%d, want Inserted=3 len=3", popStats, list.PeekLen())
	}

	// Attach multiple subscribers to row 1 and single subscriber to row 2 to cover setRowValForce fanout.
	v1, _, _ := list.RowRead(1)
	v2, _, _ := list.RowRead(2)
	r1SubA, r1SubB, r2Sub := 0, 0, 0
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = v1.Get(tr); r1SubA++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = v1.Get(tr); r1SubB++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = v2.Get(tr); r2Sub++ })

	// Fast path C: same key set permutation with reorder + updated values.
	permStats := rx.ReconcileEqual(ctx, list, []row{{id: 3, val: "c"}, {id: 1, val: "a2"}, {id: 2, val: "b2"}}, eqFn)
	if !permStats.Reordered || permStats.Updated != 2 || permStats.Unchanged != 1 {
		t.Fatalf("permStats = %+v, want Reordered=true Updated=2 Unchanged=1", permStats)
	}
	if r1SubA != 2 || r1SubB != 2 || r2Sub != 2 {
		t.Fatalf("row subscribers = (%d, %d, %d), want (2, 2, 2)", r1SubA, r1SubB, r2Sub)
	}

	// Duplicate key in same-length reconcile panics with RXDupKey and preserves list.
	code, ok, raw = coverRecoverErrCode(func() {
		rx.ReconcileEqual(ctx, list, []row{{id: 3, val: "c"}, {id: 3, val: "dup"}, {id: 1, val: "a2"}}, eqFn)
	})
	if isProductionBuild {
		// Production dedupes: the reconcile keeps keys {3, 1} and drops key 2.
		if ok || raw != nil {
			t.Fatalf("perm dup key panic = (%v, %v, %v) in production build, want no panic", raw, ok, code)
		}
		if got := list.PeekLen(); got != 2 {
			t.Fatalf("list len after production dedupe = %d, want 2", got)
		}
	} else {
		if !ok || code != errcode.RXDupKey {
			t.Fatalf("perm dup key panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXDupKey)
		}
		if got := list.PeekLen(); got != 3 {
			t.Fatalf("list len after dup panic = %d, want 3", got)
		}
	}

	// Update with zero subscribers on row 3.
	_ = rx.ReconcileEqual(ctx, list, []row{{id: 3, val: "c2"}, {id: 1, val: "a2"}, {id: 2, val: "b2"}}, eqFn)
	if got, ok := list.Peek(3); !ok || got.val != "c2" {
		t.Fatalf("row 3 = (%+v, %v), want (c2, true)", got, ok)
	}

	// KeyedList Set / All / Prepend / InsertAt / MoveKey / Swap / Clear coverage.
	list.SetAll([]row{{id: 10, val: "x"}, {id: 20, val: "y"}})
	list.SetAt(1, row{id: 20, val: "y2"})
	list.Prepend(row{id: 5, val: "p"})
	list.InsertAt(2, row{id: 15, val: "m"})
	list.MoveKey(5, 3)
	list.Swap(0, 1)
	if got := list.All(rx.Untracked()); len(got) != 4 {
		t.Fatalf("All len = %d, want 4", len(got))
	}
	list.Clear()
	if got := list.PeekLen(); got != 0 {
		t.Fatalf("len after Clear = %d, want 0", got)
	}
}

func TestCoverAsyncMemoNilAndSuspenseBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var nilMemo *rx.AsyncMemo[string]
		if v, ready, err := nilMemo.Result(rx.Untracked()); v != "" || ready || err != nil {
			t.Fatalf("nilMemo.Get = (%q, %v, %v), want zero", v, ready, err)
		}
		if nilMemo.Get(rx.Untracked()) != "" || nilMemo.Peek() != "" {
			t.Fatal("nilMemo.Value/Peek non-empty")
		}
		if nilMemo.IsReady(rx.Untracked()) || nilMemo.IsLoading(rx.Untracked()) || nilMemo.IsPendingInitial(rx.Untracked()) {
			t.Fatal("nilMemo bool states returned true")
		}
		if nilMemo.Err(rx.Untracked()) != nil {
			t.Fatalf("nilMemo.Err = %v, want nil", nilMemo.Err(rx.Untracked()))
		}
		nilMemo.Refetch()

		var nilBoundary *rx.SuspenseBoundary
		if nilBoundary.PendingCount(rx.Untracked()) != 0 || nilBoundary.PeekPending() != 0 {
			t.Fatal("nilBoundary pending count != 0")
		}
		if got, sbNil := rx.WithSuspenseBoundary(nil); got == nil || sbNil == nil {
			t.Fatal("WithSuspenseBoundary(nil) returned nil")
		}
		if _, ok := rx.SuspenseBoundaryFromContext(nil); ok {
			t.Fatal("SuspenseBoundaryFromContext(nil) returned true")
		}

		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		sCtx, sb := rx.WithSuspenseBoundary(ctx)
		if gotSB, ok := rx.SuspenseBoundaryFromContext(sCtx); !ok || gotSB != sb {
			t.Fatal("SuspenseBoundaryFromContext missing boundary")
		}
		gate := make(chan struct{})
		wantErr := errors.New("async memo fail")
		am := rx.NewAsyncMemo(sCtx, func(*rx.Track, context.Context) (string, error) {
			<-gate
			return "", wantErr
		})
		if !am.IsPendingInitial(rx.Untracked()) || !am.IsLoading(rx.Untracked()) || sb.PendingCount(rx.Untracked()) != 1 {
			t.Fatalf("pending state mismatch: pendingInitial=%v loading=%v sb=%d",
				am.IsPendingInitial(rx.Untracked()), am.IsLoading(rx.Untracked()), sb.PeekPending())
		}
		close(gate)
		synctest.Wait()
		if !errors.Is(am.Err(rx.Untracked()), wantErr) || am.IsLoading(rx.Untracked()) || sb.PeekPending() != 0 {
			t.Fatalf("settled error state: err=%v loading=%v sb=%d",
				am.Err(rx.Untracked()), am.IsLoading(rx.Untracked()), sb.PeekPending())
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverAutoSaveDebounceEqualAndErrorPaths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		src := rx.New("base")
		saveCalls := 0
		var errSeen error
		failNext := true

		ctrl := rx.AutoSave(ctx, src.Get, 30*time.Millisecond, func(_ context.Context, v string) error {
			saveCalls++
			if failNext {
				failNext = false
				return errors.New("save failed")
			}
			return nil
		}, rx.AutoSaveOptions[string]{
			Equal:   func(a, b string) bool { return a == b },
			OnError: func(err error) { errSeen = err },
		})

		// Change then revert back to baseline before debounce fires: skips save, returns Idle.
		src.Set("temp")
		src.Set("base")
		time.Sleep(40 * time.Millisecond)
		synctest.Wait()
		if saveCalls != 0 || ctrl.Status(rx.Untracked()) != rx.AutoSaveIdle || ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("equal-to-baseline: calls=%d status=%v dirty=%v", saveCalls, ctrl.Status(rx.Untracked()), ctrl.IsDirty(rx.Untracked()))
		}

		// Real change triggers error on debounce fire, then Flush retries cleanly.
		src.Set("dirty")
		time.Sleep(40 * time.Millisecond)
		synctest.Wait()
		if saveCalls != 1 || errSeen == nil || ctrl.Status(rx.Untracked()) != rx.AutoSaveError {
			t.Fatalf("after failed save: calls=%d err=%v status=%v", saveCalls, errSeen, ctrl.Status(rx.Untracked()))
		}

		ctrl.Flush()
		if saveCalls != 2 || ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved || ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("after retry Flush: calls=%d status=%v dirty=%v", saveCalls, ctrl.Status(rx.Untracked()), ctrl.IsDirty(rx.Untracked()))
		}

		// No-owner AutoSave uses explicit SaveNow without reactive watcher.
		noOwnerCalls := 0
		noOwner := rx.AutoSave(nil, func(*rx.Track) string { return "snap" }, -1, func(context.Context, string) error {
			noOwnerCalls++
			return nil
		})
		noOwner.SaveNow()
		if noOwnerCalls != 1 {
			t.Fatalf("no-owner SaveNow calls = %d, want 1", noOwnerCalls)
		}
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverAfterEveryAndMicrotaskEdges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())

		// After with nil fn, disposed owner, canceled ctx, and normal cancel.
		rx.After(ctx, time.Millisecond, nil)()
		cancelAfter := rx.After(ctx, 50*time.Millisecond, func() { t.Fatal("cancelled After ran") })
		cancelAfter()

		var afterRan atomic.Int64
		rx.After(ctx, -1, func() { afterRan.Add(1) })
		synctest.Wait()
		if afterRan.Load() != 1 {
			t.Fatalf("After(-1) ran = %d, want 1", afterRan.Load())
		}

		// Every with nil fn, interval <= 0, and cancel.
		rx.Every(ctx, time.Millisecond, nil)()
		rx.Every(ctx, 0, func() { t.Fatal("Every(0) ran") })()
		var ticks atomic.Int64
		stopEvery := rx.Every(ctx, 20*time.Millisecond, func() { ticks.Add(1) })
		time.Sleep(45 * time.Millisecond)
		synctest.Wait()
		stopEvery()
		if ticks.Load() < 2 {
			t.Fatalf("Every ticks = %d, want >= 2", ticks.Load())
		}

		// Microtask scheduling & FlushMicrotasks with disposal.
		var order []int
		child := root.NewChild()
		childCtx := rx.WithOwner(ctx, child)
		rx.ScheduleMicrotask(ctx, func() { order = append(order, 1) })
		rx.ScheduleMicrotask(childCtx, func() { order = append(order, 2) })
		child.Dispose()
		rx.FlushMicrotasks(ctx)
		if len(order) != 1 || order[0] != 1 {
			t.Fatalf("microtask order after child dispose = %v, want [1]", order)
		}

		// Dead owner skips After and Every.
		deadCtx, deadOwner := rx.NewRootContext(context.Background())
		deadOwner.Dispose()
		rx.After(deadCtx, time.Millisecond, func() { t.Fatal("dead After ran") })()
		rx.Every(deadCtx, time.Millisecond, func() { t.Fatal("dead Every ran") })()

		root.Dispose()
		assertNoGoroutineLeaks(t)
	})
}

func TestCoverReconcileGeneralDupKeyCompReuseAndContextGuards(t *testing.T) {
	t.Run("reconcile_general_path_dup_key_restores_list", func(t *testing.T) {
		type item struct {
			id  int
			val string
		}
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		keyFn := func(x item) int { return x.id }
		eqFn := func(a, b item) bool { return a == b }
		list := rx.NewKeyedList([]item{{id: 1, val: "a"}, {id: 2, val: "b"}}, keyFn)

		// Different length + duplicate key hits the general path dup-key rollback.
		code, ok, raw := coverRecoverErrCode(func() {
			rx.ReconcileEqual(ctx, list, []item{{id: 1, val: "a"}, {id: 3, val: "c"}, {id: 3, val: "dup"}}, eqFn)
		})
		if isProductionBuild {
			// Production dedupes and applies the reconcile: keys {1, 3} remain.
			if ok || raw != nil {
				t.Fatalf("general dup key panic = (%v, %v, %v) in production build, want no panic", raw, ok, code)
			}
			if got := list.PeekLen(); got != 2 {
				t.Fatalf("list len after production dedupe = %d, want 2", got)
			}
			return
		}
		if !ok || code != errcode.RXDupKey {
			t.Fatalf("general dup key panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXDupKey)
		}
		// Existing keys and indices must remain intact after rollback.
		if got, ok := list.Peek(2); !ok || got.val != "b" {
			t.Fatalf("key 2 after rollback = (%+v, %v), want ({2 b}, true)", got, ok)
		}
		if got := list.IndexOf(rx.Untracked(), 2); got != 1 {
			t.Fatalf("IndexOf(2) after rollback = %d, want 1", got)
		}
	})

	t.Run("comp_node_freelist_reuse", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		sig := rx.New(1)
		for i := 0; i < 4; i++ {
			child := root.NewChild()
			childCtx := rx.WithOwner(ctx, child)
			runs := 0
			rx.WatchSync(childCtx, func(tr *rx.Track) {
				_ = sig.Get(tr)
				runs++
			})
			if runs != 1 {
				t.Fatalf("iter %d initial runs = %d, want 1", i, runs)
			}
			child.Dispose()
			sig.Set(i + 2)
			if runs != 1 {
				t.Fatalf("iter %d disposed watcher ran: runs = %d, want 1", i, runs)
			}
		}
	})

	t.Run("optimistic_nil_and_double_rollback", func(t *testing.T) {
		var nilOpt *rx.OptimisticValue[int, int]
		if got := nilOpt.Get(rx.Untracked()); got != 0 {
			t.Fatalf("nilOpt.Get = %d, want 0", got)
		}
		if got := nilOpt.Peek(); got != 0 {
			t.Fatalf("nilOpt.Peek = %d, want 0", got)
		}

		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		base := rx.New(10)
		opt := rx.Optimistic(ctx, base.Get, func(cur, delta int) int { return cur + delta })
		commit, rollback := opt.Add(5)
		if got, want := opt.Peek(), 15; got != want {
			t.Fatalf("optimistic Peek = %d, want %d", got, want)
		}
		rollback()
		commit() // idempotent after rollback hits idx < 0
		if got, want := opt.Peek(), 10; got != want {
			t.Fatalf("after rollback+commit Peek = %d, want %d", got, want)
		}
	})

	t.Run("command_history_without_owner", func(t *testing.T) {
		hist := rx.NewCommandHistory(context.Background())
		n := 0
		hist.Group("no-owner", func() {
			hist.Execute(rx.Command{
				Label: "inc",
				Do:    func() { n++ },
				Undo:  func() { n-- },
			})
		})
		if n != 1 || !hist.Undo() || n != 0 || !hist.Redo() || n != 1 {
			t.Fatalf("no-owner command history state: n=%d undoLen=%d", n, hist.UndoLen())
		}
	})

	t.Run("timer_and_throttler_canceled_ctx_guards", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx1, cancel1 := context.WithCancel(context.Background())
			deb := rx.NewDebouncer(ctx1, 50*time.Millisecond, func() { t.Fatal("canceled debouncer ran") })
			deb.Trigger()
			cancel1()
			// Hit synchronous ctx.Err() guard before AfterFunc runs.
			if deb.Flush() {
				t.Fatal("Flush on canceled debouncer returned true")
			}
			deb.Trigger()

			ctx2, cancel2 := context.WithCancel(context.Background())
			var thCalls atomic.Int64
			th := rx.NewThrottler(ctx2, 50*time.Millisecond, func() { thCalls.Add(1) })
			th.Trigger()
			cancel2()
			th.Trigger()
			synctest.Wait()
			if thCalls.Load() != 1 {
				t.Fatalf("throttler calls after cancel = %d, want 1", thCalls.Load())
			}

			// ActionDrop returns error and ignores disposed submit.
			actCtx, actOwner := rx.NewRootContext(context.Background())
			wantErr := errors.New("drop err")
			act := rx.NewAction(actCtx, func(context.Context, int) (int, error) {
				return 0, wantErr
			})
			act.Submit(1)
			synctest.Wait()
			if !errors.Is(act.Err(rx.Untracked()), wantErr) {
				t.Fatalf("ActionDrop Err = %v, want %v", act.Err(rx.Untracked()), wantErr)
			}
			actOwner.Dispose()
			act.Submit(2)
			synctest.Wait()
			assertNoGoroutineLeaks(t)
		})
	})

	t.Run("deferred_equal_persist_bag_and_after_commit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// DeferredEqual guards: nil src, ownerless ctx, disposed owner, custom eq skip.
			if got := rx.DeferredEqual[int](context.Background(), nil, nil)(rx.Untracked()); got != 0 {
				t.Fatalf("DeferredEqual(nil src) = %d, want 0", got)
			}
			src := rx.New(5)
			if got := rx.DeferredEqual(context.Background(), src.Get, nil)(rx.Untracked()); got != 5 {
				t.Fatalf("DeferredEqual(no owner) = %d, want 5", got)
			}
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			eqRuns := 0
			def := rx.DeferredEqual(ctx, src.Get, func(a, b int) bool {
				return (a % 2) == (b % 2)
			})
			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = def(tr)
				eqRuns++
			})
			// Same parity (5 -> 7) is suppressed by eq without scheduling.
			src.Set(7)
			synctest.Wait()
			if eqRuns != 1 || def(rx.Untracked()) != 5 {
				t.Fatalf("DeferredEqual eq skip: runs=%d val=%d, want (1, 5)", eqRuns, def(rx.Untracked()))
			}
			// Different parity (7 -> 8) commits on next async tick.
			src.Set(8)
			synctest.Wait()
			if def(rx.Untracked()) != 8 {
				t.Fatalf("DeferredEqual committed = %d, want 8", def(rx.Untracked()))
			}

			// PersistBag nil/empty/WithPersistBag(nil, ...) and round-trip EncodeWire/DecodeWire.
			var nilBag *rx.PersistBag
			if nilBag.Entries() != nil || nilBag.EncodeWire() != "{}" {
				t.Fatal("nil PersistBag returned non-empty Entries/EncodeWire")
			}
			if err := nilBag.DecodeWire("{}"); err == nil {
				t.Fatal("nil PersistBag.DecodeWire returned nil error")
			}
			bag := rx.NewPersistBag()
			if bag.Entries() != nil || bag.EncodeWire() != "{}" {
				t.Fatal("empty PersistBag returned non-empty Entries/EncodeWire")
			}
			pCtx := rx.WithPersistBag(nil, bag)
			if gotBag, ok := rx.PersistBagFromContext(pCtx); !ok || gotBag != bag {
				t.Fatal("PersistBagFromContext failed after WithPersistBag(nil, bag)")
			}
			bag.SetRaw("k", "</script>&\u2028")
			wire := bag.EncodeWire()
			dst := rx.NewPersistBag()
			if err := dst.DecodeWire(wire); err != nil {
				t.Fatalf("DecodeWire failed: %v", err)
			}
			if entries := dst.Entries(); entries["k"] != "</script>&\u2028" {
				t.Fatalf("PersistBag round-trip = %q, want original payload", entries["k"])
			}

			// AfterCommit nil fn and disposed owner are safe no-ops.
			rx.AfterCommit(ctx, nil)
			deadCtx, deadOwner := rx.NewRootContext(context.Background())
			deadOwner.Dispose()
			rx.AfterCommit(deadCtx, func() { t.Fatal("disposed AfterCommit ran") })
			synctest.Wait()
			assertNoGoroutineLeaks(t)
		})
	})
}
