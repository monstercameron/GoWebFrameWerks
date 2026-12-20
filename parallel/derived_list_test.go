package parallel

import (
	"cmp"
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type derivedRow struct {
	ID    int
	Label string
	Score int
}

// waitForDerived runs the bubble until cond holds. It must be called inside a
// synctest bubble: synctest.Wait returns once every bubble goroutine is durably
// blocked, so each round sees all work that can finish without advancing time.
func waitForDerived(t *testing.T, cond func() bool) {
	t.Helper()
	for range 100 {
		if cond() {
			return
		}
		synctest.Wait()
	}
	t.Fatal("timed out waiting for derived list condition")
}

func TestDeriveListFilterSortAndDepsFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		src := rx.NewKeyedList[int, derivedRow]([]derivedRow{
			{ID: 1, Label: "alpha", Score: 10},
			{ID: 2, Label: "beta", Score: 50},
			{ID: 3, Label: "gamma", Score: 30},
			{ID: 4, Label: "delta", Score: 70},
		}, func(r derivedRow) int { return r.ID })

		minScore := rx.New(25)

		derived, pending := DeriveList(ctx, src, DerivedListOptions[int, derivedRow]{
			Key: func(r derivedRow) int { return r.ID },
			Filter: func(r derivedRow) bool {
				return r.Score >= minScore.Peek()
			},
			Compare: func(a, b derivedRow) int {
				return cmp.Compare(b.Score, a.Score) // descending
			},
			Deps: func(tr *rx.Track) {
				_ = minScore.Get(tr)
			},
		})

		// Wait for initial async derivation: [delta(70), beta(50), gamma(30)].
		waitForDerived(t, func() bool {
			return !pending.Peek() && derived.PeekLen() == 3
		})
		got := derived.PeekAll()
		if got[0].ID != 4 || got[1].ID != 2 || got[2].ID != 3 {
			t.Fatalf("initial derived = %+v, want IDs [4 2 3]", got)
		}

		// Update Dep signal -> triggers immediate rebuild with minScore=60: [delta(70)].
		minScore.Set(60)
		waitForDerived(t, func() bool {
			return !pending.Peek() && derived.PeekLen() == 1
		})
		if got := derived.PeekAll(); got[0].ID != 4 {
			t.Fatalf("after minScore=60 derived = %+v, want [4]", got)
		}

		// Mutate source -> ContentVersion triggers rebuild: [epsilon(90), delta(70)].
		src.Append(derivedRow{ID: 5, Label: "epsilon", Score: 90})
		waitForDerived(t, func() bool {
			return !pending.Peek() && derived.PeekLen() == 2
		})
		got = derived.PeekAll()
		if got[0].ID != 5 || got[1].ID != 4 {
			t.Fatalf("after append derived = %+v, want IDs [5 4]", got)
		}
	})
}

func TestDeriveListPoolStaleResultCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		reg := NewRegistry()
		firstStarted := make(chan struct{}, 1)
		releaseFirst := make(chan struct{})
		var callNum atomic.Int32

		Define[[]derivedRow, []derivedRow](reg, "rows.derive", func(_ context.Context, rows []derivedRow) ([]derivedRow, error) {
			n := callNum.Add(1)
			// Deliberately stall the first run so the second run finishes first.
			if n == 1 {
				select {
				case firstStarted <- struct{}{}:
				default:
				}
				<-releaseFirst
			}
			out := make([]derivedRow, len(rows))
			copy(out, rows)
			slices.SortStableFunc(out, func(a, b derivedRow) int {
				return cmp.Compare(a.Score, b.Score)
			})
			return out, nil
		})

		pool := NewPool(reg, WithMaxWorkers(2))
		defer func() { _ = pool.Close() }()

		src := rx.NewKeyedList[int, derivedRow]([]derivedRow{
			{ID: 1, Label: "stale", Score: 100},
		}, func(r derivedRow) int { return r.ID })

		derived, pending := DeriveList(ctx, src, DerivedListOptions[int, derivedRow]{
			Pool:     pool,
			TaskName: "rows.derive",
			Key:      func(r derivedRow) int { return r.ID },
		})

		// Ensure run #1 is actively blocked inside the worker.
		select {
		case <-firstStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("run #1 did not start")
		}

		// Trigger run #2 which finishes immediately with newer data.
		src.SetAll([]derivedRow{
			{ID: 2, Label: "fresh-b", Score: 20},
			{ID: 3, Label: "fresh-a", Score: 10},
		})

		waitForDerived(t, func() bool {
			return !pending.Peek() && derived.PeekLen() == 2
		})
		got := derived.PeekAll()
		if got[0].ID != 3 || got[1].ID != 2 {
			t.Fatalf("after run #2 derived = %+v, want [3 2]", got)
		}

		// Now unblock stale run #1 — it MUST NOT overwrite run #2's result.
		close(releaseFirst)
		synctest.Wait()

		got = derived.PeekAll()
		if len(got) != 2 || got[0].ID != 3 || got[1].ID != 2 {
			t.Fatalf("stale run #1 overwrote derived list: got %+v, want [3 2]", got)
		}
	})
}

func TestDeriveListOwnerCleanupStopsUpdates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		src := rx.NewKeyedList[int, derivedRow]([]derivedRow{
			{ID: 1, Label: "initial", Score: 10},
		}, func(r derivedRow) int { return r.ID })

		derived, pending := DeriveList(ctx, src, DerivedListOptions[int, derivedRow]{
			Key: func(r derivedRow) int { return r.ID },
		})

		waitForDerived(t, func() bool {
			return !pending.Peek() && derived.PeekLen() == 1
		})

		owner.Dispose()
		if pending.Peek() {
			t.Fatal("expected pending=false after owner disposal")
		}

		// Mutating src after disposal must not update derived.
		src.Append(derivedRow{ID: 2, Label: "after-dispose", Score: 20})
		synctest.Wait()
		if derived.PeekLen() != 1 {
			t.Fatalf("derived updated after owner.Dispose(): len = %d, want 1", derived.PeekLen())
		}
	})
}
