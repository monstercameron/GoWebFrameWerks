package virtual

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSortDirectionAriaSortAndColumnDef(t *testing.T) {
	if got := SortNone.AriaSort(); got != "" {
		t.Fatalf("SortNone.AriaSort() = %q, want empty", got)
	}
	if got := SortAsc.AriaSort(); got != "ascending" {
		t.Fatalf("SortAsc.AriaSort() = %q, want ascending", got)
	}
	if got := SortDesc.AriaSort(); got != "descending" {
		t.Fatalf("SortDesc.AriaSort() = %q, want descending", got)
	}
	if got := SortDirection(99).AriaSort(); got != "" {
		t.Fatalf("SortDirection(99).AriaSort() = %q, want empty", got)
	}

	def := ColumnDef[string]{
		ID:       "name",
		Header:   "Name",
		Width:    180,
		Sortable: true,
		RenderCell: func(_ context.Context, row string) h.Node {
			return h.T(row)
		},
	}
	col := def.ToColumn()
	if col.ID != "name" || col.Header != "Name" || col.Width != 180 || !col.Sortable || col.RenderCell == nil {
		t.Fatalf("ColumnDef.ToColumn() mismatch: %+v", col)
	}
}

func TestTableSortStateTransitionsAndHeaderAttrs(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// Empty col or SortNone normalizes to cleared state.
	tsEmpty := NewTableSort("", SortAsc)
	if st := tsEmpty.State(rx.Untracked()); st != (TableSortState{}) {
		t.Fatalf("NewTableSort(\"\", SortAsc) = %+v, want zero state", st)
	}
	tsNone := NewTableSort("name", SortNone)
	if st := tsNone.State(rx.Untracked()); st != (TableSortState{}) {
		t.Fatalf("NewTableSort(\"name\", SortNone) = %+v, want zero state", st)
	}

	ts := NewTableSort("name", SortAsc)
	var observed []TableSortState
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, ts.State(tr))
	})

	// Toggle cycle: asc -> desc -> none -> asc.
	ts.Toggle("name")
	if st := ts.State(rx.Untracked()); st != (TableSortState{Column: "name", Dir: SortDesc}) {
		t.Fatalf("after 1st toggle = %+v", st)
	}
	ts.Toggle("name")
	if st := ts.State(rx.Untracked()); st != (TableSortState{}) {
		t.Fatalf("after 2nd toggle = %+v", st)
	}
	ts.Toggle("name")
	if st := ts.State(rx.Untracked()); st != (TableSortState{Column: "name", Dir: SortAsc}) {
		t.Fatalf("after 3rd toggle = %+v", st)
	}

	// Switching columns resets direction to ascending.
	ts.Toggle("age")
	if st := ts.State(rx.Untracked()); st != (TableSortState{Column: "age", Dir: SortAsc}) {
		t.Fatalf("after switching to age = %+v", st)
	}

	// Set, Clear, and invalid inputs.
	ts.Toggle("")
	ts.Set("score", SortDesc)
	if st := ts.State(rx.Untracked()); st != (TableSortState{Column: "score", Dir: SortDesc}) {
		t.Fatalf("after Set = %+v", st)
	}
	ts.Set("score", SortDirection(42))
	if st := ts.State(rx.Untracked()); st != (TableSortState{}) {
		t.Fatalf("invalid dir should clear, got %+v", st)
	}
	ts.Set("name", SortAsc)
	ts.Clear()
	if st := ts.State(rx.Untracked()); st != (TableSortState{}) {
		t.Fatalf("after Clear = %+v", st)
	}
	if len(observed) < 5 {
		t.Fatalf("expected reactive updates on WatchSync, got %d", len(observed))
	}

	// HeaderAttrs verification.
	hdr := h.Div(ts.Header("name")).(*view.ElementNode)
	var (
		hasRole  bool
		hasTab0  bool
		ariaSort view.DynamicAttr
		onClick  view.EventHandler
		onKey    view.EventHandler
	)
	for _, it := range hdr.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Name == "role" && v.Value == "columnheader" {
				hasRole = true
			}
			if v.Name == "tabindex" && v.Value == "0" {
				hasTab0 = true
			}
		case view.DynamicAttr:
			if v.Name == "aria-sort" {
				ariaSort = v
			}
		case view.EventHandler:
			if v.Event == "click" {
				onClick = v
			}
			if v.Event == "keydown" {
				onKey = v
			}
		}
	}
	if !hasRole || !hasTab0 || ariaSort.Eval == nil || onClick.Fn == nil || onKey.Fn == nil {
		t.Fatalf("HeaderAttrs missing expected pieces: role=%v tab=%v aria=%v click=%v key=%v",
			hasRole, hasTab0, ariaSort.Eval != nil, onClick.Fn != nil, onKey.Fn != nil)
	}

	if got := ariaSort.Eval(rx.Untracked()); got != "" {
		t.Fatalf("initial aria-sort = %q, want empty", got)
	}
	onClick.Fn(view.EventData{Type: "click"})
	if got := ariaSort.Eval(rx.Untracked()); got != "ascending" {
		t.Fatalf("after click aria-sort = %q, want ascending", got)
	}
	prevented := false
	onKey.Fn(view.EventData{Type: "keydown", Key: "Enter", PreventFn: func() { prevented = true }})
	if !prevented {
		t.Error("Enter keydown should call PreventDefault")
	}
	if got := ariaSort.Eval(rx.Untracked()); got != "descending" {
		t.Fatalf("after Enter aria-sort = %q, want descending", got)
	}
	prevented = false
	onKey.Fn(view.EventData{Type: "keydown", Key: " ", PreventFn: func() { prevented = true }})
	if !prevented {
		t.Error("Space keydown should call PreventDefault")
	}
	if got := ariaSort.Eval(rx.Untracked()); got != "" {
		t.Fatalf("after Space aria-sort = %q, want empty", got)
	}
	// Non-toggle keys do nothing.
	onKey.Fn(view.EventData{Type: "keydown", Key: "ArrowDown"})
	if got := ariaSort.Eval(rx.Untracked()); got != "" {
		t.Fatalf("after ArrowDown aria-sort = %q, want empty", got)
	}

	// Nil receiver safety.
	var nilTS *TableSort
	nilTS.Toggle("x")
	nilTS.Set("x", SortAsc)
	nilTS.Clear()
	_ = nilTS.State
	_ = nilTS.Header("x")
}

