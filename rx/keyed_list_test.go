package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type listItem struct {
	ID    int
	Label string
}

func TestRowsRangeSnapshotBoundsAndTracking(t *testing.T) {
	list := rx.NewKeyedList([]listItem{{ID: 0}, {ID: 1}, {ID: 2}}, func(it listItem) int { return it.ID })
	rows := list.RowsRangeSnapshot(rx.Untracked(), 1, 3)
	if len(rows) != 2 || rows[0].Key != 1 || rows[1].Key != 2 {
		t.Fatalf("got keys %v, want [1 2]", []int{rows[0].Key, rows[1].Key})
	}
	rows = list.RowsRangeSnapshot(rx.Untracked(), -2, 99)
	if len(rows) != 3 || rows[2].Key != 2 {
		t.Fatalf("got %d rows ending in %d, want 3 rows ending in 2", len(rows), rows[len(rows)-1].Key)
	}
}

func TestKeyedListO1RowUpdate(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	const n = 1000
	initial := make([]listItem, n)
	for i := range n {
		initial[i] = listItem{ID: i, Label: "item"}
	}

	list := rx.NewKeyedList(initial, func(it listItem) int { return it.ID })

	orderRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		_ = list.Len(tr)
		orderRuns++
	})

	rowRuns := make([]int, n)
	for i := range n {
		id := i
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_, _ = list.Get(tr, id)
			rowRuns[id]++
		})
	}

	if orderRuns != 1 {
		t.Fatalf("initial orderRuns got %d, want 1", orderRuns)
	}

	// Update a single row: 0 list-level notifications, ONLY row 42 re-runs!
	if !list.UpdateKey(42, func(it *listItem) { it.Label = "updated" }) {
		t.Fatalf("UpdateKey(42) returned false")
	}

	if orderRuns != 1 {
		t.Fatalf("single-row update triggered list orderRuns=%d, want 1", orderRuns)
	}
	for i := range n {
		want := 1
		if i == 42 {
			want = 2
		}
		if rowRuns[i] != want {
			t.Fatalf("rowRuns[%d] got %d, want %d", i, rowRuns[i], want)
		}
	}

	// Equal update should be a no-op.
	list.UpdateKey(42, func(it *listItem) { it.Label = "updated" })
	if rowRuns[42] != 2 {
		t.Fatalf("equal UpdateKey triggered re-run: rowRuns[42]=%d, want 2", rowRuns[42])
	}
}

