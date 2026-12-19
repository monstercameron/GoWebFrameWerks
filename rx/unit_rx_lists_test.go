package rx_test

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type rxListRow struct {
	Key   string
	Val   int
	Extra string
}

func rxListRowKey(r rxListRow) string { return r.Key }

func assertKeyedListInvariants[K comparable, T any](t *testing.T, l *rx.KeyedList[K, T], keyFn func(T) K, wantKeys []K) {
	t.Helper()
	if got := l.PeekLen(); got != len(wantKeys) {
		t.Fatalf("PeekLen() got %d, want %d", got, len(wantKeys))
	}
	gotKeys := l.Keys(rx.Untracked())
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("Keys() got %v, want %v", gotKeys, wantKeys)
	}
	all := l.PeekAll()
	if len(all) != len(wantKeys) {
		t.Fatalf("PeekAll() len got %d, want %d", len(all), len(wantKeys))
	}
	snap := l.RowsSnapshot(rx.Untracked())
	if len(snap) != len(wantKeys) {
		t.Fatalf("RowsSnapshot() len got %d, want %d", len(snap), len(wantKeys))
	}
	for i, k := range wantKeys {
		if gotK := keyFn(all[i]); gotK != k {
			t.Fatalf("PeekAll()[%d] key got %v, want %v", i, gotK, k)
		}
		if idx := l.IndexOf(rx.Untracked(), k); idx != i {
			t.Fatalf("IndexOf(%v) got %d, want %d", k, idx, i)
		}
		itAt, ok := l.PeekAt(i)
		if !ok || keyFn(itAt) != k {
			t.Fatalf("PeekAt(%d) got (%v, %v), want key %v", i, itAt, ok, k)
		}
		itKey, ok := l.PeekKey(k)
		if !ok || keyFn(itKey) != k {
			t.Fatalf("PeekKey(%v) got (%v, %v), want key %v", k, itKey, ok, k)
		}
		itemR, idxR, ok := l.RowRead(k)
		if !ok || itemR == nil || idxR == nil {
			t.Fatalf("RowRead(%v) got (%v, %v, %v), want non-nil readers and true", k, itemR, idxR, ok)
		}
		if gotIdx := idxR.Peek(); gotIdx != i {
			t.Fatalf("RowRead(%v).Index.Peek() got %d, want %d", k, gotIdx, i)
		}
		if snap[i].Key != k || snap[i].Index.Peek() != i || keyFn(snap[i].Item.Peek()) != k {
			t.Fatalf("RowsSnapshot()[%d] got key=%v idx=%d itemKey=%v, want key=%v idx=%d",
				i, snap[i].Key, snap[i].Index.Peek(), keyFn(snap[i].Item.Peek()), k, i)
		}
	}
}

