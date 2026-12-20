package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Issue #28 UI-01: keys of a defined type (type UserID int) must keep their row
// identity through h.For and h.ForSlice in every build, not fall back to
// positional keys or panic.

type issue28UserID int

type issue28SKU string

func TestBugfixIssue28DefinedKeyTypesKeepRowIdentity(t *testing.T) {
	ids := []issue28UserID{5, 9, 2}
	sig := rx.NewEqual(ids, nil)
	node := h.ForSlice(sig.Get,
		func(v issue28UserID) issue28UserID { return v },
		func(a, b issue28UserID) bool { return a == b },
		func(_ context.Context, _ rx.Read[issue28UserID], _ rx.Read[int]) h.Node { return h.T("row") },
	).(*view.ForNode)

	first := node.Rows(rx.Untracked())
	if len(first) != 3 {
		t.Fatalf("got %d rows, want 3", len(first))
	}
	keyOf := map[issue28UserID]string{}
	seen := map[string]bool{}
	for i, r := range first {
		if r.Key == "" {
			t.Fatalf("row %d has empty key", i)
		}
		if seen[r.Key] {
			t.Fatalf("row %d key %q duplicates another row", i, r.Key)
		}
		seen[r.Key] = true
		keyOf[ids[i]] = r.Key
	}

	// Reorder: the key of each value must follow the value, not the position.
	sig.Set([]issue28UserID{2, 5, 9})
	second := node.Rows(rx.Untracked())
	if len(second) != 3 {
		t.Fatalf("after reorder got %d rows, want 3", len(second))
	}
	for i, want := range []issue28UserID{2, 5, 9} {
		if got := second[i].Key; got != keyOf[want] {
			t.Fatalf("after reorder row %d for %d got key %q, want %q", i, want, got, keyOf[want])
		}
	}
}

func TestBugfixIssue28DefinedStringKeyForCursor(t *testing.T) {
	list := rx.NewKeyedList([]issue28SKU{"a-1", "b-2"}, func(s issue28SKU) issue28SKU { return s })
	node := h.For(list, func(_ context.Context, _ rx.Read[issue28SKU], _ rx.Read[int]) h.Node {
		return h.T("row")
	}).(*view.ForNode)

	rows := node.Rows(rx.Untracked())
	cur := node.RowsFast(rx.Untracked())
	if cur.Len() != len(rows) {
		t.Fatalf("cursor len %d, want %d", cur.Len(), len(rows))
	}
	for i := range rows {
		if got := cur.Key(i); got != rows[i].Key {
			t.Fatalf("cursor key %d got %q, want %q", i, got, rows[i].Key)
		}
	}
	if rows[0].Key == rows[1].Key || rows[0].Key == "" {
		t.Fatalf("keys not distinct and non-empty: %+v", rows)
	}
}
