package rx

import (
	"cmp"
	"context"
	"slices"
	"testing"
)

type mergeTestRow struct {
	ID     int
	Score  int
	Active bool
	Tag    string
}

func expectedStableKeys(src *KeyedList[int, mergeTestRow], filter func(mergeTestRow) bool, cmpFn func(a, b mergeTestRow) int) []int {
	all := src.PeekAll()
	var filtered []mergeTestRow
	for _, r := range all {
		if filter == nil || filter(r) {
			filtered = append(filtered, r)
		}
	}
	slices.SortStableFunc(filtered, cmpFn)
	out := make([]int, len(filtered))
	for i, r := range filtered {
		out[i] = r.ID
	}
	return out
}

// TestMergeDirtyFromSourceStabilityExhaustive verifies mergeDirtyFromSource produces
// the exact same key sequence and row values as slices.SortStableFunc across duplicates,
// all-moved, none-moved, k=1, filter-active (enter/leave), removes, and appends.
func TestMergeDirtyFromSourceStabilityExhaustive(t *testing.T) {
	t.Parallel()

	cmpScore := func(a, b mergeTestRow) int {
		return cmp.Compare(a.Score, b.Score)
	}
	onlyActive := func(r mergeTestRow) bool { return r.Active }

	cases := []struct {
		name   string
		n      int
		filter func(mergeTestRow) bool
		init   func(i int) mergeTestRow
		mutate func(src *KeyedList[int, mergeTestRow]) []int
	}{
		{
			name: "none_moved_empty_dirty",
			n:    200,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: (i * 31) % 17, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				return nil
			},
		},
		{
			name: "none_moved_inplace_tag_change",
			n:    200,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: (i * 31) % 17, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				var dirty []int
				for i := 1; i <= 40; i++ {
					id := i * 5
					src.UpdateKey(id, func(r *mergeTestRow) { r.Tag = "same-score" })
					dirty = append(dirty, id)
				}
				return dirty
			},
		},
		{
			name: "k1_single_move_with_duplicates",
			n:    200,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: i % 5, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				// Move ID 100 (source index 99) into Score=2 tie group; must land strictly
				// between source indices <99 and >99 with Score=2.
				src.UpdateKey(100, func(r *mergeTestRow) { r.Score = 2; r.Tag = "moved" })
				return []int{100}
			},
		},
		{
			name: "all_moved_all_duplicates",
			n:    150,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: 150 - i, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				dirty := make([]int, 0, 150)
				for i := 150; i >= 1; i-- {
					src.UpdateKey(i, func(r *mergeTestRow) { r.Score = 7; r.Tag = "tied" })
					dirty = append(dirty, i)
				}
				return dirty
			},
		},
		{
			name: "all_moved_pseudorandom_dups",
			n:    300,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: i % 11, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				dirty := make([]int, 0, 300)
				for i := 1; i <= 300; i++ {
					nextScore := ((i * 7919) + 13) % 9
					src.UpdateKey(i, func(r *mergeTestRow) { r.Score = nextScore; r.Tag = "all" })
					dirty = append(dirty, i)
				}
				return dirty
			},
		},
		{
			name: "gallop_regime_300_of_5000_dups",
			n:    5000,
			init: func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: (i * 48271) % 37, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				dirty := make([]int, 0, 300)
				for j := range 300 {
					id := 1 + (j*17)%5000
					nextScore := (j * 29) % 37
					src.UpdateKey(id, func(r *mergeTestRow) { r.Score = nextScore; r.Tag = "gallop" })
					dirty = append(dirty, id)
				}
				return dirty
			},
		},
		{
			name:   "filter_active_enter_leave_move_remove_append",
			n:      600,
			filter: onlyActive,
			init: func(i int) mergeTestRow {
				return mergeTestRow{ID: i + 1, Score: (i * 19) % 13, Active: i%2 == 0}
			},
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				var dirty []int
				// Leave filter
				for i := 1; i <= 60; i += 2 {
					src.UpdateKey(i, func(r *mergeTestRow) { r.Active = false })
					dirty = append(dirty, i)
				}
				// Enter filter with duplicate scores
				for i := 2; i <= 80; i += 2 {
					s := i % 13
					src.UpdateKey(i, func(r *mergeTestRow) { r.Active = true; r.Score = s; r.Tag = "enter" })
					dirty = append(dirty, i)
				}
				// Move within filter
				for i := 101; i <= 200; i += 2 {
					s := (i * 7) % 13
					src.UpdateKey(i, func(r *mergeTestRow) { r.Score = s; r.Tag = "moved" })
					dirty = append(dirty, i)
				}
				// Remove from source
				for i := 251; i <= 265; i++ {
					src.RemoveKey(i)
					dirty = append(dirty, i)
				}
				// Append new rows (some active, some inactive)
				for i := 601; i <= 620; i++ {
					src.Append(mergeTestRow{ID: i, Score: i % 13, Active: i%3 != 0, Tag: "appended"})
					dirty = append(dirty, i)
				}
				return dirty
			},
		},
		{
			name:   "filter_all_evicted_to_empty",
			n:      100,
			filter: onlyActive,
			init:   func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: i % 5, Active: true} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				dirty := make([]int, 0, 100)
				for i := 1; i <= 100; i++ {
					src.UpdateKey(i, func(r *mergeTestRow) { r.Active = false })
					dirty = append(dirty, i)
				}
				return dirty
			},
		},
		{
			name:   "filter_empty_to_populated",
			n:      100,
			filter: onlyActive,
			init:   func(i int) mergeTestRow { return mergeTestRow{ID: i + 1, Score: (100 - i) % 7, Active: false} },
			mutate: func(src *KeyedList[int, mergeTestRow]) []int {
				dirty := make([]int, 0, 50)
				for i := 1; i <= 100; i += 2 {
					src.UpdateKey(i, func(r *mergeTestRow) { r.Active = true; r.Tag = "entered" })
					dirty = append(dirty, i)
				}
				return dirty
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			items := make([]mergeTestRow, tc.n)
			for i := range tc.n {
				items[i] = tc.init(i)
			}
			src := NewKeyedList(items, func(r mergeTestRow) int { return r.ID })

			// Build initial sorted derived list via setAllFromIndexed.
			derived := NewKeyedListEqual[int, mergeTestRow](nil, src.keyFn, src.eq)
			var scratch derivedScratch[int, mergeTestRow]
			defer scratch.dispose()

			srcRows, _ := src.snapshotRows(nil, 0, false)
			var idx []int
			for i, r := range srcRows {
				if tc.filter == nil || tc.filter(r.val.Peek()) {
					idx = append(idx, i)
				}
			}
			sortIndicesStable(srcRows, idx, nil, cmpScore)
			derived.setAllFromIndexed(src, srcRows, idx, false)

			// Mutate source and apply mergeDirtyFromSource directly.
			dirty := tc.mutate(src)
			mergeDirtyFromSource[int, mergeTestRow, struct{}](
				derived,
				src,
				dirty,
				tc.filter,
				nil,
				struct{}{},
				cmpScore,
				&scratch,
				false,
			)

			gotKeys := derived.Keys(Untracked())
			wantKeys := expectedStableKeys(src, tc.filter, cmpScore)
			if !slices.Equal(gotKeys, wantKeys) {
				t.Fatalf("got keys %v (len %d), want %v (len %d)", gotKeys[:min(len(gotKeys), 20)], len(gotKeys), wantKeys[:min(len(wantKeys), 20)], len(wantKeys))
			}

			// Verify every row's value and byKey/indexVal invariant match source.
			for pos, k := range gotKeys {
				wantRow, ok := src.PeekKey(k)
				if !ok {
					t.Fatalf("key %d missing in source", k)
				}
				gotRow, ok := derived.PeekAt(pos)
				if !ok || gotRow != wantRow {
					t.Fatalf("pos %d: got %+v (ok=%v), want %+v", pos, gotRow, ok, wantRow)
				}
				if gotIdx := derived.IndexOf(Untracked(), k); gotIdx != pos {
					t.Fatalf("IndexOf(%d): got %d, want %d", k, gotIdx, pos)
				}
			}
		})
	}
}