func TestKeyedListOperationsAndDupKey(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "a"},
		{ID: 2, Label: "b"},
	}, func(it listItem) int { return it.ID })

	list.Append(listItem{ID: 3, Label: "c"})
	list.Prepend(listItem{ID: 0, Label: "z"})
	list.InsertAt(2, listItem{ID: 99, Label: "mid"})

	keys := list.Keys(rx.Untracked())
	wantKeys := []int{0, 1, 99, 2, 3}
	if len(keys) != len(wantKeys) {
		t.Fatalf("Keys got %v, want %v", keys, wantKeys)
	}
	for i := range wantKeys {
		if keys[i] != wantKeys[i] {
			t.Fatalf("Keys[%d] got %d, want %d", i, keys[i], wantKeys[i])
		}
	}

	if idx := list.IndexOf(rx.Untracked(), 99); idx != 2 {
		t.Fatalf("IndexOf(99) got %d, want 2", idx)
	}

	// Duplicate key panics with FW-RX-DUP-KEY in dev mode and is ignored in production.
	if !isProductionBuild {
		assertErrCode(t, func() {
			list.Append(listItem{ID: 1, Label: "dup"})
		}, errcode.RXDupKey)
	} else {
		list.Append(listItem{ID: 1, Label: "dup"})
		if list.PeekLen() != 5 {
			t.Fatalf("production duplicate Append changed len to %d, want 5", list.PeekLen())
		}
	}

	// MoveKey & Swap
	list.MoveKey(99, 0)
	if got := list.Keys(rx.Untracked())[0]; got != 99 {
		t.Fatalf("after MoveKey(99, 0), first key got %d, want 99", got)
	}
	list.Swap(0, 1)
	if got := list.Keys(rx.Untracked())[1]; got != 99 {
		t.Fatalf("after Swap(0, 1), second key got %d, want 99", got)
	}

	// RemoveKey
	removed, ok := list.RemoveKey(99)
	if !ok || removed.ID != 99 {
		t.Fatalf("RemoveKey(99) got (%v, %v), want (99, true)", removed, ok)
	}

	// SetAll preserves row signals for existing keys.
	rowRead1, _, ok := list.RowRead(1)
	if !ok {
		t.Fatalf("RowRead(1) returned false")
	}
	watched := ""
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watched = rowRead1.Get(tr).Label
	})
	list.SetAll([]listItem{
		{ID: 1, Label: "a-updated"},
		{ID: 4, Label: "d"},
	})
	if watched != "a-updated" {
		t.Fatalf("preserved row signal got %q, want \"a-updated\"", watched)
	}

	// Cover All, At, Set, Get, RowsSnapshot, Insert, UpdateByKey, RemoveByKey
	all := list.All(rx.Untracked())
	if len(all) != 2 {
		t.Fatalf("All len got %d, want 2", len(all))
	}
	if it, ok := list.At(rx.Untracked(), 0); !ok || it.ID != 1 {
		t.Fatalf("At(0) got (%v, %v), want ID=1", it, ok)
	}
	if !list.SetAt(0, listItem{ID: 1, Label: "a-set"}) {
		t.Fatalf("Set(0) returned false")
	}
	if it, ok := list.Get(rx.Untracked(), 1); !ok || it.Label != "a-set" {
		t.Fatalf("Get(1) got (%v, %v), want a-set", it, ok)
	}
	if snap := list.RowsSnapshot(rx.Untracked()); len(snap) != 2 || snap[0].Key != 1 {
		t.Fatalf("RowsSnapshot got len=%d", len(snap))
	}
	list.InsertAt(1, listItem{ID: 5, Label: "e"})
	list.UpdateKey(5, func(it *listItem) { it.Label = "e2" })
	if rem, ok := list.RemoveKey(5); !ok || rem.Label != "e2" {
		t.Fatalf("RemoveByKey(5) got (%v, %v), want e2", rem, ok)
	}

	list.Clear()
	if list.PeekLen() != 0 {
		t.Fatalf("after Clear, PeekLen got %d, want 0", list.PeekLen())
	}
}

func TestKeyedListSetKeyChangeAndDup(t *testing.T) {
	t.Parallel()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one"},
		{ID: 2, Label: "two"},
	}, func(it listItem) int { return it.ID })

	// Same-key Set updates value without bumping OrderVersion.
	orderBefore := list.OrderVersion(rx.Untracked())
	if !list.SetAt(0, listItem{ID: 1, Label: "one-v2"}) {
		t.Fatalf("Set(0, same key) returned false")
	}
	if got := list.OrderVersion(rx.Untracked()); got != orderBefore {
		t.Fatalf("same-key Set bumped OrderVersion: got %d, want %d", got, orderBefore)
	}

	// Changing key at idx=0 to unique key 10 updates byKey, row value, and bumps OrderVersion.
	if !list.SetAt(0, listItem{ID: 10, Label: "ten"}) {
		t.Fatalf("Set(0, new key) returned false")
	}
	if got := list.OrderVersion(rx.Untracked()); got != orderBefore+1 {
		t.Fatalf("key-change Set OrderVersion = %d, want %d", got, orderBefore+1)
	}
	if _, ok := list.Peek(1); ok {
		t.Fatalf("old key 1 still exists in byKey after key-change Set")
	}
	if it, ok := list.Peek(10); !ok || it.Label != "ten" {
		t.Fatalf("Peek(10) = (%+v, %v), want ({10 ten}, true)", it, ok)
	}
	if idx := list.IndexOf(rx.Untracked(), 10); idx != 0 {
		t.Fatalf("IndexOf(10) = %d, want 0", idx)
	}

	// Colliding key in dev mode panics RXDupKey without corrupting state.
	if !isProductionBuild {
		orderBeforeDup := list.OrderVersion(rx.Untracked())
		assertErrCode(t, func() {
			list.SetAt(0, listItem{ID: 2, Label: "collide"})
		}, errcode.RXDupKey)
		if got := list.OrderVersion(rx.Untracked()); got != orderBeforeDup {
			t.Fatalf("failed dup Set bumped OrderVersion: got %d, want %d", got, orderBeforeDup)
		}
		if it, ok := list.Peek(10); !ok || it.Label != "ten" {
			t.Fatalf("key 10 corrupted after failed dup Set: (%+v, %v)", it, ok)
		}
		if it, ok := list.Peek(2); !ok || it.Label != "two" {
			t.Fatalf("key 2 corrupted after failed dup Set: (%+v, %v)", it, ok)
		}
	}
}

