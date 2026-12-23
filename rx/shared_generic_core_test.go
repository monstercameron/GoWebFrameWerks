package rx_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSharedCoreMemoEdges(t *testing.T) {
	t.Parallel()

	t.Run("untracked self-cycle matches inMemoEvalStack", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		var m *rx.Memo[int]
		m = rx.NewMemo(ctx, func(_ *rx.Track) int {
			// Untracked read inside evaluation has caller == nil and relies on
			// inMemoEvalStack() matching the non-generic evaluateMemo frame.
			return m.Peek() + 1
		})
		assertErrCode(t, func() {
			_ = m.Peek()
		}, errcode.RXCycle)
	})

	t.Run("tracked self-cycle panics RXCycle", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		var m *rx.Memo[int]
		m = rx.NewMemo(ctx, func(tr *rx.Track) int {
			return m.Get(tr) + 1
		})
		assertErrCode(t, func() {
			_ = m.Peek()
		}, errcode.RXCycle)
	})

	t.Run("write inside Memo panics RXMemoWrite", func(t *testing.T) {
		t.Parallel()
		if isProductionBuild {
			t.Skip("memo-write guard is a no-op under -tags production")
		}
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		s := rx.New(0)
		m := rx.NewMemo(ctx, func(_ *rx.Track) int {
			s.Set(1)
			return 1
		})
		assertErrCode(t, func() {
			_ = m.Peek()
		}, errcode.RXMemoWrite)
	})

	t.Run("panic in Memo leaves runtime unlocked and retries on next read", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		src := rx.New(1)
		boom := true
		m := rx.NewMemo(ctx, func(tr *rx.Track) int {
			v := src.Get(tr)
			if boom {
				panic("memo boom")
			}
			return v * 3
		})

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = m.Peek()
		}()
		if recovered != "memo boom" {
			t.Fatalf("got recovered=%v, want %q", recovered, "memo boom")
		}

		boom = false
		if got := m.Peek(); got != 3 {
			t.Fatalf("after recovery: got %d, want 3", got)
		}
		src.Set(4)
		if got := m.Peek(); got != 12 {
			t.Fatalf("after source update: got %d, want 12", got)
		}
	})

	t.Run("cross-runtime Memo read and panic leave both runtimes usable", func(t *testing.T) {
		t.Parallel()
		ctxA, rootA := rx.NewRootContext(context.Background())
		t.Cleanup(rootA.Dispose)
		ctxB, rootB := rx.NewRootContext(context.Background())
		t.Cleanup(rootB.Dispose)

		srcA := rx.New(2)
		shouldPanic := true
		memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
			v := srcA.Get(tr)
			if shouldPanic {
				panic("cross-rt boom")
			}
			return v * 10
		})

		var gotB int
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			rx.WatchSync(ctxB, func(tr *rx.Track) {
				gotB = memoA.Get(tr)
			})
		}()
		if recovered != "cross-rt boom" {
			t.Fatalf("got recovered=%v, want %q", recovered, "cross-rt boom")
		}

		shouldPanic = false
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			gotB = memoA.Get(tr)
		})
		if gotB != 20 {
			t.Fatalf("got gotB=%d, want 20", gotB)
		}
		srcA.Set(5)
		if gotB != 50 {
			t.Fatalf("after srcA.Set(5): got gotB=%d, want 50", gotB)
		}
	})

	t.Run("unbound Owner Memo tracks deps detects cycle recovers panic and disposes", func(t *testing.T) {
		t.Parallel()
		owner := &rx.Owner{}
		t.Cleanup(owner.Dispose)
		ctx := rx.WithOwner(context.Background(), owner)

		src := rx.New(3)
		fail := true
		m := rx.NewMemo(ctx, func(tr *rx.Track) int {
			v := src.Get(tr)
			if fail {
				panic("unbound boom")
			}
			return v + 1
		})

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = m.Peek()
		}()
		if recovered != "unbound boom" {
			t.Fatalf("got recovered=%v, want %q", recovered, "unbound boom")
		}
		fail = false
		if got := m.Peek(); got != 4 {
			t.Fatalf("got %d, want 4", got)
		}
		src.Set(9)
		if got := m.Peek(); got != 10 {
			t.Fatalf("after src.Set(9): got %d, want 10", got)
		}

		// Untracked self-cycle on unbound owner.
		var cyc *rx.Memo[int]
		cyc = rx.NewMemo(ctx, func(_ *rx.Track) int {
			return cyc.Peek() + 1
		})
		assertErrCode(t, func() {
			_ = cyc.Peek()
		}, errcode.RXCycle)

		owner.Dispose()
		src.Set(100)
		if got := m.Peek(); got != 10 {
			t.Fatalf("after dispose: got %d, want cached 10", got)
		}
	})

	t.Run("zero-value Memo returns zero safely", func(t *testing.T) {
		t.Parallel()
		var zero rx.Memo[string]
		if got := zero.Get(rx.Untracked()); got != "" {
			t.Fatalf("got %q, want empty string", got)
		}
	})
}