func TestKeyedListBoundariesAndMissingKeys(t *testing.T) {
	t.Parallel()

	t.Run("empty list reads and mutations", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedList(nil, rxListRowKey)
		if got := l.DevKey(""); got != l {
			t.Fatalf("DevKey(\"\") got %p, want %p", got, l)
		}
		if got := l.DevKey("items"); got != l {
			t.Fatalf("DevKey(\"items\") got %p, want %p", got, l)
		}

		assertKeyedListInvariants(t, l, rxListRowKey, nil)
		if v, ok := l.PeekAt(0); ok || v != (rxListRow{}) {
			t.Fatalf("PeekAt(0) on empty got (%+v, %v), want (zero, false)", v, ok)
		}
		if v, ok := l.PeekAt(-1); ok || v != (rxListRow{}) {
			t.Fatalf("PeekAt(-1) on empty got (%+v, %v), want (zero, false)", v, ok)
		}
		if v, ok := l.At(rx.Untracked(), 0); ok || v != (rxListRow{}) {
			t.Fatalf("At(0) on empty got (%+v, %v), want (zero, false)", v, ok)
		}
		if v, ok := l.At(rx.Untracked(), -1); ok || v != (rxListRow{}) {
			t.Fatalf("At(-1) on empty got (%+v, %v), want (zero, false)", v, ok)
		}
		if v, ok := l.GetKey(rx.Untracked(), "missing"); ok || v != (rxListRow{}) {
			t.Fatalf("GetKey(missing) got (%+v, %v), want (zero, false)", v, ok)
		}
		if v, ok := l.PeekKey("missing"); ok || v != (rxListRow{}) {
			t.Fatalf("PeekKey(missing) got (%+v, %v), want (zero, false)", v, ok)
		}
		if got := l.IndexOf(rx.Untracked(), "missing"); got != -1 {
			t.Fatalf("IndexOf(missing) got %d, want -1", got)
		}
		if itemR, idxR, ok := l.RowRead("missing"); ok || itemR != nil || idxR != nil {
			t.Fatalf("RowRead(missing) got (%v, %v, %v), want (nil, nil, false)", itemR, idxR, ok)
		}

		ov0 := l.OrderVersion(rx.Untracked())
		cv0 := l.ContentVersion(rx.Untracked())
		// No-op operations on empty list must not bump versions.
		l.Append()
		l.Prepend()
		l.SetAll(nil)
		l.Clear()
		if l.Set(0, rxListRow{Key: "a"}) {
			t.Fatalf("Set(0) on empty got true, want false")
		}
		if l.Set(-1, rxListRow{Key: "a"}) {
			t.Fatalf("Set(-1) on empty got true, want false")
		}
		if l.UpdateKey("a", func(r *rxListRow) { r.Val = 1 }) {
			t.Fatalf("UpdateKey(missing) got true, want false")
		}
		if l.UpdateKey("a", nil) {
			t.Fatalf("UpdateKey(nil fn) got true, want false")
		}
		if v, ok := l.RemoveKey("a"); ok || v != (rxListRow{}) {
			t.Fatalf("RemoveKey(missing) got (%+v, %v), want (zero, false)", v, ok)
		}
		if l.MoveKey("a", 0) {
			t.Fatalf("MoveKey(missing) got true, want false")
		}
		if l.Swap(0, 0) {
			t.Fatalf("Swap(0, 0) on empty got true, want false")
		}
		if l.OrderVersion(rx.Untracked()) != ov0 || l.ContentVersion(rx.Untracked()) != cv0 {
			t.Fatalf("no-op ops bumped versions: got (%d, %d), want (%d, %d)",
				l.OrderVersion(rx.Untracked()), l.ContentVersion(rx.Untracked()), ov0, cv0)
		}
	})

	t.Run("nil equality predicate treats every write as changed", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		l := rx.NewKeyedListEqual([]rxListRow{{Key: "a", Val: 1}}, rxListRowKey, nil)
		runs := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_, _ = l.GetKey(tr, "a")
			runs++
		})
		if !l.Set(0, rxListRow{Key: "a", Val: 1}) {
			t.Fatalf("Set(0) got false, want true")
		}
		if runs != 2 {
			t.Fatalf("nil eq Set same value runs got %d, want 2", runs)
		}
		if !l.UpdateKey("a", func(r *rxListRow) { r.Val = 1 }) {
			t.Fatalf("UpdateKey(a) got false, want true")
		}
		if runs != 3 {
			t.Fatalf("nil eq UpdateKey same value runs got %d, want 3", runs)
		}
	})

	t.Run("InsertAt MoveKey Swap clamping and out-of-bounds", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		l := rx.NewKeyedList([]rxListRow{{Key: "b", Val: 2}}, rxListRowKey)
		l.InsertAt(math.MinInt, rxListRow{Key: "a", Val: 1})
		l.InsertAt(math.MaxInt, rxListRow{Key: "d", Val: 4})
		l.InsertAt(2, rxListRow{Key: "c", Val: 3})
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"a", "b", "c", "d"})

		// Track lazy index signals for every row.
		idxRuns := make(map[string]int, 4)
		for _, k := range []string{"a", "b", "c", "d"} {
			key := k
			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = l.IndexOf(tr, key)
				idxRuns[key]++
			})
		}

		ov := l.OrderVersion(rx.Untracked())
		cv := l.ContentVersion(rx.Untracked())
		if !l.MoveKey("b", 1) {
			t.Fatalf("MoveKey same index got false, want true")
		}
		if !l.Swap(2, 2) {
			t.Fatalf("Swap same index got false, want true")
		}
		if l.OrderVersion(rx.Untracked()) != ov || l.ContentVersion(rx.Untracked()) != cv {
			t.Fatalf("same-index MoveKey/Swap bumped versions: got (%d, %d), want (%d, %d)",
				l.OrderVersion(rx.Untracked()), l.ContentVersion(rx.Untracked()), ov, cv)
		}
		if l.Swap(-1, 0) || l.Swap(0, -1) || l.Swap(4, 0) || l.Swap(0, 4) {
			t.Fatalf("out-of-bounds Swap got true, want false")
		}

		// MoveKey backward clamped below 0: "c" from 2 -> 0 shifts a,b,c; d untouched.
		if !l.MoveKey("c", -50) {
			t.Fatalf("MoveKey(c, -50) got false, want true")
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"c", "a", "b", "d"})
		if idxRuns["d"] != 1 {
			t.Fatalf("unshifted row d index runs got %d, want 1", idxRuns["d"])
		}
		if idxRuns["c"] != 2 || idxRuns["a"] != 2 || idxRuns["b"] != 2 {
			t.Fatalf("shifted rows index runs got %v, want c=2 a=2 b=2", idxRuns)
		}

		// MoveKey forward clamped above len: "c" from 0 -> 3 shifts all.
		if !l.MoveKey("c", 999) {
			t.Fatalf("MoveKey(c, 999) got false, want true")
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"a", "b", "d", "c"})

		// PeekAt/At out-of-bounds on populated list.
		if _, ok := l.PeekAt(-1); ok {
			t.Fatalf("PeekAt(-1) got true, want false")
		}
		if _, ok := l.PeekAt(4); ok {
			t.Fatalf("PeekAt(4) got true, want false")
		}
		if _, ok := l.At(rx.Untracked(), 4); ok {
			t.Fatalf("At(4) got true, want false")
		}

		// Swap valid pair updates only swapped rows' index signals.
		dBefore := idxRuns["d"]
		aBefore := idxRuns["a"]
		bBefore := idxRuns["b"]
		if !l.Swap(0, 2) {
			t.Fatalf("Swap(0, 2) got false, want true")
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"d", "b", "a", "c"})
		if idxRuns["a"] != aBefore+1 || idxRuns["d"] != dBefore+1 || idxRuns["b"] != bBefore {
			t.Fatalf("Swap(0, 2) index runs got a=%d b=%d d=%d, want a=%d b=%d d=%d",
				idxRuns["a"], idxRuns["b"], idxRuns["d"], aBefore+1, bBefore, dBefore+1)
		}

		// Remove middle row updates only subsequent rows' index signals.
		dBefore = idxRuns["d"]
		bBefore = idxRuns["b"]
		aBefore = idxRuns["a"]
		cBefore := idxRuns["c"]
		if rem, ok := l.RemoveKey("b"); !ok || rem.Key != "b" {
			t.Fatalf("RemoveKey(b) got (%+v, %v), want key b and true", rem, ok)
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"d", "a", "c"})
		if idxRuns["d"] != dBefore || idxRuns["a"] != aBefore+1 || idxRuns["c"] != cBefore+1 {
			t.Fatalf("RemoveKey(b) index runs got d=%d a=%d c=%d, want d=%d a=%d c=%d",
				idxRuns["d"], idxRuns["a"], idxRuns["c"], dBefore, aBefore+1, cBefore+1)
		}
	})
}