func TestKeyedListAppendAtomicValidation(t *testing.T) {
	t.Parallel()
	if isProductionBuild {
		return
	}

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one"},
	}, func(it listItem) int { return it.ID })

	// Append(valid, existingDup) must panic RXDupKey WITHOUT partially committing key 2.
	assertErrCode(t, func() {
		list.Append(listItem{ID: 2, Label: "two"}, listItem{ID: 1, Label: "dup-one"})
	}, errcode.RXDupKey)
	if list.PeekLen() != 1 {
		t.Fatalf("PeekLen after failed Append = %d, want 1", list.PeekLen())
	}
	if _, ok := list.Peek(2); ok {
		t.Fatalf("key 2 partially committed despite Append duplicate panic")
	}

	// Append(valid, intraBatchDup) must panic RXDupKey WITHOUT partially committing key 3.
	assertErrCode(t, func() {
		list.Append(listItem{ID: 3, Label: "three"}, listItem{ID: 3, Label: "three-dup"})
	}, errcode.RXDupKey)
	if list.PeekLen() != 1 {
		t.Fatalf("PeekLen after intra-batch dup Append = %d, want 1", list.PeekLen())
	}
	if _, ok := list.Peek(3); ok {
		t.Fatalf("key 3 partially committed despite intra-batch dup panic")
	}
}

func TestKeyedListContentVersionZeroCopyTracking(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one"},
		{ID: 2, Label: "two"},
	}, func(it listItem) int { return it.ID })

	var orderRuns, contentRuns int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.OrderVersion(tr)
		orderRuns++
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.ContentVersion(tr)
		contentRuns++
	})
	if orderRuns != 1 || contentRuns != 1 {
		t.Fatalf("initial runs = (order=%d, content=%d), want (1, 1)", orderRuns, contentRuns)
	}

	// In-place row value mutation bumps ContentVersion without bumping OrderVersion.
	cv0 := list.ContentVersion(rx.Untracked())
	ov0 := list.OrderVersion(rx.Untracked())
	list.UpdateKey(1, func(it *listItem) { it.Label = "one-updated" })
	if got := list.OrderVersion(rx.Untracked()); got != ov0 {
		t.Fatalf("in-place UpdateKey bumped OrderVersion: got %d, want %d", got, ov0)
	}
	if got := list.ContentVersion(rx.Untracked()); got != cv0+1 {
		t.Fatalf("in-place UpdateKey ContentVersion = %d, want %d", got, cv0+1)
	}
	if orderRuns != 1 || contentRuns != 2 {
		t.Fatalf("after in-place UpdateKey runs = (order=%d, content=%d), want (1, 2)", orderRuns, contentRuns)
	}

	// No-op update (equal value) must not bump ContentVersion.
	list.UpdateKey(1, func(it *listItem) { it.Label = "one-updated" })
	if contentRuns != 2 {
		t.Fatalf("no-op UpdateKey bumped ContentVersion: contentRuns=%d, want 2", contentRuns)
	}

	// Structural Append bumps both OrderVersion and ContentVersion.
	list.Append(listItem{ID: 3, Label: "three"})
	if orderRuns != 2 || contentRuns != 3 {
		t.Fatalf("after Append runs = (order=%d, content=%d), want (2, 3)", orderRuns, contentRuns)
	}

	// Zero-allocation read via ContentVersion + At(Untracked).
	allocs := testing.AllocsPerRun(200, func() {
		_ = list.ContentVersion(rx.Untracked())
		_, _ = list.At(rx.Untracked(), 1)
	})
	if allocs != 0 {
		t.Fatalf("ContentVersion + At(Untracked) allocated %.1f allocs/op, want 0", allocs)
	}
}