func TestSharedCoreFieldEqualPanicAndScopeEdges(t *testing.T) {
	t.Parallel()

	type rec struct {
		A int
		B string
	}
	lensA := rx.NewLens(
		func(r rec) int { return r.A },
		func(r *rec, v int) { r.A = v },
	)

	t.Run("panicking setter or eq leaves store unlocked without notifying", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		s := rx.NewStore(rec{A: 1, B: "ok"})
		boomSet := true
		panicLens := rx.NewLens(
			func(r rec) int { return r.A },
			func(r *rec, v int) {
				if boomSet {
					panic("setter boom")
				}
				r.A = v
			},
		)
		f := rx.FieldEqual(s, panicLens, func(a, b int) bool { return a == b })
		runs := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = f.Get(tr)
			runs++
		})

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			f.Set(2)
		}()
		if recovered != "setter boom" {
			t.Fatalf("Field.Set panic: got %v, want %q", recovered, "setter boom")
		}
		if runs != 1 {
			t.Fatalf("panicking Field.Set notified watchers: got runs=%d, want 1", runs)
		}

		recovered = nil
		func() {
			defer func() { recovered = recover() }()
			f.Update(func(v int) int { return v + 5 })
		}()
		if recovered != "setter boom" {
			t.Fatalf("Field.Update panic: got %v, want %q", recovered, "setter boom")
		}
		if runs != 1 {
			t.Fatalf("panicking Field.Update notified watchers: got runs=%d, want 1", runs)
		}

		boomSet = false
		f.Set(9)
		if got := s.Peek().A; got != 9 {
			t.Fatalf("store unusable after setter panic: got A=%d, want 9", got)
		}
		if runs != 2 {
			t.Fatalf("after recovery Set: got runs=%d, want 2", runs)
		}
	})

	t.Run("dead FieldEqualScoped with panicking lens leaves store unlocked", func(t *testing.T) {
		t.Parallel()
		s := rx.NewStore(rec{A: 7, B: "x"})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		boomLens := rx.NewLens(
			func(rec) int { panic("dead-scope lens boom") },
			func(*rec, int) {},
		)
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = rx.FieldEqualScoped(ctx, s, boomLens, nil)
		}()
		if recovered != "dead-scope lens boom" {
			t.Fatalf("got recovered=%v, want %q", recovered, "dead-scope lens boom")
		}

		f := rx.Field(s, lensA)
		f.Set(11)
		if got := s.Peek().A; got != 11 {
			t.Fatalf("store unusable after dead-scope lens panic: got A=%d, want 11", got)
		}
	})
}

