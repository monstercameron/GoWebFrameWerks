//go:build production

package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestKeyedListSetAllProductionDuplicateKeys(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "init-1"},
		{ID: 2, Label: "init-2"},
	}, func(it listItem) int { return it.ID })

	row1, _, ok := list.RowRead(1)
	if !ok {
		t.Fatalf("RowRead(1) returned false")
	}
	var watchedLabel string
	var watchedLen int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchedLabel = row1.Get(tr).Label
		// Calling PeekLen() acquires l.mu.RLock() indirectly if PeekAll/etc. is used;
		// call PeekAll() to assert l.mu is unlocked when row1.val.Set() fires!
		watchedLen = len(list.PeekAll())
	})

	// Case 1: Existing key 1 appears unchanged at idx=0 (NOT added to updates on first sight),
	// followed by new keys 3, 4, and duplicate existing key 1 with new label "dup-1-win",
	// plus duplicate new key 3 with "dup-3-win".
	// Previously dupIdx=2 >= len(updates) or dupIdx indexed updates out-of-bounds, and called
	// .Set() while holding l.mu.Lock() (deadlocking watchers that read list).
	list.SetAll([]listItem{
		{ID: 1, Label: "init-1"},
		{ID: 3, Label: "first-3"},
		{ID: 4, Label: "only-4"},
		{ID: 1, Label: "dup-1-win"},
		{ID: 3, Label: "dup-3-win"},
	})

	if watchedLabel != "dup-1-win" {
		t.Fatalf("watchedLabel = %q, want \"dup-1-win\"", watchedLabel)
	}
	if watchedLen != 3 {
		t.Fatalf("watchedLen = %d, want 3", watchedLen)
	}
	if it3, ok := list.PeekKey(3); !ok || it3.Label != "dup-3-win" {
		t.Fatalf("PeekKey(3) = (%+v, %v), want dup-3-win", it3, ok)
	}

	// Case 2: Existing key 1 already in updates (index/value changed), then duplicated again.
	list.SetAll([]listItem{
		{ID: 4, Label: "only-4"},
		{ID: 1, Label: "first-update"},
		{ID: 1, Label: "last-update"},
	})
	if watchedLabel != "last-update" || watchedLen != 2 {
		t.Fatalf("after Case 2: watched=(%q, len=%d), want (\"last-update\", 2)", watchedLabel, watchedLen)
	}
}

func TestKeyedListSetKeyChangeProductionDup(t *testing.T) {
	t.Parallel()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one"},
		{ID: 2, Label: "two"},
	}, func(it listItem) int { return it.ID })

	orderBefore := list.OrderVersion(rx.Untracked())
	if list.Set(0, listItem{ID: 2, Label: "collide"}) {
		t.Fatalf("Set with colliding key returned true in production, want false")
	}
	if got := list.OrderVersion(rx.Untracked()); got != orderBefore {
		t.Fatalf("colliding Set bumped OrderVersion: got %d, want %d", got, orderBefore)
	}
	if it, ok := list.PeekKey(1); !ok || it.Label != "one" {
		t.Fatalf("key 1 corrupted: (%+v, %v)", it, ok)
	}
	if it, ok := list.PeekKey(2); !ok || it.Label != "two" {
		t.Fatalf("key 2 corrupted: (%+v, %v)", it, ok)
	}
}

func TestKeyedListAppendProductionAllDuplicatesNoBump(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one"},
	}, func(it listItem) int { return it.ID })

	contentRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = list.All(tr)
		contentRuns++
	})
	orderBefore := list.OrderVersion(rx.Untracked())

	list.Append(listItem{ID: 1, Label: "dup1"}, listItem{ID: 1, Label: "dup2"})

	if got := list.OrderVersion(rx.Untracked()); got != orderBefore {
		t.Fatalf("all-dup Append bumped OrderVersion: got %d, want %d", got, orderBefore)
	}
	if contentRuns != 1 {
		t.Fatalf("all-dup Append triggered content watch: runs=%d, want 1", contentRuns)
	}
}

func TestCompNodeExecutePanicUnlinksDepsProduction(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	sigA := rx.New(1)
	sigB := rx.New(1)
	shouldPanic := false
	runs := 0
	var leakedTrack *rx.Track

	rx.WatchSync(ctx, func(tr *rx.Track) {
		runs++
		leakedTrack = tr
		if shouldPanic {
			_ = sigB.Get(tr)
			panic("boom-in-prod-watch")
		}
		_ = sigA.Get(tr)
		_ = sigB.Get(tr)
	})
	if runs != 1 {
		t.Fatalf("initial runs = %d, want 1", runs)
	}

	shouldPanic = true
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		sigB.Set(2)
	}()
	if recovered != "boom-in-prod-watch" {
		t.Fatalf("recovered = %v, want boom-in-prod-watch", recovered)
	}
	if runs != 2 {
		t.Fatalf("runs after panicking run = %d, want 2", runs)
	}

	// sigA was NOT read on the panicking run, so defer unlinkUnusedDeps must have unlinked it!
	shouldPanic = false
	sigA.Set(99)
	if runs != 2 {
		t.Fatalf("sigA remained linked after panic in production: runs=%d, want 2", runs)
	}

	// Leaked Track from the panicking run must have been invalidated by defer c.gen++!
	sigC := rx.New(10)
	_ = sigC.Get(leakedTrack) // ignored in prod because gen mismatched
	sigC.Set(20)
	if runs != 2 {
		t.Fatalf("stale Track from panicking run still subscribed to sigC: runs=%d, want 2", runs)
	}
}