func TestKeyedListDuplicateKeyAtomicityDev(t *testing.T) {
	t.Parallel()
	if isProductionBuild {
		t.Skip("dev-mode FW-RX-DUP-KEY panic tests run without -tags production")
	}

	cases := []struct {
		name  string
		setup func() *rx.KeyedList[string, rxListRow]
		op    func(l *rx.KeyedList[string, rxListRow])
		want  []string
	}{
		{
			name: "NewKeyedList duplicate initial",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList(nil, rxListRowKey)
			},
			op: func(_ *rx.KeyedList[string, rxListRow]) {
				_ = rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "a", Val: 2}}, rxListRowKey)
			},
			want: nil,
		},
		{
			name: "SetAll empty to populated with duplicate",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList(nil, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				l.SetAll([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}, {Key: "a", Val: 3}})
			},
			want: nil,
		},
		{
			name: "SetAll same-length permutation with duplicate and missing key",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}, {Key: "c", Val: 3}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				l.SetAll([]rxListRow{{Key: "x", Val: 9}, {Key: "a", Val: 1}, {Key: "a", Val: 2}})
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "SetAll general path duplicate restores shifted indexVal",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}, {Key: "c", Val: 3}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				// "c" is staged at idx 1 (shifting indexVal 2->1) before duplicate "c" triggers rollback.
				l.SetAll([]rxListRow{{Key: "new1", Val: 10}, {Key: "c", Val: 3}, {Key: "a", Val: 1}, {Key: "c", Val: 30}})
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "Prepend existing duplicate leaves list untouched",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				l.Prepend(rxListRow{Key: "z", Val: 0}, rxListRow{Key: "a", Val: 9})
			},
			want: []string{"a", "b"},
		},
		{
			name: "Prepend intra-batch duplicate leaves list untouched",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				l.Prepend(rxListRow{Key: "z", Val: 0}, rxListRow{Key: "z", Val: 9})
			},
			want: []string{"a"},
		},
		{
			name: "InsertAt duplicate leaves list untouched",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				l.InsertAt(1, rxListRow{Key: "b", Val: 99})
			},
			want: []string{"a", "b"},
		},
		{
			name: "Reconcile empty to populated duplicate leaves list empty",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList(nil, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				rx.Reconcile(context.Background(), l, []rxListRow{{Key: "a", Val: 1}, {Key: "a", Val: 2}})
			},
			want: nil,
		},
		{
			name: "Reconcile same-length permutation duplicate leaves list intact",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}, {Key: "c", Val: 3}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				rx.Reconcile(context.Background(), l, []rxListRow{{Key: "b", Val: 2}, {Key: "a", Val: 1}, {Key: "b", Val: 9}})
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "Reconcile general path duplicate restores shifted indexVal",
			setup: func() *rx.KeyedList[string, rxListRow] {
				return rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 2}, {Key: "c", Val: 3}}, rxListRowKey)
			},
			op: func(l *rx.KeyedList[string, rxListRow]) {
				rx.Reconcile(context.Background(), l, []rxListRow{{Key: "x", Val: 10}, {Key: "c", Val: 3}, {Key: "b", Val: 2}, {Key: "c", Val: 99}})
			},
			want: []string{"a", "b", "c"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := tc.setup()
			ov0 := l.OrderVersion(rx.Untracked())
			cv0 := l.ContentVersion(rx.Untracked())
			assertErrCode(t, func() { tc.op(l) }, errcode.RXDupKey)
			assertKeyedListInvariants(t, l, rxListRowKey, tc.want)
			if l.OrderVersion(rx.Untracked()) != ov0 || l.ContentVersion(rx.Untracked()) != cv0 {
				t.Fatalf("failed dup op bumped versions: got (%d, %d), want (%d, %d)",
					l.OrderVersion(rx.Untracked()), l.ContentVersion(rx.Untracked()), ov0, cv0)
			}
		})
	}
}

func TestKeyedListUpdateKeyPanicReentrancyAndFanout(t *testing.T) {
	t.Parallel()

	t.Run("panicking updater leaves list unlocked and unchanged", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}}, rxListRowKey)
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			l.UpdateKey("a", func(r *rxListRow) {
				r.Val = 999
				panic("updater-boom")
			})
		}()
		if recovered != "updater-boom" {
			t.Fatalf("recovered got %v, want updater-boom", recovered)
		}
		if got, ok := l.PeekKey("a"); !ok || got.Val != 1 {
			t.Fatalf("PeekKey(a) after panic got (%+v, %v), want ({a 1}, true)", got, ok)
		}
		// Subsequent update must succeed (no stuck lock).
		if !l.UpdateKey("a", func(r *rxListRow) { r.Val = 2 }) {
			t.Fatalf("UpdateKey(a) after panic got false, want true")
		}
		if got, _ := l.PeekKey("a"); got.Val != 2 {
			t.Fatalf("PeekKey(a).Val got %d, want 2", got.Val)
		}
	})

	t.Run("re-entrant UpdateKey on different key does not deadlock", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}, {Key: "b", Val: 10}}, rxListRowKey)
		if !l.UpdateKey("a", func(r *rxListRow) {
			r.Val = 2
			l.UpdateKey("b", func(rb *rxListRow) { rb.Val = 20 })
		}) {
			t.Fatalf("UpdateKey(a) got false, want true")
		}
		ga, _ := l.PeekKey("a")
		gb, _ := l.PeekKey("b")
		if ga.Val != 2 || gb.Val != 20 {
			t.Fatalf("got a=%d b=%d, want a=2 b=20", ga.Val, gb.Val)
		}
	})

	t.Run("subscriber fanout 0, 1, 3, and 12 covers all notify paths", func(t *testing.T) {
		t.Parallel()
		for _, subCount := range []int{0, 1, 3, 12} {
			t.Run("subs="+strconv.Itoa(subCount), func(t *testing.T) {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)

				l := rx.NewKeyedList([]rxListRow{{Key: "a", Val: 1}}, rxListRowKey)
				counts := make([]int, subCount)
				last := make([]int, subCount)
				for i := range subCount {
					idx := i
					rx.WatchSync(ctx, func(tr *rx.Track) {
						row, _ := l.GetKey(tr, "a")
						counts[idx]++
						last[idx] = row.Val
					})
				}

				// UpdateKey
				l.UpdateKey("a", func(r *rxListRow) { r.Val = 2 })
				// Set (same key -> setRowVal)
				l.Set(0, rxListRow{Key: "a", Val: 3})
				// Reconcile (same key -> setRowValForce)
				rx.Reconcile(ctx, l, []rxListRow{{Key: "a", Val: 4}})

				for i := range subCount {
					if counts[i] != 4 || last[i] != 4 {
						t.Fatalf("sub[%d] got (count=%d, last=%d), want (4, 4)", i, counts[i], last[i])
					}
				}
			})
		}
	})
}

