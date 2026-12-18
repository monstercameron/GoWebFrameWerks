package virtual

import (
	"cmp"
	"context"
	"math"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestGridComputeAndReactivity(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	cfg := GridConfig{
		RowCount:       100,
		ColCount:       50,
		RowHeight:      40,
		ColWidth:       100,
		ViewportHeight: 200,
		ViewportWidth:  300,
		RowOverscan:    2,
		ColOverscan:    1,
	}

	g := NewGrid(ctx, cfg)
	w0 := g.Window()(rx.Untracked())
	want0 := GridWindow{
		RowStart:    0,
		RowEnd:      7, // 5 visible + 2 overscan
		ColStart:    0,
		ColEnd:      4, // 3 visible + 1 overscan
		TotalHeight: 4000,
		TotalWidth:  5000,
	}
	if w0 != want0 {
		t.Fatalf("initial Window() = %+v, want %+v", w0, want0)
	}

	// Cell offset helpers.
	if got := g.CellTop(0); got != 0 {
		t.Errorf("CellTop(0) = %v, want 0", got)
	}
	if got := g.CellTop(10); got != 400 {
		t.Errorf("CellTop(10) = %v, want 400", got)
	}
	if got := g.CellTop(-3); got != 0 {
		t.Errorf("CellTop(-3) = %v, want 0", got)
	}
	if got := g.CellLeft(5); got != 500 {
		t.Errorf("CellLeft(5) = %v, want 500", got)
	}
	if got := g.CellLeft(-1); got != 0 {
		t.Errorf("CellLeft(-1) = %v, want 0", got)
	}

	// Reactive watcher tracks SetScroll, SetViewport, SetCounts.
	var lastWin GridWindow
	updates := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		lastWin = g.Window()(tr)
		updates++
	})

	g.SetScroll(400, 500) // row 10..15 (+2 -> 8..17), col 5..8 (+1 -> 4..9)
	want1 := GridWindow{
		RowStart:    8,
		RowEnd:      17,
		ColStart:    4,
		ColEnd:      9,
		TotalHeight: 4000,
		TotalWidth:  5000,
	}
	if lastWin != want1 {
		t.Fatalf("scrolled Window() = %+v, want %+v", lastWin, want1)
	}
	if updates != 2 {
		t.Fatalf("SetScroll batch should produce 1 update (total 2), got %d", updates)
	}

	// Direct stateless Compute does not mutate stored scroll.
	comp := g.Compute(0, 0)
	if comp != want0 {
		t.Fatalf("Compute(0,0) = %+v, want %+v", comp, want0)
	}
	if g.Window()(rx.Untracked()) != want1 {
		t.Fatal("Compute mutated Grid scroll state")
	}

	// Clamping when counts shrink.
	g.SetCounts(10, 5)
	wShrunk := g.Window()(rx.Untracked())
	if wShrunk.RowEnd != 10 || wShrunk.ColEnd != 5 || wShrunk.TotalHeight != 400 || wShrunk.TotalWidth != 500 {
		t.Fatalf("shrunk Window() = %+v", wShrunk)
	}

	// Invalid dimensions & nil Grid safety.
	g.SetConfig(GridConfig{RowCount: 10, ColCount: 10, RowHeight: math.NaN(), ColWidth: -5})
	if g.CellTop(2) != 0 || g.CellLeft(2) != 0 {
		t.Fatal("invalid cell dimensions did not clamp to 0")
	}
	var nilGrid *Grid
	if nilGrid.CellTop(1) != 0 || nilGrid.CellLeft(1) != 0 || nilGrid.Compute(0, 0) != (GridWindow{}) {
		t.Fatal("nil Grid returned non-zero values")
	}
}

type person struct {
	ID   int
	Name string
	Age  int
}

