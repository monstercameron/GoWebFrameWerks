package virtual

import (
	"context"
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestEmptyListOffsetForIndex(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	modes := []struct {
		name         string
		itemHeightFn func(int) float64
	}{
		{
			name:         "fixed_height",
			itemHeightFn: nil,
		},
		{
			name: "variable_height",
			itemHeightFn: func(index int) float64 {
				return 40
			},
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			emptyList := rx.NewKeyedList([]int(nil), func(v int) int { return v })
			st := newListState(ctx, emptyList, Options{
				ItemHeight:     40,
				ViewportHeight: 200,
				Overscan:       2,
				ItemHeightFn:   mode.itemHeightFn,
			})

			cases := []struct {
				name  string
				index int
				want  float64
			}{
				{name: "negative_index", index: -5, want: 0},
				{name: "minus_one", index: -1, want: 0},
				{name: "zero", index: 0, want: 0},
				{name: "one_out_of_range", index: 1, want: 0},
				{name: "large_out_of_range", index: 250, want: 0},
			}
			for _, tc := range cases {
				t.Run("empty_"+tc.name, func(t *testing.T) {
					if got := st.offsetForIndex(tc.index); got != tc.want {
						t.Errorf("offsetForIndex(%d) on empty list: got %v, want %v", tc.index, got, tc.want)
					}
				})
			}

			// Populate list, verify clamping, then empty it dynamically and re-check.
			emptyList.SetAll([]int{10, 20, 30})
			populatedCases := []struct {
				name  string
				index int
				want  float64
			}{
				{name: "negative", index: -2, want: 0},
				{name: "first", index: 0, want: 0},
				{name: "middle", index: 1, want: 40},
				{name: "last", index: 2, want: 80},
				{name: "past_end", index: 10, want: 80},
			}
			for _, tc := range populatedCases {
				t.Run("populated_"+tc.name, func(t *testing.T) {
					if got := st.offsetForIndex(tc.index); got != tc.want {
						t.Errorf("offsetForIndex(%d) on 3-item list: got %v, want %v", tc.index, got, tc.want)
					}
				})
			}

			emptyList.Clear()
			for _, idx := range []int{-3, 0, 1, 50} {
				if got := st.offsetForIndex(idx); got != 0 {
					t.Errorf("offsetForIndex(%d) after emptying list: got %v, want 0", idx, got)
				}
			}
		})
	}
}

func TestEmptyListScrollControllerAndWindow(t *testing.T) {
	modes := []struct {
		name         string
		itemHeightFn func(int) float64
	}{
		{name: "fixed_height", itemHeightFn: nil},
		{name: "variable_height", itemHeightFn: func(int) float64 { return 48 }},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)

			list := rx.NewKeyedList([]int(nil), func(v int) int { return v })
			ctrl := NewScrollController()
			node := List(
				ctx,
				list,
				Options{
					ItemHeight:     48,
					ViewportHeight: 240,
					Overscan:       2,
					Height:         css.Px(240),
					ItemHeightFn:   mode.itemHeightFn,
					Controller:     ctrl,
				},
				func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
					return h.Div(h.Int(item.Peek()))
				},
			)
			tree := inspectListTree(t, node)

			// Exercise ScrollToIndex across negative, zero, and out-of-range indices on an empty list.
			for _, idx := range []int{-10, -1, 0, 1, 500} {
				ctrl.ScrollToIndex(idx)
				if got := tree.totalVar.Eval(rx.Untracked()); got != "0px" {
					t.Errorf("after ScrollToIndex(%d) on empty list, --fw-virt-total: got %q, want %q", idx, got, "0px")
				}
				if got := tree.offsetVar.Eval(rx.Untracked()); got != "0px" {
					t.Errorf("after ScrollToIndex(%d) on empty list, --fw-virt-offset: got %q, want %q", idx, got, "0px")
				}
				if rows := tree.forNode.Rows(rx.Untracked()); len(rows) != 0 {
					t.Errorf("after ScrollToIndex(%d) on empty list, visible rows: got %d, want 0", idx, len(rows))
				}
			}

			// Because ScrollToIndex(500) on an empty list resolved to offset 0 (not 500*48),
			// populating items afterward must render from index 0 with offset 0px.
			list.SetAll(makeItems(100))
			if got := tree.offsetVar.Eval(rx.Untracked()); got != "0px" {
				t.Errorf("after populating list following empty ScrollToIndex(500), --fw-virt-offset: got %q, want %q", got, "0px")
			}
			if got := tree.totalVar.Eval(rx.Untracked()); got != "4800px" {
				t.Errorf("after populating 100 items, --fw-virt-total: got %q, want %q", got, "4800px")
			}
			rows := tree.forNode.Rows(rx.Untracked())
			if len(rows) == 0 || rows[0].Key != "0" {
				t.Errorf("expected populated list to start at key %q, got len=%d first=%+v", "0", len(rows), rows)
			}

			// Also verify ScrollToOffset edge inputs on an empty list remain safe.
			list.Clear()
			for _, off := range []float64{-100, 0, 9999, math.NaN(), math.Inf(1)} {
				ctrl.ScrollToOffset(off)
				if got := tree.offsetVar.Eval(rx.Untracked()); got != "0px" {
					t.Errorf("after ScrollToOffset(%v) on empty list, --fw-virt-offset: got %q, want %q", off, got, "0px")
				}
			}
			ctrl.ScrollToTop()
			if rows := tree.forNode.Rows(rx.Untracked()); len(rows) != 0 {
				t.Errorf("after ScrollToTop on empty list, visible rows: got %d, want 0", len(rows))
			}
		})
	}
}

func TestEmptyListWindowComputation(t *testing.T) {
	scrollCases := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		overscan       int
	}{
		{name: "zero_scroll", scrollTop: 0, viewportHeight: 400, overscan: 5},
		{name: "positive_scroll_out_of_range", scrollTop: 5000, viewportHeight: 400, overscan: 5},
		{name: "negative_scroll_and_overscan", scrollTop: -100, viewportHeight: -50, overscan: -2},
		{name: "nan_scroll", scrollTop: math.NaN(), viewportHeight: 400, overscan: 2},
		{name: "inf_scroll", scrollTop: math.Inf(1), viewportHeight: 400, overscan: 2},
	}

	want := Range{}
	for _, tc := range scrollCases {
		t.Run("fixed_"+tc.name, func(t *testing.T) {
			if got := ComputeRange(tc.scrollTop, tc.viewportHeight, 48, 0, tc.overscan); got != want {
				t.Errorf("ComputeRange empty list: got %+v, want %+v", got, want)
			}
		})
		t.Run("variable_zero_offsets_"+tc.name, func(t *testing.T) {
			if got := ComputeVariableRange(tc.scrollTop, tc.viewportHeight, []float64{0}, tc.overscan); got != want {
				t.Errorf("ComputeVariableRange([]float64{0}): got %+v, want %+v", got, want)
			}
		})
		t.Run("variable_nil_offsets_"+tc.name, func(t *testing.T) {
			if got := ComputeVariableRange(tc.scrollTop, tc.viewportHeight, nil, tc.overscan); got != want {
				t.Errorf("ComputeVariableRange(nil): got %+v, want %+v", got, want)
			}
		})
	}
}
