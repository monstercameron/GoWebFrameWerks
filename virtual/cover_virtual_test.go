package virtual

import (
	"context"
	"math"
	"runtime"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCoverComputeRangeBoundaries(t *testing.T) {
	tests := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		itemHeight     float64
		totalCount     int
		overscan       int
		want           Range
	}{
		{
			name:           "zero items",
			scrollTop:      0,
			viewportHeight: 300,
			itemHeight:     40,
			totalCount:     0,
			overscan:       5,
			want:           Range{},
		},
		{
			name:           "one item fits in viewport",
			scrollTop:      0,
			viewportHeight: 300,
			itemHeight:     40,
			totalCount:     1,
			overscan:       10,
			want:           Range{Start: 0, End: 1, OffsetTop: 0, TotalHeight: 40},
		},
		{
			name:           "one item taller than viewport scrolled past end",
			scrollTop:      500,
			viewportHeight: 40,
			itemHeight:     100,
			totalCount:     1,
			overscan:       3,
			want:           Range{Start: 0, End: 1, OffsetTop: 0, TotalHeight: 100},
		},
		{
			name:           "negative nan inf scrollTop and viewportHeight clamp to zero",
			scrollTop:      math.NaN(),
			viewportHeight: math.Inf(-1),
			itemHeight:     25,
			totalCount:     10,
			overscan:       -4,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 250},
		},
		{
			name:           "inf scrollTop clamps to maxScroll",
			scrollTop:      math.Inf(1),
			viewportHeight: 100,
			itemHeight:     50,
			totalCount:     5,
			overscan:       0,
			want:           Range{Start: 0, End: 2, OffsetTop: 0, TotalHeight: 250},
		},
		{
			name:           "negative scrollTop and nan viewportHeight clamp to zero",
			scrollTop:      -100,
			viewportHeight: math.NaN(),
			itemHeight:     50,
			totalCount:     5,
			overscan:       -2,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 250},
		},
		{
			name:           "negative viewportHeight clamps to zero",
			scrollTop:      100,
			viewportHeight: -50,
			itemHeight:     50,
			totalCount:     10,
			overscan:       2,
			want:           Range{Start: 0, End: 4, OffsetTop: 0, TotalHeight: 500},
		},
		{
			name:           "overscan past end clamps cleanly",
			scrollTop:      400,
			viewportHeight: 100,
			itemHeight:     50,
			totalCount:     10,
			overscan:       50,
			want:           Range{Start: 0, End: 10, OffsetTop: 0, TotalHeight: 500},
		},
		{
			name:           "negative item height returns empty range",
			scrollTop:      0,
			viewportHeight: 200,
			itemHeight:     -10,
			totalCount:     5,
			overscan:       2,
			want:           Range{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeRange(tc.scrollTop, tc.viewportHeight, tc.itemHeight, tc.totalCount, tc.overscan)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCoverComputeVariableRangeAndOffsets(t *testing.T) {
	tests := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		offsets        []float64
		overscan       int
		want           Range
	}{
		{
			name:           "nil offsets",
			scrollTop:      0,
			viewportHeight: 100,
			offsets:        nil,
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "single zero offset (zero items)",
			scrollTop:      0,
			viewportHeight: 100,
			offsets:        []float64{0},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "one item with huge overscan",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, 60},
			overscan:       20,
			want:           Range{Start: 0, End: 1, OffsetTop: 0, TotalHeight: 60},
		},
		{
			name:           "total height zero",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, 0, 0},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "total height inf",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, math.Inf(1)},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "total height nan",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, math.NaN()},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "negative scrollTop and negative viewportHeight and negative overscan",
			scrollTop:      -50,
			viewportHeight: -100,
			offsets:        []float64{0, 30, 80, 150},
			overscan:       -5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 150},
		},
		{
			name:           "variable heights scroll past end clamps",
			scrollTop:      9999,
			viewportHeight: 60,
			offsets:        []float64{0, 20, 70, 100, 160},
			overscan:       1,
			want:           Range{Start: 2, End: 4, OffsetTop: 70, TotalHeight: 160},
		},
		{
			name:           "variable heights overscan past end",
			scrollTop:      20,
			viewportHeight: 80,
			offsets:        []float64{0, 20, 70, 100, 160},
			overscan:       10,
			want:           Range{Start: 0, End: 4, OffsetTop: 0, TotalHeight: 160},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeVariableRange(tc.scrollTop, tc.viewportHeight, tc.offsets, tc.overscan)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("buildVariableOffsets zero items and invalid fallback", func(t *testing.T) {
		if got := buildVariableOffsets(0, 40, func(int) float64 { return 10 }); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
		got := buildVariableOffsets(4, -5, func(i int) float64 {
			switch i {
			case 0:
				return 0
			case 1:
				return math.NaN()
			case 2:
				return math.Inf(1)
			default:
				return 35
			}
		})
		want := []float64{0, 0, 0, 0, 35}
		if len(got) != len(want) {
			t.Fatalf("got len %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("offsets[%d]: got %v, want %v", i, got[i], want[i])
			}
		}
	})
}