func TestKeyedListStaleRowHandlesAndOwnerDisposal(t *testing.T) {
	t.Parallel()

	t.Run("stale row handles stay detached across remove, re-insert, key-change Set, and Clear", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		l := rx.NewKeyedList([]rxListRow{
			{Key: "a", Val: 10},
			{Key: "b", Val: 20},
		}, rxListRowKey)

		staleItemA, staleIdxA, ok := l.RowRead("a")
		if !ok {
			t.Fatalf("RowRead(a) got false, want true")
		}
		staleItemRuns := 0
		staleIdxRuns := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = staleItemA.Get(tr)
			staleItemRuns++
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = staleIdxA.Get(tr)
			staleIdxRuns++
		})

		// Remove "a": stale handle keeps its last snapshot and stops reacting.
		if _, ok := l.RemoveKey("a"); !ok {
			t.Fatalf("RemoveKey(a) got false, want true")
		}
		if got := staleItemA.Peek(); got.Val != 10 {
			t.Fatalf("staleItemA.Peek() got %+v, want Val=10", got)
		}
		if got := staleIdxA.Peek(); got != 0 {
			t.Fatalf("staleIdxA.Peek() got %d, want 0", got)
		}

		// Re-insert "a" at a different index with a new value: fresh handle must be distinct.
		l.Append(rxListRow{Key: "a", Val: 99})
		freshItemA, freshIdxA, ok := l.RowRead("a")
		if !ok {
			t.Fatalf("RowRead(a) after re-insert got false, want true")
		}
		if freshItemA == staleItemA || freshIdxA == staleIdxA {
			t.Fatalf("re-inserted row reused stale handle pointers")
		}
		l.UpdateKey("a", func(r *rxListRow) { r.Val = 100 })
		l.MoveKey("a", 0)
		if staleItemRuns != 1 || staleIdxRuns != 1 {
			t.Fatalf("stale handles notified after re-insert: itemRuns=%d idxRuns=%d, want (1, 1)", staleItemRuns, staleIdxRuns)
		}
		if got := freshItemA.Peek(); got.Val != 100 || freshIdxA.Peek() != 0 {
			t.Fatalf("fresh handles got (val=%d, idx=%d), want (100, 0)", got.Val, freshIdxA.Peek())
		}

		// Key-changing Set detaches the previous handle for that slot.
		oldItemB, _, _ := l.RowRead("b")
		if !l.Set(1, rxListRow{Key: "c", Val: 30}) {
			t.Fatalf("Set(1, c) got false, want true")
		}
		if got := oldItemB.Peek(); got.Key != "b" || got.Val != 20 {
			t.Fatalf("oldItemB after key-change Set got %+v, want {b 20}", got)
		}
		if _, ok := l.PeekKey("b"); ok {
			t.Fatalf("removed key b still present after key-change Set")
		}

		// Clear detaches all remaining handles.
		l.Clear()
		if got := freshItemA.Peek(); got.Val != 100 {
			t.Fatalf("freshItemA after Clear got %+v, want Val=100", got)
		}
		l.Append(rxListRow{Key: "a", Val: 1})
		if got := freshItemA.Peek(); got.Val != 100 {
			t.Fatalf("freshItemA mutated after Clear + re-insert: got %+v, want Val=100", got)
		}
	})

	t.Run("row owner lifecycle driven by KeyedList and Reconcile disposes each owner exactly once", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())

		type rowMount struct {
			owner *rx.Owner
			item  rx.Read[rxListRow]
		}
		mounts := make(map[string]*rowMount)
		created := make(map[string]int)
		disposed := make(map[string]int)

		l := rx.NewKeyedList([]rxListRow{
			{Key: "a", Val: 1},
			{Key: "b", Val: 2},
			{Key: "c", Val: 3},
		}, rxListRowKey)

		rx.WatchSync(ctx, func(tr *rx.Track) {
			snap := l.RowsSnapshot(tr)
			present := make(map[string]struct{}, len(snap))
			for _, row := range snap {
				present[row.Key] = struct{}{}
				if _, exists := mounts[row.Key]; !exists {
					o := root.NewChild()
					key := row.Key
					created[key]++
					o.OnCleanup(func() { disposed[key]++ })
					mounts[key] = &rowMount{owner: o, item: row.Item}
				}
			}
			for k, m := range mounts {
				if _, ok := present[k]; !ok {
					m.owner.Dispose()
					m.owner.Dispose() // double dispose must stay idempotent
					delete(mounts, k)
				}
			}
		})

		// Update and reorder must preserve owners with zero disposals.
		l.UpdateKey("a", func(r *rxListRow) { r.Val = 11 })
		l.MoveKey("c", 0)
		rx.Reconcile(ctx, l, []rxListRow{
			{Key: "b", Val: 22},
			{Key: "a", Val: 11},
			{Key: "c", Val: 33},
		})
		if len(disposed) != 0 {
			t.Fatalf("update/reorder disposed owners: got %v, want empty", disposed)
		}

		// Remove "b" and add "d".
		rx.Reconcile(ctx, l, []rxListRow{
			{Key: "c", Val: 33},
			{Key: "a", Val: 11},
			{Key: "d", Val: 4},
		})
		if disposed["b"] != 1 {
			t.Fatalf("disposed[b] got %d, want 1", disposed["b"])
		}
		if created["d"] != 1 {
			t.Fatalf("created[d] got %d, want 1", created["d"])
		}

		// Re-insert "b": creates a second owner; previous owner stays disposed count 1.
		l.Append(rxListRow{Key: "b", Val: 200})
		if created["b"] != 2 || disposed["b"] != 1 {
			t.Fatalf("re-inserted b counts got created=%d disposed=%d, want (2, 1)", created["b"], disposed["b"])
		}

		// Clear disposes all active owners exactly once.
		l.Clear()
		for _, k := range []string{"a", "c", "d"} {
			if disposed[k] != 1 {
				t.Fatalf("after Clear disposed[%s] got %d, want 1", k, disposed[k])
			}
		}
		if disposed["b"] != 2 {
			t.Fatalf("after Clear disposed[b] got %d, want 2", disposed["b"])
		}

		// Repopulate and verify root.Dispose cleans up remaining owners exactly once.
		l.SetAll([]rxListRow{{Key: "x", Val: 1}, {Key: "y", Val: 2}})
		root.Dispose()
		root.Dispose()
		if disposed["x"] != 1 || disposed["y"] != 1 {
			t.Fatalf("after root.Dispose disposed got x=%d y=%d, want (1, 1)", disposed["x"], disposed["y"])
		}
	})
}

