package virtual

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestListWindowKeysStayCorrectWhileScrolledAndMutated guards issue #68: the
// visible window is read as a range, so keys must match list positions at a
// deep scroll offset, both before and after structural edits.
func TestListWindowKeysStayCorrectWhileScrolledAndMutated(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	const n = 100_000
	list := rx.NewKeyedList(makeItems(n), func(v int) int { return v })
	st := newListState(ctx, list, Options{
		ItemHeight:     40,
		Overscan:       3,
		ViewportHeight: 480,
	})

	check := func(t *testing.T, wantLen int) {
		t.Helper()
		r := st.rangeAt(rx.Untracked())
		rows := list.RowsRangeSnapshot(rx.Untracked(), r.Start, r.End)
		if len(rows) != r.End-r.Start || len(rows) > 12+2*3 {
			t.Fatalf("got %d rows for range [%d:%d], want the visible window plus overscan", len(rows), r.Start, r.End)
		}
		for i, row := range rows {
			pos := r.Start + i
			item, ok := list.PeekAt(pos)
			if !ok || item != row.Key {
				t.Fatalf("got key %d at position %d (ok=%v), want %d", row.Key, pos, ok, item)
			}
			if got := row.Index.Get(rx.Untracked()); got != pos {
				t.Fatalf("got index %d for key %d, want %d", got, row.Key, pos)
			}
		}
		if got := list.PeekLen(); got != wantLen {
			t.Fatalf("got len %d, want %d", got, wantLen)
		}
	}

	st.scrollTop.Set(1_200_000)
	check(t, n)

	list.InsertAt(0, -1)
	list.RemoveKey(50_000)
	list.MoveKey(60_000, 1_000)
	check(t, n)
}