func TestCoverParsePxLength(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want float64
	}{
		{"empty", "", 0},
		{"too short", "px", 0},
		{"no px suffix", "200rem", 0},
		{"percent", "100%", 0},
		{"invalid number", "abcpx", 0},
		{"zero", "0px", 0},
		{"negative", "-120px", 0},
		{"nan", "NaNpx", 0},
		{"inf", "Infpx", 0},
		{"valid int", "480px", 480},
		{"valid float with spaces", "  320.5 px  ", 320.5},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parsePxLength(tc.in); got != tc.want {
				t.Fatalf("parsePxLength(%q): got %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestCoverScrollControllerAndListLifecycle(t *testing.T) {
	t.Run("nil and unbound controller are safe no-ops", func(t *testing.T) {
		var nilCtrl *ScrollController
		nilCtrl.bind(scrollTargets{})
		nilCtrl.unbind()
		nilCtrl.ScrollToOffset(100)
		nilCtrl.ScrollToTop()
		nilCtrl.ScrollToEnd()
		nilCtrl.ScrollToIndex(3)

		ctrl := NewScrollController()
		ctrl.ScrollToOffset(100)
		ctrl.ScrollToTop()
		ctrl.ScrollToIndex(3)
		ctrl.unbind()
	})

	t.Run("fixed list controller scroll clamping and owner cleanup", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		list := rx.NewKeyedList([]int{1, 2, 3, 4, 5, 6}, func(v int) int { return v })
		ctrl := NewScrollController()

		var scrollOffsets []float64
		st := newListState(ctx, list, Options{
			ItemHeight:     50,
			Overscan:       -1, // defaults to 5
			ViewportHeight: math.NaN(),
			Height:         css.Px(100),
			Controller:     ctrl,
		})
		if st.overscan != defaultOverscan {
			t.Fatalf("overscan: got %d, want %d", st.overscan, defaultOverscan)
		}
		if got := st.viewportHeight.Peek(); got != 100 {
			t.Fatalf("viewportHeight: got %v, want 100", got)
		}

		// Exercise List wiring with controller, Height, and ContainerItems.
		node := List(ctx, list, Options{
			ItemHeight:     50,
			Height:         css.Px(100),
			Controller:     ctrl,
			ContainerItems: []h.Item{h.ID("vlist")},
		}, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
			return h.Div(h.Text(func(tr *rx.Track) string {
				if item.Get(tr)%2 == 0 {
					return "even"
				}
				return "odd"
			}))
		})
		if node == nil {
			t.Fatal("List returned nil node")
		}

		// Verify ScrollToIndex clamps negative and out-of-range indices on fixed list.
		record := func(px float64) { scrollOffsets = append(scrollOffsets, px) }
		ctrl.bind(scrollTargets{offset: record, row: func(i int) { record(st.offsetForIndex(i)) }})
		ctrl.ScrollToIndex(-5)
		ctrl.ScrollToIndex(2)
		ctrl.ScrollToIndex(99)
		ctrl.ScrollToOffset(-20)
		ctrl.ScrollToOffset(math.Inf(1))
		ctrl.ScrollToTop()

		wantOffsets := []float64{0, 100, 250, 0, 0, 0}
		if len(scrollOffsets) != len(wantOffsets) {
			t.Fatalf("scrollOffsets len: got %d, want %d (%v)", len(scrollOffsets), len(wantOffsets), scrollOffsets)
		}
		for i, want := range wantOffsets {
			if scrollOffsets[i] != want {
				t.Errorf("scrollOffsets[%d]: got %v, want %v", i, scrollOffsets[i], want)
			}
		}

		// Dispose owner: controller must be unbound so later calls are no-ops.
		owner.Dispose()
		ctrl.ScrollToOffset(123)
		ctrl.ScrollToIndex(2)
	})

	t.Run("variable list controller and out-of-range ScrollToIndex", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		list := rx.NewKeyedList([]int{10, 20, 30, 40}, func(v int) int { return v })
		heights := []float64{20, 30, 50, 40}

		st := newListState(ctx, list, Options{
			ItemHeight: 10,
			ItemHeightFn: func(i int) float64 {
				return heights[i]
			},
			ViewportHeight: 60,
		})
		tests := []struct {
			name string
			idx  int
			want float64
		}{
			{"negative index", -1, 0},
			{"zero index", 0, 0},
			{"middle index", 2, 50},
			{"last index", 3, 100},
			{"past end clamps to last row", 99, 100},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := st.offsetForIndex(tc.idx); got != tc.want {
					t.Fatalf("offsetForIndex(%d): got %v, want %v", tc.idx, got, tc.want)
				}
			})
		}

		// Empty variable list returns 0 for any index.
		list.Clear()
		if got := st.offsetForIndex(5); got != 0 {
			t.Fatalf("empty variable offsetForIndex(5): got %v, want 0", got)
		}
	})

	t.Run("fixed list offsetForIndex when list is empty", func(t *testing.T) {
		list := rx.NewKeyedList([]int{}, func(v int) int { return v })
		st := newListState(context.Background(), list, Options{
			ItemHeight:     40,
			ViewportHeight: 200,
		})
		if got := st.offsetForIndex(5); got != 0 {
			t.Fatalf("empty fixed offsetForIndex(5): got %v, want 0", got)
		}
	})

	t.Run("List renders windowRows with nil TrackToken and handles nil args", func(t *testing.T) {
		if got := List[int, int](context.Background(), nil, Options{ItemHeight: 20}, nil); got == nil {
			t.Fatal("List(nil, nil) returned nil instead of h.None()")
		}

		list := rx.NewKeyedList([]int{1, 2, 3, 4}, func(v int) int { return v })
		ctrl := NewScrollController()
		elNode := List(context.Background(), list, Options{
			ItemHeight:     50,
			Overscan:       1,
			ViewportHeight: 100,
			Controller:     ctrl,
		}, func(_ context.Context, _ rx.Read[int], _ rx.Read[int]) h.Node {
			return h.Div()
		})
		// Scroll through controller without an owner context (exercises bind/scrollFn directly).
		ctrl.ScrollToOffset(math.NaN())
		ctrl.ScrollToOffset(50)
		ctrl.ScrollToIndex(2)

		el, ok := elNode.(*view.ElementNode)
		if !ok {
			t.Fatalf("got %T, want *view.ElementNode", elNode)
		}
		if el.Tag != "div" {
			t.Fatalf("container tag: got %q, want div", el.Tag)
		}
		var forNode *view.ForNode
		for _, it := range el.Items {
			switch v := it.(type) {
			case view.EventHandler:
				if v.Event == "scroll" && v.Fn != nil {
					v.Fn(view.EventData{})
				}
			case view.MountHook:
				if v.Fn != nil {
					v.Fn(context.Background(), nil)
				}
			case *view.ElementNode:
				for _, sit := range v.Items {
					if win, ok := sit.(*view.ElementNode); ok {
						for _, wit := range win.Items {
							if fn, ok := wit.(*view.ForNode); ok {
								forNode = fn
							}
						}
					}
				}
			}
		}
		if forNode == nil {
			t.Fatal("missing ForNode in rendered List tree")
		}
		rows := forNode.Rows(nil)
		if len(rows) == 0 {
			t.Fatal("expected non-empty rows from ForNode.Rows(nil)")
		}
		if rows[0].Render(context.Background()) == nil {
			t.Fatal("row Render returned nil")
		}
	})

	t.Run("observeTarget nil safety", func(t *testing.T) {
		if got := observeTarget(nil); got != nil {
			t.Fatalf("observeTarget(nil): got %v, want nil", got)
		}
		var ref h.ElRef
		// An unmounted ElRef has no js.Value, so js/wasm yields nil; native
		// returns the ref itself. See observeTarget in scroll_wasm.go and scroll_native.go.
		var want any = &ref
		if runtime.GOOS == "js" {
			want = nil
		}
		if got := observeTarget(&ref); got != want {
			t.Fatalf("observeTarget(&ref): got %v, want %v", got, want)
		}
		writeScrollTop(nil, 10)
	})
}

