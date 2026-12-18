package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type listItem struct {
	ID    int
	Label string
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
			_, _ = list.GetKey(tr, id)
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

	// Cover All, At, Set, GetKey, RowsSnapshot, Insert, UpdateByKey, RemoveByKey
	all := list.All(rx.Untracked())
	if len(all) != 2 {
		t.Fatalf("All len got %d, want 2", len(all))
	}
	if it, ok := list.At(rx.Untracked(), 0); !ok || it.ID != 1 {
		t.Fatalf("At(0) got (%v, %v), want ID=1", it, ok)
	}
	if !list.Set(0, listItem{ID: 1, Label: "a-set"}) {
		t.Fatalf("Set(0) returned false")
	}
	if it, ok := list.GetKey(rx.Untracked(), 1); !ok || it.Label != "a-set" {
		t.Fatalf("GetKey(1) got (%v, %v), want a-set", it, ok)
	}
	if snap := list.RowsSnapshot(rx.Untracked()); len(snap) != 2 || snap[0].Key != 1 {
		t.Fatalf("RowsSnapshot got len=%d", len(snap))
	}
	list.Insert(1, listItem{ID: 5, Label: "e"})
	list.UpdateByKey(5, func(it *listItem) { it.Label = "e2" })
	if rem, ok := list.RemoveByKey(5); !ok || rem.Label != "e2" {
		t.Fatalf("RemoveByKey(5) got (%v, %v), want e2", rem, ok)
	}

	list.Clear()
	if list.PeekLen() != 0 {
		t.Fatalf("after Clear, PeekLen got %d, want 0", list.PeekLen())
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
			it, _ := list.GetKey(tr, id)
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