func TestKeyedListAndReconcileHostileStrings(t *testing.T) {
	t.Parallel()
	hostile := []string{
		"",
		"javascript:alert(1)",
		"onclick=alert(1)",
		"</script><script>alert(1)</script>",
		"</style><img src=x onerror=1>",
		"line\u2028sep\u2029par",
		"bad\xff\xfeutf8",
		"overlong\xc0\xafslash",
		"nul\x00byte",
		strings.Repeat("H", 64<<10),
	}

	items := make([]rxListRow, len(hostile))
	for i, s := range hostile {
		items[i] = rxListRow{Key: s, Val: i, Extra: s}
	}
	l := rx.NewKeyedList(items, rxListRowKey)
	assertKeyedListInvariants(t, l, rxListRowKey, hostile)

	rev := slices.Clone(items)
	slices.Reverse(rev)
	wantRevKeys := make([]string, len(rev))
	for i, r := range rev {
		wantRevKeys[i] = r.Key
	}
	stats := rx.Reconcile(context.Background(), l, rev)
	if stats != (rx.ReconcileStats{Unchanged: len(hostile), Reordered: true}) {
		t.Fatalf("Reconcile hostile reverse stats got %+v, want Unchanged=%d Reordered=true", stats, len(hostile))
	}
	assertKeyedListInvariants(t, l, rxListRowKey, wantRevKeys)

	// MapRead / MapGetter pass hostile strings through verbatim without panicking.
	sig := rx.New(hostile[6])
	mr := rx.MapRead(sig, func(s string) string { return s })
	mg := rx.MapGetter(mr, func(s string) int { return len(s) })
	if got := mr(rx.Untracked()); got != hostile[6] {
		t.Fatalf("MapRead hostile got %q, want %q", got, hostile[6])
	}
	if got := mg(rx.Untracked()); got != len(hostile[6]) {
		t.Fatalf("MapGetter hostile len got %d, want %d", got, len(hostile[6]))
	}
}

func TestReconcileEdgeCasesAndFallbacks(t *testing.T) {
	t.Parallel()

	t.Run("nil list and nil or ownerless context", func(t *testing.T) {
		t.Parallel()
		if got := rx.Reconcile[string, rxListRow](nil, nil, []rxListRow{{Key: "a"}}); got != (rx.ReconcileStats{}) {
			t.Fatalf("Reconcile(nil list) got %+v, want zero stats", got)
		}
		l := rx.NewKeyedList(nil, rxListRowKey)
		if got := rx.Reconcile(nil, l, []rxListRow{{Key: "a", Val: 1}}); got != (rx.ReconcileStats{Inserted: 1}) {
			t.Fatalf("Reconcile(nil ctx) got %+v, want Inserted=1", got)
		}
		if got := rx.Reconcile(context.Background(), l, nil); got != (rx.ReconcileStats{Removed: 1}) {
			t.Fatalf("Reconcile(ownerless clear) got %+v, want Removed=1", got)
		}
		// Empty -> empty no-op.
		if got := rx.Reconcile(context.Background(), l, nil); got != (rx.ReconcileStats{}) {
			t.Fatalf("Reconcile(empty -> empty) got %+v, want zero stats", got)
		}
	})

	t.Run("ReconcileEqual nil eq falls back to list custom eq and nil list eq", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedListEqual(
			[]rxListRow{{Key: "a", Val: 1, Extra: "x"}},
			rxListRowKey,
			func(a, b rxListRow) bool { return a.Key == b.Key && a.Val == b.Val },
		)
		// Extra differs, Val matches -> Unchanged because list.eq ignores Extra.
		stats := rx.ReconcileEqual(context.Background(), l, []rxListRow{{Key: "a", Val: 1, Extra: "y"}}, nil)
		if stats != (rx.ReconcileStats{Unchanged: 1}) {
			t.Fatalf("ReconcileEqual(nil eq) got %+v, want Unchanged=1", stats)
		}
		// 1-to-1 key replacement triggers General path with Inserted=1, Removed=1, Reordered=false.
		stats = rx.ReconcileEqual(context.Background(), l, []rxListRow{{Key: "b", Val: 2}}, nil)
		if stats != (rx.ReconcileStats{Inserted: 1, Removed: 1}) {
			t.Fatalf("ReconcileEqual(1-to-1 replace) got %+v, want Inserted=1 Removed=1", stats)
		}
		// Prefix shrink with update.
		rx.Reconcile(context.Background(), l, []rxListRow{{Key: "b", Val: 2}, {Key: "c", Val: 3}})
		stats = rx.Reconcile(context.Background(), l, []rxListRow{{Key: "b", Val: 20}})
		if stats != (rx.ReconcileStats{Updated: 1, Removed: 1}) {
			t.Fatalf("prefix shrink with update got %+v, want Updated=1 Removed=1", stats)
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"b"})
	})
}