func TestSharedCoreKeyedListSetAllEdges(t *testing.T) {
	t.Parallel()

	type row struct {
		K string
		V int
	}
	keyFn := func(r row) string { return r.K }

	t.Run("string keys across empty prefix perm general and clear", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		list := rx.NewKeyedList([]row(nil), keyFn)

		// Empty -> empty is a no-op.
		o0 := list.OrderVersion(rx.Untracked())
		c0 := list.ContentVersion(rx.Untracked())
		list.SetAll(nil)
		if list.OrderVersion(rx.Untracked()) != o0 || list.ContentVersion(rx.Untracked()) != c0 {
			t.Fatalf("empty->empty SetAll bumped versions")
		}

		// Empty -> populated.
		list.SetAll([]row{{K: "a", V: 1}, {K: "b", V: 2}, {K: "c", V: 3}})
		rowB, idxB, ok := list.RowRead("b")
		if !ok {
			t.Fatal("RowRead(\"b\") returned false")
		}
		var watchedBVal, watchedBIdx int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			watchedBVal = rowB.Get(tr).V
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			watchedBIdx = idxB.Get(tr)
		})

		// Prefix exact match with unchanged values bumps neither order nor content.
		o1 := list.OrderVersion(rx.Untracked())
		c1 := list.ContentVersion(rx.Untracked())
		list.SetAll([]row{{K: "a", V: 1}, {K: "b", V: 2}, {K: "c", V: 3}})
		if list.OrderVersion(rx.Untracked()) != o1 || list.ContentVersion(rx.Untracked()) != c1 {
			t.Fatalf("unchanged prefix SetAll bumped versions")
		}

		// Prefix shrink with value change preserves rowB signal.
		list.SetAll([]row{{K: "a", V: 1}, {K: "b", V: 20}})
		if watchedBVal != 20 || watchedBIdx != 1 || list.PeekLen() != 2 {
			t.Fatalf("after prefix shrink: val=%d idx=%d len=%d, want 20 1 2", watchedBVal, watchedBIdx, list.PeekLen())
		}

		// Permutation updates index signal and preserves rowB.
		list.SetAll([]row{{K: "b", V: 21}, {K: "a", V: 1}})
		if watchedBVal != 21 || watchedBIdx != 0 {
			t.Fatalf("after permutation: val=%d idx=%d, want 21 0", watchedBVal, watchedBIdx)
		}

		// General replace: mix surviving, new, removed, reordered.
		list.SetAll([]row{{K: "d", V: 4}, {K: "b", V: 22}, {K: "e", V: 5}})
		if got := list.Keys(rx.Untracked()); !slices.Equal(got, []string{"d", "b", "e"}) {
			t.Fatalf("after general replace: keys=%v, want [d b e]", got)
		}
		if watchedBVal != 22 || watchedBIdx != 1 {
			t.Fatalf("after general replace: val=%d idx=%d, want 22 1", watchedBVal, watchedBIdx)
		}

		// Clear releases scratch and allows clean subsequent SetAll.
		list.Clear()
		if list.PeekLen() != 0 {
			t.Fatalf("after Clear: len=%d, want 0", list.PeekLen())
		}
		list.SetAll([]row{{K: "z", V: 99}})
		if got := list.Keys(rx.Untracked()); !slices.Equal(got, []string{"z"}) {
			t.Fatalf("after Clear+SetAll: keys=%v, want [z]", got)
		}
	})

	t.Run("dev duplicate keys roll back cleanly across all shapes", func(t *testing.T) {
		t.Parallel()
		if isProductionBuild {
			t.Skip("duplicate key panic applies to dev builds only")
		}

		// 1. Empty list -> dup keys.
		empty := rx.NewKeyedList([]row(nil), keyFn)
		assertErrCode(t, func() {
			empty.SetAll([]row{{K: "a", V: 1}, {K: "a", V: 2}})
		}, errcode.RXDupKey)
		if empty.PeekLen() != 0 {
			t.Fatalf("empty list mutated after dup panic: len=%d", empty.PeekLen())
		}

		// 2. Populated list -> general replace with dup of existing key.
		list := rx.NewKeyedList([]row{{K: "a", V: 1}, {K: "b", V: 2}}, keyFn)
		assertErrCode(t, func() {
			list.SetAll([]row{{K: "b", V: 20}, {K: "c", V: 3}, {K: "b", V: 21}})
		}, errcode.RXDupKey)
		if got := list.Keys(rx.Untracked()); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("list corrupted after existing-dup panic: keys=%v", got)
		}
		if idx := list.IndexOf(rx.Untracked(), "b"); idx != 1 {
			t.Fatalf("byKey/index corrupted after existing-dup panic: IndexOf(b)=%d, want 1", idx)
		}

		// 3. Populated list -> general replace with dup of new key.
		assertErrCode(t, func() {
			list.SetAll([]row{{K: "c", V: 3}, {K: "a", V: 10}, {K: "c", V: 4}})
		}, errcode.RXDupKey)
		if got := list.Keys(rx.Untracked()); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("list corrupted after new-dup panic: keys=%v", got)
		}
		if v, ok := list.Peek("a"); !ok || v.V != 1 {
			t.Fatalf("row a mutated after new-dup panic: (%+v, %v)", v, ok)
		}
	})
}
