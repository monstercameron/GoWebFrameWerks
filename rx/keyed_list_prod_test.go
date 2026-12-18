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
