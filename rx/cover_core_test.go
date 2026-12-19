//go:build !js || !wasm

package rx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func coverRecoverErrCode(fn func()) (code errcode.Code, ok bool, raw any) {
	defer func() {
		raw = recover()
		if err, isErr := raw.(error); isErr {
			code, ok = errcode.CodeOf(err)
		}
	}()
	fn()
	return "", false, nil
}

func TestCoverNilAndStaleTrackReads(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	sig := rx.New(10)
	memo := rx.NewMemo(ctx, func(tr *rx.Track) int {
		return sig.Get(tr) * 2
	})
	list := rx.NewKeyedList([]int{1, 2}, func(v int) int { return v })
	hist := rx.NewCommandHistory(ctx)

	var staleTrack *rx.Track
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if staleTrack == nil {
			staleTrack = tr
		}
		_ = sig.Get(tr)
	})
	// Re-run watcher to advance compNode.gen and invalidate staleTrack.
	sig.Set(20)

	cases := []struct {
		name      string
		track     *rx.Track
		wantPanic bool
	}{
		{name: "nil_track", track: nil, wantPanic: true},
		{name: "untracked_track", track: rx.Untracked(), wantPanic: false},
		{name: "stale_track", track: staleTrack, wantPanic: true},
	}

	assertRead := func(t *testing.T, wantPanic bool, label string, fn func()) {
		t.Helper()
		code, ok, raw := coverRecoverErrCode(fn)
		// Production builds compile the stale-track guard out: the read must
		// complete (the value checks in fn still run) without panicking.
		if wantPanic && !isProductionBuild {
			if !ok || code != errcode.RXStaleTrack {
				t.Fatalf("%s panic = (%v, %v, %v), want code %s", label, raw, ok, code, errcode.RXStaleTrack)
			}
			return
		}
		if raw != nil {
			t.Fatalf("%s unexpectedly panicked: %v", label, raw)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertRead(t, tc.wantPanic, "sig.Get", func() {
				if got, want := sig.Get(tc.track), 20; got != want {
					t.Fatalf("sig.Get = %d, want %d", got, want)
				}
			})
			assertRead(t, tc.wantPanic, "memo.Get", func() {
				if got, want := memo.Get(tc.track), 40; got != want {
					t.Fatalf("memo.Get = %d, want %d", got, want)
				}
			})
			assertRead(t, tc.wantPanic, "list.All", func() {
				if got := list.All(tc.track); len(got) != 2 || got[0] != 1 || got[1] != 2 {
					t.Fatalf("list.All = %v, want [1 2]", got)
				}
			})
			assertRead(t, tc.wantPanic, "list.At", func() {
				if got, ok := list.At(tc.track, 1); !ok || got != 2 {
					t.Fatalf("list.At(1) = (%d, %v), want (2, true)", got, ok)
				}
			})
			assertRead(t, tc.wantPanic, "list.IndexOf", func() {
				if got := list.IndexOf(tc.track, 2); got != 1 {
					t.Fatalf("list.IndexOf(2) = %d, want 1", got)
				}
			})
			assertRead(t, tc.wantPanic, "hist.HasUndo", func() {
				if got := hist.HasUndo(tc.track); got {
					t.Fatalf("hist.HasUndo = %v, want false", got)
				}
			})
			assertRead(t, tc.wantPanic, "hist.HasRedo", func() {
				if got := hist.HasRedo(tc.track); got {
					t.Fatalf("hist.HasRedo = %v, want false", got)
				}
			})
		})
	}

	// Ensure attempted reads via stale/nil tracks did not leave spurious subscriptions.
	watchRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchRuns++
		if watchRuns == 1 {
			_, _, _ = coverRecoverErrCode(func() { _ = list.All(staleTrack) })
			_, _, _ = coverRecoverErrCode(func() { _ = hist.HasUndo(staleTrack) })
		}
	})
	list.Append(3)
	hist.Record(rx.Command{Label: "x"})
	if got, want := watchRuns, 1; got != want {
		t.Fatalf("stale track unexpectedly subscribed: runs = %d, want %d", got, want)
	}
}

