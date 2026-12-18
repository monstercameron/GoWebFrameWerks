package virtual

import (
	"context"
	"strconv"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SortDirection represents the sort direction of a table column.
type SortDirection uint8

const (
	// SortNone indicates the column is not sorted.
	SortNone SortDirection = iota
	// SortAsc indicates ascending sort order.
	SortAsc
	// SortDesc indicates descending sort order.
	SortDesc
)

// AriaSort returns the WAI-ARIA aria-sort attribute value for d:
// "" for SortNone, "ascending" for SortAsc, and "descending" for SortDesc.
func (d SortDirection) AriaSort() string {
	switch d {
	case SortAsc:
		return "ascending"
	case SortDesc:
		return "descending"
	default:
		return ""
	}
}

func normalizeSortDir(d SortDirection) SortDirection {
	switch d {
	case SortAsc, SortDesc:
		return d
	default:
		return SortNone
	}
}

// ColumnDef describes one typed column in a composable Data Table Kit view.
type ColumnDef[T any] struct {
	ID         string
	Header     string
	Width      int
	Sortable   bool
	Compare    func(a, b T) int
	RenderCell func(ctx context.Context, row T) h.Node
}

// ToColumn converts a ColumnDef to a DataGrid Column.
func (c ColumnDef[T]) ToColumn() Column[T] {
	return Column[T](c)
}

// TableSortState holds the currently active sort column ID and direction.
type TableSortState struct {
	Column string
	Dir    SortDirection
}

// TableSort manages reactive single-column sorting state and provides
// accessible sortable header attributes.
type TableSort struct {
	mu    sync.Mutex
	state *rx.Signal[TableSortState]
}

// NewTableSort creates a TableSort initialized to initialCol and initialDir.
// If initialCol is empty or initialDir is SortNone, sorting starts cleared.
func NewTableSort(initialCol string, initialDir SortDirection) *TableSort {
	dir := normalizeSortDir(initialDir)
	if initialCol == "" || dir == SortNone {
		initialCol = ""
		dir = SortNone
	}
	return &TableSort{
		state: rx.New(TableSortState{
			Column: initialCol,
			Dir:    dir,
		}),
	}
}

// State returns a read-only reactive signal of the current TableSortState.
func (ts *TableSort) State() rx.Read[TableSortState] {
	if ts == nil {
		return rx.New(TableSortState{})
	}
	return ts.state
}

// Toggle cycles sorting for col through SortNone -> SortAsc -> SortDesc -> SortNone.
// Switching from another column starts at SortAsc.
func (ts *TableSort) Toggle(col string) {
	if ts == nil || col == "" {
		return
	}
	ts.mu.Lock()
	cur := ts.state.Peek()
	var next TableSortState
	switch {
	case cur.Column != col || cur.Dir == SortNone:
		next = TableSortState{Column: col, Dir: SortAsc}
	case cur.Dir == SortAsc:
		next = TableSortState{Column: col, Dir: SortDesc}
	default:
		next = TableSortState{}
	}
	ts.state.Set(next)
	ts.mu.Unlock()
}

// Set explicitly sets the active sort column and direction. If col is empty or
// dir is SortNone, sorting is cleared.
func (ts *TableSort) Set(col string, dir SortDirection) {
	if ts == nil {
		return
	}
	dir = normalizeSortDir(dir)
	if col == "" || dir == SortNone {
		ts.Clear()
		return
	}
	ts.mu.Lock()
	ts.state.Set(TableSortState{Column: col, Dir: dir})
	ts.mu.Unlock()
}

// Clear resets the sort state to SortNone with an empty column.
func (ts *TableSort) Clear() {
	if ts == nil {
		return
	}
	ts.mu.Lock()
	ts.state.Set(TableSortState{})
	ts.mu.Unlock()
}

// HeaderAttrs returns composable h.Item attributes for a sortable column header:
// role="columnheader", tabindex="0", reactive aria-sort, click toggle, and
// Enter/Space keyboard toggle.
func (ts *TableSort) HeaderAttrs(col string) h.Item {
	if ts == nil {
		return h.Group(
			h.Role("columnheader"),
			h.TabIndex(0),
		)
	}
	return h.Group(
		h.Role("columnheader"),
		h.TabIndex(0),
		h.BindAttr("aria-sort", func(t *rx.Track) string {
			st := ts.state.Get(t)
			if st.Column != col {
				return ""
			}
			return st.Dir.AriaSort()
		}),
		h.OnClick(func(_ h.Event) {
			ts.Toggle(col)
		}),
		h.OnKeyDown(func(e h.Event) {
			k := e.Key()
			if k == "Enter" || k == " " || k == "Spacebar" {
				e.PreventDefault()
				ts.Toggle(col)
			}
		}),
	)
}

const defaultPaginatorPageSize = 10

// PaginatorOptions configures a headless reactive Paginator.
type PaginatorOptions struct {
	// PageSize sets the initial number of items per page (defaults to 10 if <= 0).
	PageSize int
	// PageSizeOptions lists optional selectable page sizes (values <= 0 are ignored).
	PageSizeOptions []int
	// TotalItems supplies the reactive total number of items across all pages.
	TotalItems rx.Getter[int]
}

// Paginator manages reactive 0-based pagination state with automatic clamping
// when TotalItems shrinks or PageSize changes.
type Paginator struct {
	mu              sync.Mutex
	ctx             context.Context
	page            *rx.Signal[int]
	pageSize        *rx.Signal[int]
	pageSizeOptions []int
	totalItems      rx.Getter[int]
}

// NewPaginator constructs a Paginator backed by opts.
func NewPaginator(ctx context.Context, opts PaginatorOptions) *Paginator {
	size := opts.PageSize
	if size <= 0 {
		size = defaultPaginatorPageSize
	}
	var sizeOpts []int
	for _, s := range opts.PageSizeOptions {
		if s > 0 {
			sizeOpts = append(sizeOpts, s)
		}
	}
	return &Paginator{
		ctx:             ctx,
		page:            rx.New(0),
		pageSize:        rx.New(size),
		pageSizeOptions: sizeOpts,
		totalItems:      opts.TotalItems,
	}
}

// PageSizeOptions returns a defensive copy of the configured positive page size options.
func (p *Paginator) PageSizeOptions() []int {
	if p == nil || len(p.pageSizeOptions) == 0 {
		return nil
	}
	out := make([]int, len(p.pageSizeOptions))
	copy(out, p.pageSizeOptions)
	return out
}

func (p *Paginator) totalCount(t *rx.Track) int {
	if p == nil || p.totalItems == nil {
		return 0
	}
	n := p.totalItems(t)
	if n < 0 {
		return 0
	}
	return n
}

func computeTotalPages(total, size int) int {
	if size <= 0 {
		size = defaultPaginatorPageSize
	}
	if total <= 0 {
		return 1
	}
	return (total + size - 1) / size
}

func clampPage(page, totalPages int) int {
	if totalPages < 1 {
		totalPages = 1
	}
	if page < 0 {
		return 0
	}
	if page >= totalPages {
		return totalPages - 1
	}
	return page
}

// PageSize returns the current reactive page size.
func (p *Paginator) PageSize(t *rx.Track) int {
	if p == nil {
		return defaultPaginatorPageSize
	}
	return p.pageSize.Get(t)
}

// TotalPages returns the total number of pages (at least 1, even when TotalItems is 0).
func (p *Paginator) TotalPages(t *rx.Track) int {
	if p == nil {
		return 1
	}
	return computeTotalPages(p.totalCount(t), p.pageSize.Get(t))
}

// Page returns the current 0-based page index, automatically clamped to
// [0, TotalPages-1] whenever TotalItems shrinks or PageSize changes.
func (p *Paginator) Page(t *rx.Track) int {
	if p == nil {
		return 0
	}
	totalPages := p.TotalPages(t)
	return clampPage(p.page.Get(t), totalPages)
}

// HasPrev reports whether there is a previous page before the current page.
func (p *Paginator) HasPrev(t *rx.Track) bool {
	return p.Page(t) > 0
}

// HasNext reports whether there is a next page after the current page.
func (p *Paginator) HasNext(t *rx.Track) bool {
	if p == nil {
		return false
	}
	return p.Page(t)+1 < p.TotalPages(t)
}

// SliceRange returns exact [start:end] slice bounds for the current page,
// guaranteed to satisfy 0 <= start <= end <= totalItems.
func (p *Paginator) SliceRange(t *rx.Track) (start, end int) {
	if p == nil {
		return 0, 0
	}
	total := p.totalCount(t)
	if total == 0 {
		return 0, 0
	}
	size := p.pageSize.Get(t)
	page := clampPage(p.page.Get(t), computeTotalPages(total, size))
	start = page * size
	if start > total {
		start = total
	}
	end = start + size
	if end > total {
		end = total
	}
	return start, end
}

func (p *Paginator) totalPagesPeek() int {
	return computeTotalPages(p.totalCount(rx.Untracked()), p.pageSize.Peek())
}

// Next advances to the next page if HasNext is true.
func (p *Paginator) Next() {
	if p == nil {
		return
	}
	p.mu.Lock()
	totalPages := p.totalPagesPeek()
	cur := clampPage(p.page.Peek(), totalPages)
	if cur+1 < totalPages {
		p.page.Set(cur + 1)
	}
	p.mu.Unlock()
}

// Prev moves to the previous page if HasPrev is true.
func (p *Paginator) Prev() {
	if p == nil {
		return
	}
	p.mu.Lock()
	totalPages := p.totalPagesPeek()
	cur := clampPage(p.page.Peek(), totalPages)
	if cur > 0 {
		p.page.Set(cur - 1)
	}
	p.mu.Unlock()
}

// First jumps to page 0.
func (p *Paginator) First() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.page.Set(0)
	p.mu.Unlock()
}