// TestDerivedListDisposeReleasesRowPool verifies that disposing a DerivedList's owner
// releases pooled rows and scratch buffers so no memory is retained after disposal.
func TestDerivedListDisposeReleasesRowPool(t *testing.T) {
	t.Parallel()

	ctx, owner := NewRootContext(context.Background())
	items := make([]mergeTestRow, 500)
	for i := range items {
		items[i] = mergeTestRow{ID: i + 1, Score: i, Active: i < 50}
	}
	src := NewKeyedList(items, func(r mergeTestRow) int { return r.ID })
	activeOnly := New(false)

	derived := NewDerivedList(ctx, src, DerivedListOptions[mergeTestRow]{
		Deps:    func(tr *Track) { _ = activeOnly.Get(tr) },
		Filter:  func(r mergeTestRow) bool { return !activeOnly.Peek() || r.Active },
		Compare: func(a, b mergeTestRow) int { return cmp.Compare(a.Score, b.Score) },
	})
	if got := derived.PeekLen(); got != 500 {
		t.Fatalf("got initial len %d, want 500", got)
	}

	// Narrow filter: 450 unexposed rows move into derived.rowPool.
	activeOnly.Set(true)
	derived.mu.RLock()
	poolBeforeDispose := len(derived.rowPool)
	derived.mu.RUnlock()
	if poolBeforeDispose != 450 {
		t.Fatalf("got rowPool len %d after narrowing filter, want 450", poolBeforeDispose)
	}

	owner.Dispose()
	derived.mu.RLock()
	poolAfterDispose := len(derived.rowPool)
	scratchAfterDispose := len(derived.updatesScratch)
	derived.mu.RUnlock()
	if poolAfterDispose != 0 || scratchAfterDispose != 0 {
		t.Fatalf("got post-dispose pool=%d scratch=%d, want 0, 0", poolAfterDispose, scratchAfterDispose)
	}
}