func TestCoverDiamondDependenciesAndDynamicBranching(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	base := rx.New(1)
	useRight := rx.New(true)
	left := rx.NewMemo(ctx, func(tr *rx.Track) int { return base.Get(tr) + 1 })
	right := rx.NewMemo(ctx, func(tr *rx.Track) int { return base.Get(tr) * 10 })
	diamond := rx.NewMemo(ctx, func(tr *rx.Track) int {
		if useRight.Get(tr) {
			return left.Get(tr) + right.Get(tr)
		}
		return left.Get(tr)
	})

	var observed []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, diamond.Get(tr))
	})

	// Update base: diamond must recompute once without glitch (2+10=12 -> 3+20=23).
	base.Set(2)
	base.Set(3)
	if len(observed) != 3 || observed[0] != 12 || observed[1] != 23 || observed[2] != 34 {
		t.Fatalf("diamond observed = %v, want [12 23 34]", observed)
	}

	// Switch branch to drop dependency on right; right updates shouldn't trigger observer.
	useRight.Set(false)
	wantAfterSwitch := []int{12, 23, 34, 4}
	if len(observed) != len(wantAfterSwitch) || observed[3] != 4 {
		t.Fatalf("after branch switch observed = %v, want %v", observed, wantAfterSwitch)
	}

	// Batch changes base so both left and right change, diamond updates once cleanly.
	rx.Batch(ctx, func() {
		base.Set(5)
		base.Set(10)
	})
	if got, want := observed[len(observed)-1], 11; got != want {
		t.Fatalf("after batch observed last = %d, want %d (all=%v)", got, want, observed)
	}
	if got, want := len(observed), 5; got != want {
		t.Fatalf("expected single recompute after batch: len(observed) = %d, want %d", got, want)
	}
}

func TestCoverZombieChildDisposalAndBatchDisposal(t *testing.T) {
	t.Run("parent_disposes_child_before_notification", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		show := rx.New(true)
		item := rx.New("alive")
		var childOwner *rx.Owner
		childCalls := 0
		childCleanups := 0

		rx.WatchSync(ctx, func(tr *rx.Track) {
			visible := show.Get(tr)
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
			if visible {
				childOwner = root.NewChild()
				childCtx := rx.WithOwner(ctx, childOwner)
				rx.OnCleanup(childCtx, func() { childCleanups++ })
				rx.WatchSync(childCtx, func(ctr *rx.Track) {
					v := item.Get(ctr)
					if v == "" {
						t.Errorf("zombie child executed with empty item")
					}
					childCalls++
				})
			}
		})

		if got, want := childCalls, 1; got != want {
			t.Fatalf("initial childCalls = %d, want %d", got, want)
		}

		// Simultaneously hide and clear item in a batch: parent (lower depth)
		// must dispose child before child runs against cleared item.
		rx.Batch(ctx, func() {
			item.Set("")
			show.Set(false)
		})

		if got, want := childCalls, 1; got != want {
			t.Fatalf("zombie child re-ran during teardown: childCalls = %d, want %d", got, want)
		}
		if got, want := childCleanups, 1; got != want {
			t.Fatalf("childCleanups = %d, want %d", got, want)
		}
	})

	t.Run("dispose_child_during_batch_suppresses_queued_watch", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		sig := rx.New(0)
		child := root.NewChild()
		childCtx := rx.WithOwner(ctx, child)
		runs := 0
		rx.WatchSync(childCtx, func(tr *rx.Track) {
			_ = sig.Get(tr)
			runs++
		})
		if got, want := runs, 1; got != want {
			t.Fatalf("initial runs = %d, want %d", got, want)
		}

		rx.Batch(ctx, func() {
			sig.Set(1)
			child.Dispose()
			sig.Set(2)
		})
		if got, want := runs, 1; got != want {
			t.Fatalf("disposed child ran after batch: runs = %d, want %d", got, want)
		}
		if !child.Disposed() {
			t.Fatalf("child.Disposed() = false, want true")
		}
	})
}