func lisLength(seq []int) int {
	tails := make([]int, 0, len(seq))
	for _, x := range seq {
		i, _ := slices.BinarySearch(tails, x)
		if i == len(tails) {
			tails = append(tails, x)
		} else {
			tails[i] = x
		}
	}
	return len(tails)
}

func TestReconcilePropertyAgainstNaiveModel(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	rng := rand.New(rand.NewPCG(0xC0FFEE42, 0xBEEF1337))
	list := rx.NewKeyedList(nil, rxListRowKey)
	model := make([]rxListRow, 0)

	type tracker struct {
		itemR rx.Read[rxListRow]
		idxR  rx.Read[int]
		valN  int
		idxN  int
	}
	trackers := make(map[string]*tracker)

	orderRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		orderRuns++
	})
	batchRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		_ = list.ContentVersion(tr)
		_ = list.Len(tr)
		batchRuns++
	})

	nextKeyID := 0
	makeFresh := func(step int) []rxListRow {
		mode := step % 6
		switch {
		case mode == 0 && len(model) > 0:
			// Pure random permutation of existing keys (some values mutated).
			out := slices.Clone(model)
			rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
			for i := range out {
				if rng.IntN(3) == 0 {
					out[i].Val = rng.IntN(50)
				}
			}
			return out
		case mode == 1 && len(model) > 0:
			// Prefix shrink with occasional updates.
			k := rng.IntN(len(model) + 1)
			out := slices.Clone(model[:k])
			for i := range out {
				if rng.IntN(2) == 0 {
					out[i].Val = rng.IntN(50)
				}
			}
			return out
		case mode == 2 && len(model) > 0:
			// Exact reverse.
			out := slices.Clone(model)
			slices.Reverse(out)
			return out
		case step%17 == 0:
			// Clear to empty.
			return nil
		default:
			// General subset + reorder + updates + inserts.
			targetLen := rng.IntN(14)
			out := make([]rxListRow, 0, targetLen)
			pool := slices.Clone(model)
			rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
			keep := rng.IntN(min(targetLen, len(pool)) + 1)
			for i := range keep {
				it := pool[i]
				if rng.IntN(2) == 0 {
					it.Val = rng.IntN(50)
				}
				out = append(out, it)
			}
			for len(out) < targetLen {
				nextKeyID++
				out = append(out, rxListRow{Key: "k" + strconv.Itoa(nextKeyID), Val: rng.IntN(50)})
			}
			rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
			return out
		}
	}

	for step := range 300 {
		fresh := makeFresh(step)

		// Snapshot naive model index map.
		oldByKey := make(map[string]struct {
			idx int
			row rxListRow
		}, len(model))
		for i, r := range model {
			oldByKey[r.Key] = struct {
				idx int
				row rxListRow
			}{idx: i, row: r}
		}

		// Compute expected diff stats and LIS minimal-move count from naive model.
		var want rx.ReconcileStats
		var survivingOldIdx []int
		lastOldIdx := -1
		valBefore := make(map[string]int, len(trackers))
		idxBefore := make(map[string]int, len(trackers))
		for k, tr := range trackers {
			valBefore[k] = tr.valN
			idxBefore[k] = tr.idxN
		}
		for _, r := range fresh {
			old, ok := oldByKey[r.Key]
			if !ok {
				want.Inserted++
				continue
			}
			survivingOldIdx = append(survivingOldIdx, old.idx)
			if old.idx < lastOldIdx {
				want.Reordered = true
			} else {
				lastOldIdx = old.idx
			}
			if old.row == r {
				want.Unchanged++
			} else {
				want.Updated++
			}
		}
		want.Removed = len(model) - (want.Unchanged + want.Updated)
		// Sanity: minimal LIS moves for surviving elements is always in [0, len(surviving)].
		minMoves := len(survivingOldIdx) - lisLength(survivingOldIdx)
		if (minMoves == 0) != !want.Reordered {
			t.Fatalf("step %d: LIS minMoves=%d disagrees with want.Reordered=%v (seq=%v)",
				step, minMoves, want.Reordered, survivingOldIdx)
		}

		orderBefore := orderRuns
		batchBefore := batchRuns

		got := rx.Reconcile(ctx, list, fresh)
		if got != want {
			t.Fatalf("step %d: stats got %+v, want %+v (oldLen=%d freshLen=%d)",
				step, got, want, len(model), len(fresh))
		}
		if got.Unchanged+got.Updated+got.Inserted != len(fresh) {
			t.Fatalf("step %d: stats do not sum to fresh len: %+v vs %d", step, got, len(fresh))
		}
		if got.Unchanged+got.Updated+got.Removed != len(model) {
			t.Fatalf("step %d: stats do not sum to old len: %+v vs %d", step, got, len(model))
		}

		// Verify single batched flush per Reconcile call.
		if batchRuns-batchBefore > 1 {
			t.Fatalf("step %d: Reconcile triggered %d flushes, want <= 1", step, batchRuns-batchBefore)
		}
		// OrderVersion must NOT change when no inserts, removes, or reorders occurred.
		if want.Inserted == 0 && want.Removed == 0 && !want.Reordered && orderRuns != orderBefore {
			t.Fatalf("step %d: OrderVersion bumped despite no structural change (stats=%+v)", step, got)
		}

		// Verify list contents, exact order, and surviving row identities + notification counts.
		wantKeys := make([]string, len(fresh))
		for i, r := range fresh {
			wantKeys[i] = r.Key
		}
		assertKeyedListInvariants(t, list, rxListRowKey, wantKeys)

		newTrackers := make(map[string]*tracker, len(fresh))
		for i, r := range fresh {
			gotItem, ok := list.PeekAt(i)
			if !ok || gotItem != r {
				t.Fatalf("step %d: PeekAt(%d) got (%+v, %v), want %+v", step, i, gotItem, ok, r)
			}
			itemR, idxR, _ := list.RowRead(r.Key)
			if old, existed := oldByKey[r.Key]; existed {
				tr := trackers[r.Key]
				if tr.itemR != itemR || tr.idxR != idxR {
					t.Fatalf("step %d: surviving key %q changed row reader identity", step, r.Key)
				}
				wantValDelta := 0
				if old.row != r {
					wantValDelta = 1
				}
				if tr.valN-valBefore[r.Key] != wantValDelta {
					t.Fatalf("step %d: key %q value notifications got %d, want %d",
						step, r.Key, tr.valN-valBefore[r.Key], wantValDelta)
				}
				wantIdxDelta := 0
				if old.idx != i {
					wantIdxDelta = 1
				}
				if tr.idxN-idxBefore[r.Key] != wantIdxDelta {
					t.Fatalf("step %d: key %q index notifications got %d, want %d (old=%d new=%d)",
						step, r.Key, tr.idxN-idxBefore[r.Key], wantIdxDelta, old.idx, i)
				}
				newTrackers[r.Key] = tr
			} else {
				tr := &tracker{itemR: itemR, idxR: idxR}
				rx.WatchSync(ctx, func(t *rx.Track) {
					_ = itemR.Get(t)
					tr.valN++
				})
				rx.WatchSync(ctx, func(t *rx.Track) {
					_ = idxR.Get(t)
					tr.idxN++
				})
				newTrackers[r.Key] = tr
			}
		}
		trackers = newTrackers
		model = fresh
	}
}