func BenchmarkKeyedList1000SingleUpdate(b *testing.B) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	const n = 1000
	initial := make([]listItem, n)
	for i := range n {
		initial[i] = listItem{ID: i, Label: "init"}
	}
	list := rx.NewKeyedList(initial, func(it listItem) int { return it.ID })

	var sink string
	for i := range n {
		id := i
		rx.WatchSync(ctx, func(tr *rx.Track) {
			it, _ := list.Get(tr, id)
			sink = it.Label
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		label := "a"
		if i&1 == 1 {
			label = "b"
		}
		list.UpdateKey(500, func(it *listItem) {
			it.Label = label
		})
	}
	_ = sink
}

func TestKeyedListSetAllZeroAllocPermutationAndMapReuse(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	const n = 200
	asc := make([]listItem, n)
	desc := make([]listItem, n)
	for i := range n {
		asc[i] = listItem{ID: i, Label: "same"}
		desc[i] = listItem{ID: n - 1 - i, Label: "same"}
	}
	list := rx.NewKeyedList(asc, func(it listItem) int { return it.ID })

	// Preserve row signal identity across permutations and key-set shrink/expand.
	row0, _, ok := list.RowRead(0)
	if !ok {
		t.Fatalf("RowRead(0) returned false")
	}
	var watchedIdx int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchedIdx = list.IndexOf(tr, 0)
	})
	if watchedIdx != 0 {
		t.Fatalf("initial IndexOf(0) = %d, want 0", watchedIdx)
	}

	// Warm up double buffer once.
	list.SetAll(desc)
	if watchedIdx != n-1 {
		t.Fatalf("after desc SetAll IndexOf(0) = %d, want %d", watchedIdx, n-1)
	}
	list.SetAll(asc)
	if watchedIdx != 0 {
		t.Fatalf("after asc SetAll IndexOf(0) = %d, want 0", watchedIdx)
	}

	// Same-key-set permutation on a list without index watchers allocates 0 allocs/op!
	listNoIdxWatch := rx.NewKeyedList(asc, func(it listItem) int { return it.ID })
	listNoIdxWatch.SetAll(desc)
	listNoIdxWatch.SetAll(asc)
	toggle := false
	allocs := testing.AllocsPerRun(50, func() {
		toggle = !toggle
		if toggle {
			listNoIdxWatch.SetAll(desc)
		} else {
			listNoIdxWatch.SetAll(asc)
		}
	})
	if allocs != 0 {
		t.Fatalf("same-key-set SetAll permutation allocated %.1f allocs/op, want 0", allocs)
	}

	// Verify dev-mode duplicate key panic in same-length SetAll leaves list uncorrupted.
	if !isProductionBuild {
		dup := make([]listItem, n)
		copy(dup, desc)
		dup[n-1] = listItem{ID: dup[0].ID, Label: "dup"}
		assertErrCode(t, func() {
			list.SetAll(dup)
		}, errcode.RXDupKey)
		if got := list.IndexOf(rx.Untracked(), 0); got != 0 {
			t.Fatalf("list corrupted after dup same-len SetAll: IndexOf(0)=%d, want 0", got)
		}
		if got := list.PeekLen(); got != n {
			t.Fatalf("list len corrupted after dup same-len SetAll: got %d, want %d", got, n)
		}
	}

	// Shrink then expand back: surviving row 0 keeps its live signal and updates cleanly.
	list.SetAll([]listItem{{ID: 0, Label: "shrunk"}, {ID: 9999, Label: "new"}})
	if got := row0.Peek().Label; got != "shrunk" {
		t.Fatalf("surviving row0.Peek().Label = %q, want shrunk", got)
	}
	if list.PeekLen() != 2 {
		t.Fatalf("shrunk PeekLen = %d, want 2", list.PeekLen())
	}
	list.SetAll(desc)
	if got := list.PeekLen(); got != n {
		t.Fatalf("re-expanded PeekLen = %d, want %d", got, n)
	}
	if got := row0.Peek().Label; got != "same" {
		t.Fatalf("re-expanded row0.Peek().Label = %q, want same", got)
	}
}