func TestDataGridSortFilterResizeAndStickyHeader(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	rowsSig := rx.NewEqual([]person{
		{ID: 1, Name: "Charlie", Age: 30},
		{ID: 2, Name: "Alice", Age: 25},
		{ID: 3, Name: "Bob", Age: 30},
		{ID: 4, Name: "Diana", Age: 20},
	}, nil)

	cols := []Column[person]{
		{
			ID:       "name",
			Header:   "Name",
			Width:    160,
			Sortable: true,
			Compare:  func(a, b person) int { return cmp.Compare(a.Name, b.Name) },
			RenderCell: func(_ context.Context, r person) h.Node {
				return h.Span(h.T(r.Name))
			},
		},
		{
			ID:       "age",
			Header:   "Age",
			Width:    80,
			Sortable: true,
			Compare:  func(a, b person) int { return cmp.Compare(a.Age, b.Age) },
			RenderCell: func(_ context.Context, r person) h.Node {
				return h.Span(h.Int(r.Age))
			},
		},
		{
			ID:       "actions",
			Header:   "Actions",
			Width:    100,
			Sortable: false,
		},
	}

	dg := NewDataGrid(
		ctx,
		rowsSig.Get,
		func(p person) int { return p.ID },
		cols,
		WithMinColumnWidth(40),
		WithMaxColumnWidth(300),
	)

	if len(dg.Columns()) != 3 {
		t.Fatalf("len(Columns) = %d, want 3", len(dg.Columns()))
	}
	if dg.Key(person{ID: 7}) != 7 {
		t.Fatalf("Key() = %d, want 7", dg.Key(person{ID: 7}))
	}

	// Unsorted initial order.
	got := dg.VisibleRows()(rx.Untracked())
	if len(got) != 4 || got[0].Name != "Charlie" || got[3].Name != "Diana" {
		t.Fatalf("initial VisibleRows = %+v", got)
	}

	// Non-sortable and unknown columns ignored by ToggleSort.
	dg.ToggleSort("actions")
	dg.ToggleSort("unknown")
	if dg.SortColumn()(rx.Untracked()) != "" {
		t.Fatalf("non-sortable ToggleSort set SortColumn = %q", dg.SortColumn()(rx.Untracked()))
	}

	// Sort by age ascending (stable sort keeps Charlie(30) before Bob(30)!).
	dg.ToggleSort("age")
	if dg.SortColumn()(rx.Untracked()) != "age" || dg.SortDesc()(rx.Untracked()) {
		t.Fatalf("after 1st ToggleSort(age): col=%q desc=%v", dg.SortColumn()(rx.Untracked()), dg.SortDesc()(rx.Untracked()))
	}
	got = dg.VisibleRows()(rx.Untracked())
	if got[0].Name != "Diana" || got[1].Name != "Alice" || got[2].Name != "Charlie" || got[3].Name != "Bob" {
		t.Fatalf("age asc order = %+v", got)
	}

	// Toggle age -> descending (stable sort keeps Charlie(30) before Bob(30)).
	dg.ToggleSort("age")
	if dg.SortColumn()(rx.Untracked()) != "age" || !dg.SortDesc()(rx.Untracked()) {
		t.Fatalf("after 2nd ToggleSort(age): col=%q desc=%v", dg.SortColumn()(rx.Untracked()), dg.SortDesc()(rx.Untracked()))
	}
	got = dg.VisibleRows()(rx.Untracked())
	if got[0].Name != "Charlie" || got[1].Name != "Bob" || got[2].Name != "Alice" || got[3].Name != "Diana" {
		t.Fatalf("age desc order = %+v", got)
	}

	// Toggle age 3rd time -> cleared (back to original order).
	dg.ToggleSort("age")
	if dg.SortColumn()(rx.Untracked()) != "" || dg.SortDesc()(rx.Untracked()) {
		t.Fatalf("after 3rd ToggleSort(age): col=%q desc=%v", dg.SortColumn()(rx.Untracked()), dg.SortDesc()(rx.Untracked()))
	}
	got = dg.VisibleRows()(rx.Untracked())
	if got[0].Name != "Charlie" || got[1].Name != "Alice" {
		t.Fatalf("cleared sort order = %+v", got)
	}

	// Filter + sort combined.
	dg.ToggleSort("name")
	dg.SetFilter(func(p person) bool { return p.Age >= 25 })
	got = dg.VisibleRows()(rx.Untracked())
	if len(got) != 3 || got[0].Name != "Alice" || got[1].Name != "Bob" || got[2].Name != "Charlie" {
		t.Fatalf("filtered + sorted = %+v", got)
	}

	// Source rows update propagates reactively through memoized VisibleRows.
	rowsSig.Set([]person{
		{ID: 5, Name: "Zoe", Age: 28},
		{ID: 6, Name: "Aaron", Age: 26},
		{ID: 7, Name: "Young", Age: 18},
	})
	got = dg.VisibleRows()(rx.Untracked())
	if len(got) != 2 || got[0].Name != "Aaron" || got[1].Name != "Zoe" {
		t.Fatalf("after source rows update VisibleRows = %+v", got)
	}

	dg.ClearFilter()
	if len(dg.VisibleRows()(rx.Untracked())) != 3 {
		t.Fatalf("after ClearFilter len = %d, want 3", len(dg.VisibleRows()(rx.Untracked())))
	}

	// Column resizing with min/max clamping and reactive tracking.
	if dg.ColumnWidth("name")(rx.Untracked()) != 160 {
		t.Fatalf("initial name width = %d, want 160", dg.ColumnWidth("name")(rx.Untracked()))
	}
	if dg.TotalWidth()(rx.Untracked()) != 340 {
		t.Fatalf("initial TotalWidth = %d, want 340", dg.TotalWidth()(rx.Untracked()))
	}

	observedWidth := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedWidth = dg.ColumnWidth("name")(tr)
	})
	dg.ResizeColumn("name", 220)
	if observedWidth != 220 {
		t.Fatalf("after ResizeColumn(220) observedWidth = %d, want 220", observedWidth)
	}
	dg.ResizeColumn("name", 10) // clamped to min 40
	if observedWidth != 40 {
		t.Fatalf("min clamp observedWidth = %d, want 40", observedWidth)
	}
	dg.ResizeColumn("name", 999) // clamped to max 300
	if observedWidth != 300 {
		t.Fatalf("max clamp observedWidth = %d, want 300", observedWidth)
	}
	if dg.ColumnWidth("missing")(rx.Untracked()) != 0 {
		t.Fatal("unknown column width != 0")
	}

	// StickyHeaderAttrs produces accessible role="row" + strict-CSP sticky style (no inline style attr).
	headerRow := h.Div(dg.StickyHeaderAttrs())
	el, ok := headerRow.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", headerRow)
	}
	hasRoleRow := false
	hasStickyCSS := false
	for _, it := range el.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Name == "style" {
				t.Fatal("StickyHeaderAttrs emitted forbidden inline style attribute")
			}
			if v.Name == "role" && v.Value == "row" {
				hasRoleRow = true
			}
		case view.StyleItem:
			for _, e := range v.StyleEntries() {
				if strings.Contains(e.CSS, "position:sticky") {
					hasStickyCSS = true
				}
			}
		}
	}
	if !hasRoleRow {
		t.Error("StickyHeaderAttrs missing role=\"row\"")
	}
	if !hasStickyCSS {
		t.Error("StickyHeaderAttrs missing position:sticky CSS rule")
	}

	// HeaderCellAttrs produces role="columnheader" and reactive aria-sort.
	hdrCell := h.Div(dg.HeaderCellAttrs("name")).(*view.ElementNode)
	var ariaSort view.DynamicAttr
	hasColHeader := false
	for _, it := range hdrCell.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Name == "role" && v.Value == "columnheader" {
				hasColHeader = true
			}
		case view.DynamicAttr:
			if v.Name == "aria-sort" {
				ariaSort = v
			}
		}
	}
	if !hasColHeader || ariaSort.Eval == nil {
		t.Fatal("HeaderCellAttrs missing role=\"columnheader\" or dynamic aria-sort")
	}
	if got := ariaSort.Eval(rx.Untracked()); got != "ascending" {
		t.Errorf("aria-sort = %q, want ascending", got)
	}
	dg.ToggleSort("name")
	if got := ariaSort.Eval(rx.Untracked()); got != "descending" {
		t.Errorf("aria-sort = %q, want descending", got)
	}
	dg.ClearSort()
	if got := ariaSort.Eval(rx.Untracked()); got != "none" {
		t.Errorf("aria-sort = %q, want none", got)
	}
}