func TestCoverDataGridSelectionSortAndNilSafety(t *testing.T) {
	type item struct {
		ID   int
		Name string
		Rank int
	}

	cols := []Column[item]{
		{ID: "", Header: "Ignored"},
		{ID: "name", Header: "Name", Width: 100, Sortable: true, Compare: func(a, b item) int {
			switch {
			case a.Name < b.Name:
				return -1
			case a.Name > b.Name:
				return 1
			default:
				return 0
			}
		}},
		{ID: "rank", Header: "Rank", Width: 50, Sortable: true, Compare: func(a, b item) int {
			return a.Rank - b.Rank
		}},
		{ID: "static", Header: "Static", Width: 80, Sortable: false},
	}

	t.Run("nil DataGrid receiver methods", func(t *testing.T) {
		var dg *DataGrid[int, item]
		if got := dg.Columns(); got != nil {
			t.Errorf("Columns: got %v, want nil", got)
		}
		if got := dg.Key(item{ID: 7}); got != 0 {
			t.Errorf("Key: got %d, want 0", got)
		}
		if got := dg.SortColumn(rx.Untracked()); got != "" {
			t.Errorf("SortColumn: got %q, want empty", got)
		}
		if got := dg.IsSortDesc(rx.Untracked()); got {
			t.Errorf("SortDesc: got true, want false")
		}
		dg.ToggleSort("name")
		dg.SetSort("name", true)
		dg.ClearSort()
		dg.SetFilter(func(item) bool { return true })
		dg.ClearFilter()
		if got := dg.VisibleRows(rx.Untracked()); got != nil {
			t.Errorf("VisibleRows: got %v, want nil", got)
		}
		dg.ResizeColumn("name", 200)
		if got := dg.ColumnWidth(rx.Untracked(), "name"); got != 0 {
			t.Errorf("ColumnWidth: got %d, want 0", got)
		}
		if got := dg.TotalWidth(rx.Untracked()); got != 0 {
			t.Errorf("TotalWidth: got %d, want 0", got)
		}
		dg.Select(1)
		dg.ClearSelection()
		if got := dg.Selected(rx.Untracked()); got != 0 {
			t.Errorf("Selected: got %d, want 0", got)
		}
		if dg.HasSelection(rx.Untracked()) {
			t.Error("HasSelection: got true, want false")
		}
		if dg.IsSelected(rx.Untracked(), 1) {
			t.Error("IsSelected: got true, want false")
		}
		if got := dg.HeaderCell("name"); got == nil {
			t.Error("HeaderCell returned nil")
		}
	})

	t.Run("selection O(1) selector reactivity and clear", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		data := rx.NewEqual([]item{
			{ID: 1, Name: "Charlie", Rank: 2},
			{ID: 2, Name: "Alice", Rank: 1},
			{ID: 3, Name: "Bob", Rank: 2},
		}, nil)
		dg := NewDataGrid(ctx, data.Get, cols, func(it item) int { return it.ID },
			nil,
			WithInitialSort("name", true),
			WithMinColumnWidth(40),
			WithMaxColumnWidth(20), // clamped to minColWidth=40
		)

		// Verify initial sort desc.
		rows := dg.VisibleRows(rx.Untracked())
		if rows[0].Name != "Charlie" || rows[1].Name != "Bob" || rows[2].Name != "Alice" {
			t.Fatalf("initial desc sort: got %+v", rows)
		}
		// Verify maxColWidth clamped to minColWidth (40).
		if got := dg.ColumnWidth(rx.Untracked(), "name"); got != 40 {
			t.Fatalf("ColumnWidth(name): got %d, want 40", got)
		}
		if got := dg.ColumnWidth(rx.Untracked(), "missing"); got != 0 {
			t.Fatalf("ColumnWidth(missing): got %d, want 0", got)
		}
		dg.ResizeColumn("", 100)
		dg.ResizeColumn("missing", 100)
		if got := dg.TotalWidth(rx.Untracked()); got != 120 {
			t.Fatalf("TotalWidth: got %d, want 120", got)
		}

		// Track per-row IsSelected notifications.
		fires := map[int]int{}
		states := map[int]bool{}
		for _, id := range []int{1, 2, 3} {
			id := id
			rx.WatchSync(ctx, func(tr *rx.Track) {
				fires[id]++
				states[id] = dg.IsSelected(tr, id)
			})
		}
		if dg.HasSelection(rx.Untracked()) {
			t.Fatal("HasSelection initially: got true, want false")
		}

		dg.Select(1)
		if !dg.HasSelection(rx.Untracked()) || dg.Selected(rx.Untracked()) != 1 {
			t.Fatalf("after Select(1): has=%v sel=%d", dg.HasSelection(rx.Untracked()), dg.Selected(rx.Untracked()))
		}
		if !states[1] || states[2] || states[3] {
			t.Fatalf("states after Select(1): got %v", states)
		}

		// Switching selection from 1 -> 2 must NOT notify row 3.
		prev3 := fires[3]
		dg.Select(2)
		if fires[3] != prev3 {
			t.Errorf("row 3 fired on Select(1->2): got %d, want %d", fires[3], prev3)
		}
		if states[1] || !states[2] || states[3] {
			t.Fatalf("states after Select(2): got %v", states)
		}

		dg.ClearSelection()
		if dg.HasSelection(rx.Untracked()) || dg.Selected(rx.Untracked()) != 0 {
			t.Fatalf("after ClearSelection: has=%v sel=%d", dg.HasSelection(rx.Untracked()), dg.Selected(rx.Untracked()))
		}
		if states[1] || states[2] || states[3] {
			t.Fatalf("states after ClearSelection: got %v", states)
		}
	})

	t.Run("SetSort and fallback selection without owner context", func(t *testing.T) {
		dg := NewDataGrid[int, item](nil, nil, cols, nil)
		if got := dg.VisibleRows(rx.Untracked()); got != nil {
			t.Fatalf("nil rows VisibleRows: got %v, want nil", got)
		}
		if got := dg.Key(item{ID: 5}); got != 0 {
			t.Fatalf("nil keyFn Key: got %d, want 0", got)
		}

		dg.SetSort("static", false) // ignored
		dg.SetSort("missing", true) // ignored
		if got := dg.SortColumn(rx.Untracked()); got != "" {
			t.Fatalf("ignored SetSort changed sortCol to %q", got)
		}

		dg.SetSort("rank", true)
		if dg.SortColumn(rx.Untracked()) != "rank" || !dg.IsSortDesc(rx.Untracked()) {
			t.Fatalf("SetSort(rank, true): got col=%q desc=%v", dg.SortColumn(rx.Untracked()), dg.IsSortDesc(rx.Untracked()))
		}

		dg.SetSort("", false) // clears
		if dg.SortColumn(rx.Untracked()) != "" || dg.IsSortDesc(rx.Untracked()) {
			t.Fatalf("SetSort empty did not clear: col=%q desc=%v", dg.SortColumn(rx.Untracked()), dg.IsSortDesc(rx.Untracked()))
		}

		dg.ToggleSort("name")
		if dg.SortColumn(rx.Untracked()) != "name" || dg.IsSortDesc(rx.Untracked()) {
			t.Fatalf("ToggleSort(name): got col=%q desc=%v", dg.SortColumn(rx.Untracked()), dg.IsSortDesc(rx.Untracked()))
		}

		dg.Select(42)
		if !dg.HasSelection(rx.Untracked()) || !dg.IsSelected(rx.Untracked(), 42) || dg.IsSelected(rx.Untracked(), 7) {
			t.Fatalf("fallback selection failed: has=%v sel42=%v sel7=%v",
				dg.HasSelection(rx.Untracked()), dg.IsSelected(rx.Untracked(), 42), dg.IsSelected(rx.Untracked(), 7))
		}
		dg.ClearSelection()
		if dg.HasSelection(rx.Untracked()) || dg.IsSelected(rx.Untracked(), 42) {
			t.Fatal("fallback ClearSelection did not clear selection")
		}
	})
}