func TestCoverKeyedListDuplicateKeysAndEdgeOps(t *testing.T) {
	type row struct {
		id  int
		val string
	}
	keyFn := func(r row) int { return r.id }

	t.Run("duplicate_keys_panic_with_RXDupKey", func(t *testing.T) {
		cases := []struct {
			name string
			op   func(l *rx.KeyedList[int, row])
		}{
			{
				name: "append_existing_key",
				op: func(l *rx.KeyedList[int, row]) {
					l.Append(row{id: 1, val: "dup"})
				},
			},
			{
				name: "append_duplicate_within_batch",
				op: func(l *rx.KeyedList[int, row]) {
					l.Append(row{id: 3, val: "a"}, row{id: 3, val: "b"})
				},
			},
			{
				name: "prepend_existing_key",
				op: func(l *rx.KeyedList[int, row]) {
					l.Prepend(row{id: 2, val: "dup"})
				},
			},
			{
				name: "insert_at_existing_key",
				op: func(l *rx.KeyedList[int, row]) {
					l.InsertAt(0, row{id: 1, val: "dup"})
				},
			},
			{
				name: "set_all_duplicate_key",
				op: func(l *rx.KeyedList[int, row]) {
					l.SetAll([]row{{id: 5, val: "a"}, {id: 5, val: "b"}})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				list := rx.NewKeyedList([]row{{id: 1, val: "one"}, {id: 2, val: "two"}}, keyFn)
				code, ok, raw := coverRecoverErrCode(func() {
					tc.op(list)
				})
				if isProductionBuild {
					// Production dedupes instead of panicking (spec.md: duplicate keys dedupe in prod).
					if ok || raw != nil {
						t.Fatalf("panic = (%v, %v, %v) in production build, want no panic", raw, ok, code)
					}
					return
				}
				if !ok || code != errcode.RXDupKey {
					t.Fatalf("panic = (%v, %v, %v), want code %s", raw, ok, code, errcode.RXDupKey)
				}
			})
		}
	})

	t.Run("bounds_missing_and_devkey_helpers", func(t *testing.T) {
		list := rx.NewKeyedList([]row{{id: 1, val: "a"}, {id: 2, val: "b"}}, keyFn)
		list.DevKey("cover-list")
		list.Append() // empty no-op

		if got, ok := list.PeekAt(-1); ok || got != (row{}) {
			t.Fatalf("PeekAt(-1) = (%v, %v), want (zero, false)", got, ok)
		}
		if got, ok := list.PeekAt(2); ok || got != (row{}) {
			t.Fatalf("PeekAt(2) = (%v, %v), want (zero, false)", got, ok)
		}
		if got, ok := list.PeekAt(1); !ok || got.val != "b" {
			t.Fatalf("PeekAt(1) = (%v, %v), want ({2 b}, true)", got, ok)
		}
		if got, ok := list.At(rx.Untracked(), -1); ok || got != (row{}) {
			t.Fatalf("At(-1) = (%v, %v), want (zero, false)", got, ok)
		}
		if got := list.IndexOf(rx.Untracked(), 999); got != -1 {
			t.Fatalf("IndexOf(999) = %d, want -1", got)
		}
		if v, idx, ok := list.RowRead(999); ok || v != nil || idx != nil {
			t.Fatalf("RowRead(999) = (%v, %v, %v), want (nil, nil, false)", v, idx, ok)
		}
		v, idx, ok := list.RowRead(1)
		if !ok || v.Peek().val != "a" || idx.Peek() != 0 {
			t.Fatalf("RowRead(1) = (%v, %v, %v), want ({1 a}, 0, true)", v.Peek(), idx.Peek(), ok)
		}
	})

	t.Run("reconcile_equal_edge_cases", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		if got := rx.ReconcileEqual[int, row](ctx, nil, []row{{id: 1}}, nil); got != (rx.ReconcileStats{}) {
			t.Fatalf("ReconcileEqual(nil list) = %+v, want zero", got)
		}

		list := rx.NewKeyedList([]row{{id: 1, val: "a"}, {id: 2, val: "b"}, {id: 3, val: "c"}}, keyFn)
		var r1Updates int
		v1, _, _ := list.RowRead(1)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = v1.Get(tr)
			r1Updates++
		})

		// Prefix shrink with nil eq (uses default inequality): updates remaining rows and removes tail.
		stats := rx.ReconcileEqual(ctx, list, []row{{id: 1, val: "a2"}, {id: 2, val: "b2"}}, nil)
		if stats.Updated != 2 || stats.Removed != 1 {
			t.Fatalf("prefix shrink stats = %+v, want Updated=2 Removed=1", stats)
		}
		if r1Updates != 2 {
			t.Fatalf("r1Updates = %d, want 2", r1Updates)
		}

		// Empty target clears all rows.
		emptyStats := rx.ReconcileEqual(ctx, list, nil, func(a, b row) bool { return a == b })
		if emptyStats.Removed != 2 || list.PeekLen() != 0 {
			t.Fatalf("empty reconcile = (%+v, len=%d), want Removed=2 len=0", emptyStats, list.PeekLen())
		}
		// Empty to empty is a no-op.
		noopStats := rx.ReconcileEqual(ctx, list, nil, func(a, b row) bool { return a == b })
		if noopStats != (rx.ReconcileStats{}) {
			t.Fatalf("empty->empty reconcile = %+v, want zero", noopStats)
		}
	})
}