func TestPaginatorReactivityClampingAndControls(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	total := rx.New(25)
	p := NewPaginator(ctx, PaginatorOptions{
		PageSize:        10,
		PageSizeOptions: []int{0, -5, 10, 25, 50},
		TotalItems:      total.Get,
	})
	opts := p.PageSizeOptions()
	if len(opts) != 3 || opts[0] != 10 || opts[1] != 25 || opts[2] != 50 {
		t.Fatalf("PageSizeOptions = %v, want [10 25 50]", opts)
	}
	// Returned slice must be a defensive copy.
	opts[0] = 999
	if p.PageSizeOptions()[0] != 10 {
		t.Fatal("PageSizeOptions did not return a defensive copy")
	}

	ut := rx.Untracked()
	if p.Page(ut) != 0 || p.PageSize(ut) != 10 || p.TotalPages(ut) != 3 {
		t.Fatalf("initial state page=%d size=%d totalPages=%d", p.Page(ut), p.PageSize(ut), p.TotalPages(ut))
	}
	if p.HasPrev(ut) || !p.HasNext(ut) {
		t.Fatalf("page 0 HasPrev=%v HasNext=%v, want false/true", p.HasPrev(ut), p.HasNext(ut))
	}
	if s, e := p.SliceRange(ut); s != 0 || e != 10 {
		t.Fatalf("page 0 SliceRange = (%d,%d), want (0,10)", s, e)
	}

	p.Next()
	if s, e := p.SliceRange(ut); p.Page(ut) != 1 || s != 10 || e != 20 {
		t.Fatalf("page 1 page=%d SliceRange=(%d,%d)", p.Page(ut), s, e)
	}
	p.Last()
	if s, e := p.SliceRange(ut); p.Page(ut) != 2 || s != 20 || e != 25 || p.HasNext(ut) {
		t.Fatalf("last page=%d SliceRange=(%d,%d) HasNext=%v", p.Page(ut), s, e, p.HasNext(ut))
	}
	p.Next() // stays clamped at last page
	if p.Page(ut) != 2 {
		t.Fatalf("Next past end = %d, want 2", p.Page(ut))
	}
	p.Prev()
	if p.Page(ut) != 1 {
		t.Fatalf("Prev = %d, want 1", p.Page(ut))
	}
	p.GoTo(-3)
	if p.Page(ut) != 0 {
		t.Fatalf("GoTo(-3) = %d, want 0", p.Page(ut))
	}
	p.GoTo(99)
	if p.Page(ut) != 2 {
		t.Fatalf("GoTo(99) = %d, want 2", p.Page(ut))
	}

	// Auto-clamp reactively when TotalItems shrinks.
	observedPage := -1
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedPage = p.Page(tr)
	})
	total.Set(12) // now 2 pages (0, 1)
	if observedPage != 1 {
		t.Fatalf("after TotalItems shrink to 12, observedPage = %d, want 1", observedPage)
	}
	if s, e := p.SliceRange(ut); s != 10 || e != 12 {
		t.Fatalf("shrunk SliceRange = (%d,%d), want (10,12)", s, e)
	}

	// Empty list invariants.
	total.Set(0)
	if p.Page(ut) != 0 || p.TotalPages(ut) != 1 || p.HasPrev(ut) || p.HasNext(ut) {
		t.Fatalf("empty list page=%d totalPages=%d prev=%v next=%v", p.Page(ut), p.TotalPages(ut), p.HasPrev(ut), p.HasNext(ut))
	}
	if s, e := p.SliceRange(ut); s != 0 || e != 0 {
		t.Fatalf("empty SliceRange = (%d,%d), want (0,0)", s, e)
	}

	// SetPageSize ignores invalid sizes and batches updates cleanly.
	total.Set(100)
	p.GoTo(9)
	p.SetPageSize(0)
	if p.PageSize(ut) != 10 || p.Page(ut) != 9 {
		t.Fatal("SetPageSize(0) should be ignored")
	}
	sizeBatchUpdates := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = p.PageSize(tr)
		_ = p.Page(tr)
		sizeBatchUpdates++
	})
	p.SetPageSize(25) // 4 pages (0..3), clamps page 9 -> 3
	if p.PageSize(ut) != 25 || p.Page(ut) != 3 || p.TotalPages(ut) != 4 {
		t.Fatalf("after SetPageSize(25) size=%d page=%d totalPages=%d", p.PageSize(ut), p.Page(ut), p.TotalPages(ut))
	}
	if sizeBatchUpdates != 2 {
		t.Fatalf("SetPageSize batch produced %d notifications, want 2", sizeBatchUpdates)
	}

	p.First()
	if p.Page(ut) != 0 {
		t.Fatalf("First() = %d, want 0", p.Page(ut))
	}

	// Controls structure & reactivity.
	nav, ok := p.Controls(h.TestID("pager")).(*view.ElementNode)
	if !ok || nav.Tag != "nav" {
		t.Fatalf("Controls returned %T tag=%v, want <nav>", nav, nav)
	}
	var (
		hasAriaLabel bool
		hasTestID    bool
		buttons      []*view.ElementNode
		statusBind   *view.BindTextNode
	)
	for _, it := range nav.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Name == "aria-label" && v.Value == "Pagination" {
				hasAriaLabel = true
			}
			if v.Name == "data-testid" && v.Value == "pager" {
				hasTestID = true
			}
		case *view.ElementNode:
			switch v.Tag {
			case "button":
				buttons = append(buttons, v)
			case "span":
				for _, si := range v.Items {
					if dt, ok := si.(*view.BindTextNode); ok {
						statusBind = dt
					}
				}
			}
		}
	}
	if !hasAriaLabel || !hasTestID || len(buttons) != 2 || statusBind == nil || statusBind.Eval == nil {
		t.Fatalf("Controls missing parts: aria=%v testid=%v buttons=%d status=%v",
			hasAriaLabel, hasTestID, len(buttons), statusBind != nil && statusBind.Eval != nil)
	}

	prevDisabled, prevClick := buttonDisabledAndClick(t, buttons[0])
	nextDisabled, nextClick := buttonDisabledAndClick(t, buttons[1])
	if got := statusBind.Eval(ut); got != "Page 1 of 4" {
		t.Fatalf("status = %q, want %q", got, "Page 1 of 4")
	}
	if !prevDisabled.Eval(ut) || nextDisabled.Eval(ut) {
		t.Fatalf("page 1 disabled prev=%v next=%v, want true/false", prevDisabled.Eval(ut), nextDisabled.Eval(ut))
	}

	nextClick.Fn(view.EventData{Type: "click"})
	if got := statusBind.Eval(ut); got != "Page 2 of 4" {
		t.Fatalf("after Next status = %q, want %q", got, "Page 2 of 4")
	}
	if prevDisabled.Eval(ut) || nextDisabled.Eval(ut) {
		t.Fatalf("page 2 disabled prev=%v next=%v, want false/false", prevDisabled.Eval(ut), nextDisabled.Eval(ut))
	}

	prevClick.Fn(view.EventData{Type: "click"})
	if got := statusBind.Eval(ut); got != "Page 1 of 4" {
		t.Fatalf("after Prev status = %q, want %q", got, "Page 1 of 4")
	}

	// Default page size and nil receiver safety.
	pDef := NewPaginator(ctx, PaginatorOptions{PageSize: -1})
	if pDef.PageSize(ut) != 10 || pDef.TotalPages(ut) != 1 {
		t.Fatalf("default paginator size=%d totalPages=%d", pDef.PageSize(ut), pDef.TotalPages(ut))
	}
	var nilP *Paginator
	nilP.Next()
	nilP.Prev()
	nilP.First()
	nilP.Last()
	nilP.GoTo(3)
	nilP.SetPageSize(20)
	if nilP.Page(ut) != 0 || nilP.TotalPages(ut) != 1 || nilP.HasPrev(ut) || nilP.HasNext(ut) {
		t.Fatal("nil Paginator returned unexpected state")
	}
}

func buttonDisabledAndClick(t *testing.T, btn *view.ElementNode) (view.DynamicBoolAttr, view.EventHandler) {
	t.Helper()
	var disabled view.DynamicBoolAttr
	var click view.EventHandler
	for _, it := range btn.Items {
		switch v := it.(type) {
		case view.DynamicBoolAttr:
			if v.Name == "disabled" {
				disabled = v
			}
		case view.EventHandler:
			if v.Event == "click" {
				click = v
			}
		}
	}
	if disabled.Eval == nil || click.Fn == nil {
		t.Fatalf("button missing disabled binding or click handler")
	}
	return disabled, click
}
