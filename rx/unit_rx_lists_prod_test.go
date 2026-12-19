//go:build production

package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestReconcileProductionDuplicateKeys(t *testing.T) {
	t.Parallel()

	t.Run("empty to populated deduplicates last-wins", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedList(nil, rxListRowKey)
		stats := rx.Reconcile(context.Background(), l, []rxListRow{
			{Key: "a", Val: 1},
			{Key: "b", Val: 2},
			{Key: "a", Val: 99},
		})
		if stats != (rx.ReconcileStats{Inserted: 2}) {
			t.Fatalf("stats got %+v, want Inserted=2", stats)
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"a", "b"})
		if got, _ := l.PeekKey("a"); got.Val != 99 {
			t.Fatalf("PeekKey(a).Val got %d, want 99", got.Val)
		}
	})

	t.Run("same-length duplicate falls through to general path", func(t *testing.T) {
		t.Parallel()
		l := rx.NewKeyedList([]rxListRow{
			{Key: "a", Val: 1},
			{Key: "b", Val: 2},
			{Key: "c", Val: 3},
		}, rxListRowKey)
		stats := rx.Reconcile(context.Background(), l, []rxListRow{
			{Key: "b", Val: 2},
			{Key: "a", Val: 10},
			{Key: "b", Val: 20},
		})
		if stats != (rx.ReconcileStats{Updated: 2, Removed: 1, Reordered: true}) {
			t.Fatalf("stats got %+v, want Updated=2 Removed=1 Reordered=true", stats)
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"b", "a"})
		if got, _ := l.PeekKey("b"); got.Val != 20 {
			t.Fatalf("PeekKey(b).Val got %d, want 20", got.Val)
		}
	})

	t.Run("general path duplicate reverts changed row to unchanged and dedupes new key", func(t *testing.T) {
		t.Parallel()
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)

		l := rx.NewKeyedList([]rxListRow{
			{Key: "a", Val: 1},
			{Key: "b", Val: 2},
		}, rxListRowKey)
		aRuns := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_, _ = l.GetKey(tr, "a")
			aRuns++
		})

		stats := rx.Reconcile(ctx, l, []rxListRow{
			{Key: "a", Val: 99},  // changed
			{Key: "c", Val: 3},   // new
			{Key: "a", Val: 1},   // reverted back to original!
			{Key: "c", Val: 30},  // new dup last-wins
			{Key: "b", Val: 2},   // unchanged
			{Key: "b", Val: 200}, // unchanged -> changed
		})
		if stats != (rx.ReconcileStats{Unchanged: 1, Updated: 1, Inserted: 1}) {
			t.Fatalf("stats got %+v, want Unchanged=1 Updated=1 Inserted=1", stats)
		}
		if aRuns != 1 {
			t.Fatalf("reverted key a notified watcher: runs got %d, want 1", aRuns)
		}
		assertKeyedListInvariants(t, l, rxListRowKey, []string{"a", "c", "b"})
		if got, _ := l.PeekKey("c"); got.Val != 30 {
			t.Fatalf("PeekKey(c).Val got %d, want 30", got.Val)
		}
		if got, _ := l.PeekKey("b"); got.Val != 200 {
			t.Fatalf("PeekKey(b).Val got %d, want 200", got.Val)
		}
	})
}

func TestKeyedListMutationsProductionDuplicates(t *testing.T) {
	t.Parallel()

	l := rx.NewKeyedList([]rxListRow{
		{Key: "a", Val: 1},
		{Key: "a", Val: 2},
	}, rxListRowKey)
	assertKeyedListInvariants(t, l, rxListRowKey, []string{"a"})
	if got, _ := l.PeekKey("a"); got.Val != 2 {
		t.Fatalf("initial dup last-wins got %d, want 2", got.Val)
	}

	l.Prepend(rxListRow{Key: "z", Val: 0}, rxListRow{Key: "a", Val: 9}, rxListRow{Key: "z", Val: 8})
	l.InsertAt(1, rxListRow{Key: "a", Val: 7})
	l.Append(rxListRow{Key: "a", Val: 6}, rxListRow{Key: "y", Val: 5}, rxListRow{Key: "y", Val: 4})
	assertKeyedListInvariants(t, l, rxListRowKey, []string{"z", "a", "y"})
	if got, _ := l.PeekKey("z"); got.Val != 0 {
		t.Fatalf("Prepend dup changed z: got %d, want 0", got.Val)
	}
	if got, _ := l.PeekKey("y"); got.Val != 5 {
		t.Fatalf("Append dup changed y: got %d, want 5", got.Val)
	}
}
