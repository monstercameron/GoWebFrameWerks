package rx_test

import (
	"fmt"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestRowsRangeSnapshotAllocationsScaleWithWindow guards issue #68: the cost of
// a window snapshot must depend on the window size, not on the row count.
func TestRowsRangeSnapshotAllocationsScaleWithWindow(t *testing.T) {
	const window = 12
	for _, n := range []int{1_000, 10_000, 100_000} {
		t.Run(fmt.Sprintf("rows=%d", n), func(t *testing.T) {
			items := make([]listItem, n)
			for i := range items {
				items[i] = listItem{ID: i}
			}
			list := rx.NewKeyedList(items, func(it listItem) int { return it.ID })
			tr := rx.Untracked()
			allocs := testing.AllocsPerRun(20, func() {
				rows := list.RowsRangeSnapshot(tr, n/2, n/2+window)
				if len(rows) != window {
					t.Fatalf("got %d rows, want %d", len(rows), window)
				}
			})
			if allocs > 2 {
				t.Fatalf("got %v allocs per window snapshot, want <= 2 for %d rows", allocs, n)
			}
		})
	}
}

// TestRowsRangeSnapshotKeysSurviveMutation checks that a window snapshot taken
// before structural edits still resolves to the right keys and indices after
// insert, remove and move operations.
func TestRowsRangeSnapshotKeysSurviveMutation(t *testing.T) {
	items := make([]listItem, 50)
	for i := range items {
		items[i] = listItem{ID: i}
	}
	list := rx.NewKeyedList(items, func(it listItem) int { return it.ID })

	tests := []struct {
		name   string
		mutate func()
	}{
		{name: "insert at front", mutate: func() { list.InsertAt(0, listItem{ID: 1000}) }},
		{name: "remove row in window", mutate: func() { list.RemoveKey(15) }},
		{name: "move row out of window", mutate: func() { list.MoveKey(20, 0) }},
		{name: "append", mutate: func() { list.Append(listItem{ID: 2000}) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := list.RowsRangeSnapshot(rx.Untracked(), 10, 22)
			tc.mutate()
			for _, row := range rows {
				want := list.IndexOf(rx.Untracked(), row.Key)
				if want < 0 {
					continue // row was removed; its last index is no longer meaningful
				}
				if got := row.Index.Get(rx.Untracked()); got != want {
					t.Fatalf("got index %d for key %d, want %d", got, row.Key, want)
				}
			}
			fresh := list.RowsRangeSnapshot(rx.Untracked(), 10, 22)
			for i, row := range fresh {
				want, ok := list.PeekAt(10 + i)
				if !ok || want.ID != row.Key {
					t.Fatalf("got key %d at window slot %d, want %d", row.Key, i, want.ID)
				}
			}
		})
	}
}
