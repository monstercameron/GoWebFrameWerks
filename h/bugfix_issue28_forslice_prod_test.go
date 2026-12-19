//go:build production

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue28ForSliceProdDuplicateLastWins pins the spec.md contract
// "dedupe (last-wins) in prod" for h.ForSlice: the first position of the key
// is kept, the value of the last occurrence is rendered (same as rx.KeyedList).
func TestBugfixIssue28ForSliceProdDuplicateLastWins(t *testing.T) {
	type row struct {
		ID  int
		Val string
	}
	cases := []struct {
		name string
		in   []row
		want []string
	}{
		{
			name: "adjacent_duplicate",
			in:   []row{{1, "A1"}, {1, "A2"}, {2, "B"}},
			want: []string{"A2", "B"},
		},
		{
			name: "duplicate_after_other_rows",
			in:   []row{{1, "A1"}, {2, "B1"}, {1, "A2"}},
			want: []string{"A2", "B1"},
		},
		{
			name: "triple_duplicate",
			in:   []row{{3, "C1"}, {3, "C2"}, {3, "C3"}},
			want: []string{"C3"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sig := rx.NewEqual(tc.in, nil)
			node := h.ForSlice(sig.Get, func(r row) int { return r.ID }, func(a, b row) bool { return a == b },
				func(_ context.Context, it rx.Read[row], _ rx.Read[int]) h.Node {
					return h.T(it.Peek().Val)
				}).(*view.ForNode)
			rows := node.Rows(rx.Untracked())
			if len(rows) != len(tc.want) {
				t.Fatalf("got %d rows, want %d", len(rows), len(tc.want))
			}
			for i := range rows {
				got := rows[i].Render(context.Background()).(view.TextNode).Content
				if got != tc.want[i] {
					t.Fatalf("row %d: got %q, want %q", i, got, tc.want[i])
				}
			}
		})
	}
}