func TestCoverGridAndPaginatorNilAndUnownedPaths(t *testing.T) {
	t.Run("nil and unowned Grid", func(t *testing.T) {
		var nilGrid *Grid
		if got := nilGrid.Config(); got != (GridConfig{}) {
			t.Errorf("nil Config: got %+v", got)
		}
		nilGrid.SetConfig(GridConfig{RowCount: 5})
		nilGrid.SetScroll(10, 20)
		nilGrid.SetViewport(100, 200)
		nilGrid.SetCounts(5, 5)
		if got := nilGrid.Window(rx.Untracked()); got != (GridWindow{}) {
			t.Errorf("nil Window: got %+v", got)
		}

		g := NewGrid(nil, GridConfig{RowCount: 20, ColCount: 10, RowHeight: 20, ColWidth: 50, ViewportHeight: 100, ViewportWidth: 150})
		g.SetScroll(40, 50)
		g.SetViewport(200, 80)
		cfg := g.Config()
		if cfg.ViewportWidth != 200 || cfg.ViewportHeight != 80 {
			t.Fatalf("SetViewport: got %+v", cfg)
		}
		w := g.Window(rx.Untracked())
		if w.RowStart != 2 || w.RowEnd != 6 || w.ColStart != 1 || w.ColEnd != 5 {
			t.Fatalf("unowned Grid Window: got %+v", w)
		}
	})

	t.Run("nil and unowned Paginator edge cases", func(t *testing.T) {
		var nilP *Paginator
		if got := nilP.PageSizeOptions(); got != nil {
			t.Errorf("nil PageSizeOptions: got %v", got)
		}
		if got := nilP.PageSize(rx.Untracked()); got != defaultPaginatorPageSize {
			t.Errorf("nil PageSize: got %d, want %d", got, defaultPaginatorPageSize)
		}
		if got := nilP.TotalPages(rx.Untracked()); got != 1 {
			t.Errorf("nil TotalPages: got %d, want 1", got)
		}
		if got := nilP.Page(rx.Untracked()); got != 0 {
			t.Errorf("nil Page: got %d, want 0", got)
		}
		if nilP.HasPrev(rx.Untracked()) || nilP.HasNext(rx.Untracked()) {
			t.Error("nil HasPrev/HasNext should be false")
		}
		if s, e := nilP.SliceRange(rx.Untracked()); s != 0 || e != 0 {
			t.Errorf("nil SliceRange: got (%d,%d), want (0,0)", s, e)
		}
		nilP.Next()
		nilP.Prev()
		nilP.First()
		nilP.Last()
		nilP.GoTo(3)
		nilP.SetPageSize(20)

		if got := computeTotalPages(25, 0); got != 3 {
			t.Errorf("computeTotalPages(25, 0): got %d, want 3", got)
		}
		if got := clampPage(5, 0); got != 0 {
			t.Errorf("clampPage(5, 0): got %d, want 0", got)
		}

		p := NewPaginator(nil, PaginatorOptions{
			PageSize:   10,
			TotalItems: func(*rx.Track) int { return -5 },
		})
		if s, e := p.SliceRange(rx.Untracked()); s != 0 || e != 0 {
			t.Errorf("negative total SliceRange: got (%d,%d), want (0,0)", s, e)
		}
		p.SetPageSize(0) // ignored
		if got := p.PageSize(rx.Untracked()); got != 10 {
			t.Errorf("SetPageSize(0) changed PageSize to %d", got)
		}
		p.SetPageSize(25)
		if got := p.PageSize(rx.Untracked()); got != 25 {
			t.Errorf("SetPageSize(25): got %d, want 25", got)
		}
	})
}