// Last jumps to the final page (TotalPages - 1).
func (p *Paginator) Last() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.page.Set(p.totalPagesPeek() - 1)
	p.mu.Unlock()
}

// GoTo jumps to the given 0-based page index, clamped to [0, TotalPages-1].
func (p *Paginator) GoTo(page int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.page.Set(clampPage(page, p.totalPagesPeek()))
	p.mu.Unlock()
}

// SetPageSize updates the page size (ignoring values <= 0) and clamps the
// current page index to the new page count.
func (p *Paginator) SetPageSize(size int) {
	if p == nil || size <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	totalPages := computeTotalPages(p.totalCount(rx.Untracked()), size)
	nextPage := clampPage(p.page.Peek(), totalPages)
	if p.ctx != nil {
		rx.Batch(p.ctx, func() {
			p.pageSize.Set(size)
			p.page.Set(nextPage)
		})
		return
	}
	p.pageSize.Set(size)
	p.page.Set(nextPage)
}

// Controls renders an accessible <nav aria-label="Pagination"> bar with Prev
// and Next buttons, a reactive "Page X of Y" status indicator, and any extra
// items appended to the <nav>.
func (p *Paginator) Controls(extra ...h.Item) h.Node {
	items := make([]h.Item, 0, 4+len(extra))
	items = append(items,
		h.Aria("label", "Pagination"),
		h.Button(
			h.Type("button"),
			h.Aria("label", "Previous page"),
			h.BindBoolAttr("disabled", func(t *rx.Track) bool {
				return !p.HasPrev(t)
			}),
			h.OnClick(func(_ h.Event) {
				p.Prev()
			}),
			h.T("Prev"),
		),
		h.Span(
			h.Aria("live", "polite"),
			h.BindText(func(t *rx.Track) string {
				return "Page " + strconv.Itoa(p.Page(t)+1) + " of " + strconv.Itoa(p.TotalPages(t))
			}),
		),
		h.Button(
			h.Type("button"),
			h.Aria("label", "Next page"),
			h.BindBoolAttr("disabled", func(t *rx.Track) bool {
				return !p.HasNext(t)
			}),
			h.OnClick(func(_ h.Event) {
				p.Next()
			}),
			h.T("Next"),
		),
	)
	items = append(items, extra...)
	return h.Nav(items...)
}