func TestCoverCommandHistoryLimitsGroupAndEviction(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	var nilHist *rx.CommandHistory
	nilHist.Execute(rx.Command{Do: func() { t.Fatal("nil execute ran") }})
	nilHist.Record(rx.Command{})
	nilHist.Group("x", func() {})
	if nilHist.Undo() || nilHist.Redo() {
		t.Fatal("nil history Undo/Redo returned true, want false")
	}
	if nilHist.HasUndo(rx.Untracked()) || nilHist.HasRedo(rx.Untracked()) || nilHist.CanUndo()(rx.Untracked()) || nilHist.CanRedo()(rx.Untracked()) {
		t.Fatal("nil history CanUndo/CanRedo/HasUndo/HasRedo returned true, want false")
	}
	if nilHist.UndoLen() != 0 || nilHist.RedoLen() != 0 {
		t.Fatalf("nil history lens = (%d, %d), want (0, 0)", nilHist.UndoLen(), nilHist.RedoLen())
	}

	hist := rx.NewCommandHistory(ctx, rx.WithMaxHistory(2))
	if got, want := hist.MaxHistory(), 2; got != want {
		t.Fatalf("MaxHistory() = %d, want %d", got, want)
	}

	// Empty Group pushes nothing.
	hist.Group("empty", func() {})
	if hist.UndoLen() != 0 || hist.HasUndo(rx.Untracked()) {
		t.Fatalf("empty Group pushed entry: UndoLen=%d HasUndo=%v", hist.UndoLen(), hist.HasUndo(rx.Untracked()))
	}

	var log []string
	hist.Group("composite", func() {
		hist.Execute(rx.Command{
			Label: "a",
			Do:    func() { log = append(log, "+a") },
			Undo:  func() { log = append(log, "-a") },
		})
		// Nested group merges into outer composite.
		hist.Group("inner", func() {
			hist.Execute(rx.Command{
				Label: "b",
				Do:    func() { log = append(log, "+b") },
				Undo:  func() { log = append(log, "-b") },
			})
		})
	})

	hist.Execute(rx.Command{Label: "c", Do: func() { log = append(log, "+c") }, Undo: func() { log = append(log, "-c") }})
	// Exceed maxHistory=2 -> evicts "composite".
	hist.Execute(rx.Command{Label: "d", Do: func() { log = append(log, "+d") }, Undo: func() { log = append(log, "-d") }})
	if got, want := hist.DroppedCount(), 1; got != want {
		t.Fatalf("DroppedCount() = %d, want %d", got, want)
	}
	if got, want := hist.UndoLen(), 2; got != want {
		t.Fatalf("UndoLen() = %d, want %d", got, want)
	}
	if !hist.HasUndo(rx.Untracked()) || hist.HasRedo(rx.Untracked()) {
		t.Fatalf("HasUndo=%v HasRedo=%v, want true/false", hist.HasUndo(rx.Untracked()), hist.HasRedo(rx.Untracked()))
	}

	if !hist.Undo() || !hist.HasRedo(rx.Untracked()) || hist.RedoLen() != 1 {
		t.Fatalf("after Undo: HasRedo=%v RedoLen=%d, want true/1", hist.HasRedo(rx.Untracked()), hist.RedoLen())
	}
	if !hist.Redo() || hist.HasRedo(rx.Untracked()) {
		t.Fatalf("after Redo: HasRedo=%v, want false", hist.HasRedo(rx.Untracked()))
	}

	// Panic inside Group must reset batchDepth so subsequent commands work.
	func() {
		defer func() { _ = recover() }()
		hist.Group("boom", func() {
			hist.Record(rx.Command{Label: "discarded"})
			panic(errors.New("group panic"))
		})
	}()
	hist.Execute(rx.Command{Label: "after-panic", Do: func() { log = append(log, "+p") }})
	if got, want := hist.LastLabel(), "after-panic"; got != want {
		t.Fatalf("LastLabel() after panic recovery = %q, want %q", got, want)
	}
}