func TestMapReadAndMapGetter(t *testing.T) {
	t.Parallel()

	t.Run("nil inputs yield zero value", func(t *testing.T) {
		t.Parallel()
		sig := rx.New(42)
		if got := rx.MapRead[int, string](nil, strconv.Itoa)(rx.Untracked()); got != "" {
			t.Fatalf("MapRead(nil src) got %q, want empty", got)
		}
		if got := rx.MapRead[int, string](sig, nil)(rx.Untracked()); got != "" {
			t.Fatalf("MapRead(nil fn) got %q, want empty", got)
		}
		if got := rx.MapGetter[int, string](nil, strconv.Itoa)(rx.Untracked()); got != "" {
			t.Fatalf("MapGetter(nil get) got %q, want empty", got)
		}
		if got := rx.MapGetter[int, string](sig.Get, nil)(rx.Untracked()); got != "" {
			t.Fatalf("MapGetter(nil fn) got %q, want empty", got)
		}
	})

	t.Run("chained reactive tracking and disposal", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())

		src := rx.New(2)
		doubled := rx.MapRead(src, func(v int) []int { return []int{v, v * 2} })
		sum := rx.MapGetter(doubled, func(xs []int) int { return xs[0] + xs[1] })

		if got := sum(rx.Untracked()); got != 6 {
			t.Fatalf("sum(Untracked) got %d, want 6", got)
		}
		if !isProductionBuild {
			assertErrCode(t, func() { _ = sum(nil) }, errcode.RXStaleTrack)
		}

		var seen []int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			seen = append(seen, sum(tr))
		})
		src.Set(5)
		src.Set(0)
		root.Dispose()
		src.Set(99)

		want := []int{6, 15, 0}
		if !slices.Equal(seen, want) {
			t.Fatalf("seen got %v, want %v", seen, want)
		}
	})

	t.Run("MapEqual with nil eq notifies on every recomputation", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		src := rx.New(1)
		constVal := rx.MapEqual(ctx, src.Get, nil, func(_ int) string { return "same" })
		runs := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = constVal(tr)
			runs++
		})
		src.Set(2)
		src.Set(3)
		if runs != 3 {
			t.Fatalf("MapEqual(nil eq) runs got %d, want 3", runs)
		}
	})
}

func TestAfterCommitEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("nil fn and cancelled context skipped with and without owner", func(t *testing.T) {
		t.Parallel()
		rx.AfterCommit(context.Background(), nil) // must not panic

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()

		ran := false
		rx.AfterCommit(cancelled, func() { ran = true })
		if ran {
			t.Fatalf("AfterCommit ran on cancelled ownerless ctx")
		}
		oCtx, root := rx.NewRootContext(cancelled)
		t.Cleanup(root.Dispose)
		rx.AfterCommit(oCtx, func() { ran = true })
		if ran {
			t.Fatalf("AfterCommit ran on cancelled owned ctx")
		}
	})

	t.Run("ownerless alive context runs immediately", func(t *testing.T) {
		t.Parallel()
		ran := false
		rx.AfterCommit(context.Background(), func() { ran = true })
		if !ran {
			t.Fatalf("AfterCommit on alive ownerless ctx did not run")
		}
	})

	t.Run("context cancelled mid-batch prevents execution", func(t *testing.T) {
		t.Parallel()
		baseCtx, cancel := context.WithCancel(context.Background())
		ctx, root := rx.NewRootContext(baseCtx)
		t.Cleanup(root.Dispose)

		ran := false
		rx.Batch(ctx, func() {
			rx.AfterCommit(ctx, func() { ran = true })
			cancel()
		})
		if ran {
			t.Fatalf("AfterCommit ran despite context cancelled mid-batch")
		}
	})

	t.Run("deferred mount preserves prior afterFlush hook", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)
		rt := root.Runtime()

		var log []string
		rxinternal.SetAfterFlush(rt, func() { log = append(log, "prev") })
		t.Cleanup(func() { rxinternal.SetAfterFlush(rt, nil) })

		sig := rx.New(0)
		rx.WatchSync(ctx, func(tr *rx.Track) { _ = sig.Get(tr) })

		rxinternal.BeginMount(rt)
		rx.AfterCommit(ctx, func() { log = append(log, "after-commit") })
		sig.Set(1) // flushes while mounting; must call prev and keep after-commit deferred
		if !slices.Equal(log, []string{"prev"}) {
			t.Fatalf("during mount log got %v, want [prev]", log)
		}
		rxinternal.EndMount(rt)
		if len(log) < 2 || log[len(log)-1] != "after-commit" {
			t.Fatalf("after EndMount log got %v, want trailing after-commit", log)
		}
	})

	t.Run("re-entrant AfterCommit executes cleanly", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		var order []int
		rx.Batch(ctx, func() {
			rx.AfterCommit(ctx, func() {
				order = append(order, 1)
				rx.AfterCommit(ctx, func() {
					order = append(order, 2)
				})
			})
		})
		if !slices.Equal(order, []int{1, 2}) {
			t.Fatalf("re-entrant AfterCommit order got %v, want [1 2]", order)
		}
	})
}

func TestThrottlerEdgesAndSynctest(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver, nil fn, nil ctx, non-positive interval, pre-cancelled", func(t *testing.T) {
		t.Parallel()
		var nilTh *rx.Throttler
		nilTh.Trigger()
		nilTh.Cancel()

		// Nil fn helpers are safe no-ops.
		rx.Throttle(context.Background(), time.Second, nil)()
		rx.Debounce(context.Background(), time.Second, nil)()
		rx.NewThrottler(nil, time.Second, nil).Trigger()

		// Non-positive interval invokes on every Trigger.
		calls := 0
		th := rx.NewThrottler(nil, 0, func() { calls++ })
		th.Trigger()
		th.Trigger()
		th.Trigger()
		if calls != 3 {
			t.Fatalf("zero-interval Throttler calls got %d, want 3", calls)
		}

		// Already-cancelled ctx and already-disposed owner never fire.
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		var never atomic.Int32
		rx.NewThrottler(cancelled, time.Millisecond, func() { never.Add(1) }).Trigger()
		dCtx, dOwner := rx.NewRootContext(context.Background())
		dOwner.Dispose()
		rx.NewThrottler(dCtx, time.Millisecond, func() { never.Add(1) }).Trigger()
		if never.Load() != 0 {
			t.Fatalf("pre-cancelled/disposed Throttler fired %d times, want 0", never.Load())
		}
	})

	advanceSynctest := func(t *testing.T, d time.Duration) {
		t.Helper()
		timer := time.NewTimer(d)
		defer timer.Stop()
		<-timer.C
		synctest.Wait()
	}

	t.Run("deterministic leading trailing cancel and ctx cancel via synctest", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var count atomic.Int32
			th := rx.NewThrottler(ctx, 100*time.Millisecond, func() {
				count.Add(1)
			})

			th.Trigger() // leading -> 1
			if got := count.Load(); got != 1 {
				t.Fatalf("leading count got %d, want 1", got)
			}
			th.Trigger()
			th.Trigger()
			advanceSynctest(t, 50*time.Millisecond)
			if got := count.Load(); got != 1 {
				t.Fatalf("mid-cooldown count got %d, want 1", got)
			}
			advanceSynctest(t, 50*time.Millisecond)
			if got := count.Load(); got != 2 {
				t.Fatalf("trailing count got %d, want 2", got)
			}

			// Trigger during post-trailing cooldown schedules another trailing edge.
			advanceSynctest(t, 20*time.Millisecond)
			th.Trigger()
			advanceSynctest(t, 80*time.Millisecond)
			if got := count.Load(); got != 3 {
				t.Fatalf("second trailing count got %d, want 3", got)
			}

			// Cancel mid-cooldown suppresses trailing edge, double Cancel is safe.
			th.Trigger()
			th.Cancel()
			th.Cancel()
			advanceSynctest(t, 200*time.Millisecond)
			if got := count.Load(); got != 3 {
				t.Fatalf("post-Cancel count got %d, want 3", got)
			}

			// Context cancel mid-cooldown permanently disposes throttler.
			th.Trigger() // leading -> 4
			th.Trigger() // schedules trailing
			cancel()
			advanceSynctest(t, 200*time.Millisecond)
			th.Trigger()
			if got := count.Load(); got != 4 {
				t.Fatalf("post-ctx-cancel count got %d, want 4", got)
			}
		})
	})

	t.Run("owner dispose mid-cooldown cancels trailing edge via synctest", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			var count atomic.Int32
			th := rx.NewThrottler(ctx, 100*time.Millisecond, func() {
				count.Add(1)
			})
			th.Trigger() // leading -> 1
			th.Trigger() // schedules trailing
			root.Dispose()
			root.Dispose()
			advanceSynctest(t, 200*time.Millisecond)
			th.Trigger()
			if got := count.Load(); got != 1 {
				t.Fatalf("post-dispose count got %d, want 1", got)
			}
		})
	})
}