func TestCoverDIAndOwnerContextMethods(t *testing.T) {
	key := rx.NewKey[string]()
	if v, ok := rx.Use(nil, key); ok || v != "" {
		t.Fatalf("Use(nil) = (%q, %v), want (\"\", false)", v, ok)
	}
	code, ok, raw := coverRecoverErrCode(func() {
		_ = rx.MustUse(context.Background(), key)
	})
	if !ok || code != errcode.RXNoOwner {
		t.Fatalf("MustUse missing key panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXNoOwner)
	}

	base := rx.Provide(nil, key, "ok")
	if v, ok := rx.Use(base, key); !ok || v != "ok" {
		t.Fatalf("Use(provided) = (%q, %v), want (\"ok\", true)", v, ok)
	}

	deadline := time.Now().Add(time.Minute)
	pctx, pcancel := context.WithDeadline(base, deadline)
	defer pcancel()
	octx, owner := rx.NewRootContext(pctx)
	if got, ok := octx.Deadline(); !ok || !got.Equal(deadline) {
		t.Fatalf("ownerContext.Deadline() = (%v, %v), want (%v, true)", got, ok, deadline)
	}
	if v, ok := rx.Use(octx, key); !ok || v != "ok" {
		t.Fatalf("ownerContext.Value = (%q, %v), want (\"ok\", true)", v, ok)
	}
	if got := octx.Err(); got != nil {
		t.Fatalf("active ownerContext.Err() = %v, want nil", got)
	}
	owner.Dispose()
	if !errors.Is(octx.Err(), context.Canceled) {
		t.Fatalf("disposed ownerContext.Err() = %v, want context.Canceled", octx.Err())
	}

	// WithOwner(ctx, nil) preserves ctx; OnCleanup(nil) is a no-op; WatchSync(nil) is a no-op.
	if got := rx.WithOwner(base, nil); got != base {
		t.Fatalf("WithOwner(ctx, nil) changed context")
	}
	rx.OnCleanup(context.Background(), nil)
	rx.WatchSync(context.Background(), nil)

	code, ok, raw = coverRecoverErrCode(func() {
		rx.OnCleanup(context.Background(), func() {})
	})
	if !ok || code != errcode.RXNoOwner {
		t.Fatalf("OnCleanup without owner panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXNoOwner)
	}
	code, ok, raw = coverRecoverErrCode(func() {
		rx.WatchSync(context.Background(), func(*rx.Track) {})
	})
	if !ok || code != errcode.RXNoOwner {
		t.Fatalf("WatchSync without owner panic = (%v, %v, %v), want %s", raw, ok, code, errcode.RXNoOwner)
	}
}
