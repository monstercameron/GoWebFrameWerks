package virtual

import (
	"context"
	"slices"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var stickyHeaderStyle = css.Style(
	css.Position("sticky"),
	css.Top(css.Zero),
	css.ZIndex(1),
)

// Column describes one column in a DataGrid.
type Column[T any] struct {
	ID         string
	Header     string
	Width      int
	Sortable   bool
	Compare    func(a, b T) int
	RenderCell func(ctx context.Context, row T) h.Node
}

type dataGridConfig struct {
	initialSortCol  string
	initialSortDesc bool
	minColWidth     int
	maxColWidth     int
}

// DataGridOption configures a DataGrid created by NewDataGrid.
type DataGridOption func(*dataGridConfig)

// WithInitialSort sets the initial sort column ID and sort direction.
func WithInitialSort(colID string, desc bool) DataGridOption {
	return func(cfg *dataGridConfig) {
		cfg.initialSortCol = colID
		cfg.initialSortDesc = desc
	}
}

// WithMinColumnWidth sets the minimum allowed pixel width when resizing columns.
// Values <= 0 default to 1.
func WithMinColumnWidth(px int) DataGridOption {
	return func(cfg *dataGridConfig) {
		if px > 0 {
			cfg.minColWidth = px
		}
	}
}

// WithMaxColumnWidth sets an optional maximum pixel width when resizing columns.
// Values <= 0 disable the upper bound.
func WithMaxColumnWidth(px int) DataGridOption {
	return func(cfg *dataGridConfig) {
		cfg.maxColWidth = px
	}
}

// DataGrid is a headless reactive data grid providing memoized filtering,
// stable column sorting, reactive column resizing, and accessible sticky
// header helpers.
type DataGrid[K comparable, T any] struct {
	opMu        sync.Mutex
	mu          sync.RWMutex
	ctx         context.Context
	rows        rx.Getter[[]T]
	keyFn       func(T) K
	cols        []Column[T]
	colByID     map[string]Column[T]
	colWidths   map[string]*rx.Signal[int]
	minColWidth int
	maxColWidth int
	sortCol     *rx.Signal[string]
	sortDesc    *rx.Signal[bool]
	filterPred  *rx.Signal[func(T) bool]
	selectedKey *rx.Signal[K]
	hasSelected *rx.Signal[bool]
	selector    *rx.Selector[K]
	visibleAt   func(t *rx.Track) []T
}

// NewDataGrid constructs a headless reactive DataGrid backed by rows.
// When ctx carries an rx.Owner, VisibleRows() is memoized automatically so
// filtering and sorting only re-run when source rows, filter predicate, or
// sort state change.
func NewDataGrid[K comparable, T any](
	ctx context.Context,
	rows rx.Getter[[]T],
	keyFn func(T) K,
	cols []Column[T],
	opts ...DataGridOption,
) *DataGrid[K, T] {
	cfg := dataGridConfig{
		minColWidth: 1,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxColWidth > 0 && cfg.maxColWidth < cfg.minColWidth {
		cfg.maxColWidth = cfg.minColWidth
	}

	colsCopy := make([]Column[T], len(cols))
	copy(colsCopy, cols)

	colByID := make(map[string]Column[T], len(colsCopy))
	colWidths := make(map[string]*rx.Signal[int], len(colsCopy))
	for _, c := range colsCopy {
		if c.ID == "" {
			continue
		}
		colByID[c.ID] = c
		w := c.Width
		if w > 0 {
			w = clampWidth(w, cfg.minColWidth, cfg.maxColWidth)
		}
		colWidths[c.ID] = rx.New(w)
	}

	initSortCol := ""
	initSortDesc := false
	if c, ok := colByID[cfg.initialSortCol]; ok && c.Sortable {
		initSortCol = cfg.initialSortCol
		initSortDesc = cfg.initialSortDesc
	}

	var zeroK K
	selectedSig := rx.New(zeroK)
	hasSelectedSig := rx.New(false)
	var sel *rx.Selector[K]
	if ctx != nil {
		if _, ok := rx.OwnerFromContext(ctx); ok {
			sel = rx.NewSelector(ctx, selectedSig.Get)
		}
	}

	dg := &DataGrid[K, T]{
		ctx:         ctx,
		rows:        rows,
		keyFn:       keyFn,
		cols:        colsCopy,
		colByID:     colByID,
		colWidths:   colWidths,
		minColWidth: cfg.minColWidth,
		maxColWidth: cfg.maxColWidth,
		sortCol:     rx.New(initSortCol),
		sortDesc:    rx.New(initSortDesc),
		filterPred:  rx.NewEqual[func(T) bool](nil, nil),
		selectedKey: selectedSig,
		hasSelected: hasSelectedSig,
		selector:    sel,
	}

	evalVisible := func(t *rx.Track) []T {
		if dg.rows == nil {
			return nil
		}
		src := dg.rows(t)
		pred := dg.filterPred.Get(t)
		sortID := dg.sortCol.Get(t)
		desc := dg.sortDesc.Get(t)

		out := make([]T, 0, len(src))
		if pred != nil {
			for _, row := range src {
				if pred(row) {
					out = append(out, row)
				}
			}
		} else {
			out = append(out, src...)
		}

		if sortID != "" && len(out) > 1 {
			if col, ok := dg.colByID[sortID]; ok && col.Sortable && col.Compare != nil {
				cmp := col.Compare
				slices.SortStableFunc(out, func(a, b T) int {
					d := cmp(a, b)
					if desc {
						return -d
					}
					return d
				})
			}
		}
		return out
	}

	if ctx != nil {
		if _, ok := rx.OwnerFromContext(ctx); ok {
			memo := rx.NewMemoEqual(ctx, nil, evalVisible)
			dg.visibleAt = memo.Get
			return dg
		}
	}
	dg.visibleAt = evalVisible
	return dg
}

func clampWidth(w, minW, maxW int) int {
	if minW > 0 && w < minW {
		w = minW
	}
	if maxW > 0 && w > maxW {
		w = maxW
	}
	return w
}

// Columns returns a defensive copy of the configured column definitions.
func (dg *DataGrid[K, T]) Columns() []Column[T] {
	if dg == nil {
		return nil
	}
	out := make([]Column[T], len(dg.cols))
	copy(out, dg.cols)
	return out
}

// Key extracts the stable comparable row key for row using keyFn.
func (dg *DataGrid[K, T]) Key(row T) K {
	var zero K
	if dg == nil || dg.keyFn == nil {
		return zero
	}
	return dg.keyFn(row)
}

// SortColumn returns a reactive Getter[string] yielding the active sort column
// ID, or "" when unsorted.
func (dg *DataGrid[K, T]) SortColumn() rx.Getter[string] {
	if dg == nil {
		return func(*rx.Track) string { return "" }
	}
	return dg.sortCol.Get
}

// SortDesc returns a reactive Getter[bool] reporting whether the active sort
// direction is descending.
func (dg *DataGrid[K, T]) SortDesc() rx.Getter[bool] {
	if dg == nil {
		return func(*rx.Track) bool { return false }
	}
	return dg.sortDesc.Get
}

// ToggleSort cycles sorting for colID through unsorted -> ascending ->
// descending -> unsorted. Switching to a different sortable column starts in
// ascending order. Non-sortable or unknown column IDs are ignored.
func (dg *DataGrid[K, T]) ToggleSort(colID string) {
	if dg == nil || colID == "" {
		return
	}
	col, ok := dg.colByID[colID]
	if !ok || !col.Sortable {
		return
	}

	dg.opMu.Lock()
	defer dg.opMu.Unlock()

	curCol := dg.sortCol.Peek()
	curDesc := dg.sortDesc.Peek()

	var nextCol string
	var nextDesc bool
	switch {
	case curCol != colID:
		nextCol = colID
		nextDesc = false
	case !curDesc:
		nextCol = colID
		nextDesc = true
	default:
		nextCol = ""
		nextDesc = false
	}

	dg.applySortLocked(nextCol, nextDesc)
}

// SetSort explicitly sets the active sort column and direction. If colID is
// empty, sorting is cleared. Unknown or non-sortable columns are ignored.
func (dg *DataGrid[K, T]) SetSort(colID string, desc bool) {
	if dg == nil {
		return
	}
	if colID == "" {
		dg.ClearSort()
		return
	}
	col, ok := dg.colByID[colID]
	if !ok || !col.Sortable {
		return
	}

	dg.opMu.Lock()
	defer dg.opMu.Unlock()
	dg.applySortLocked(colID, desc)
}

// ClearSort resets sorting to the unsorted source order.
func (dg *DataGrid[K, T]) ClearSort() {
	if dg == nil {
		return
	}
	dg.opMu.Lock()
	defer dg.opMu.Unlock()
	dg.applySortLocked("", false)
}

func (dg *DataGrid[K, T]) applySortLocked(colID string, desc bool) {
	if dg.ctx != nil {
		rx.Batch(dg.ctx, func() {
			dg.sortCol.Set(colID)
			dg.sortDesc.Set(desc)
		})
		return
	}
	dg.sortCol.Set(colID)
	dg.sortDesc.Set(desc)
}

// SetFilter updates the active row filter predicate reactively.
func (dg *DataGrid[K, T]) SetFilter(pred func(T) bool) {
	if dg == nil {
		return
	}
	dg.opMu.Lock()
	defer dg.opMu.Unlock()
	dg.filterPred.Set(pred)
}

// ClearFilter removes the active row filter predicate.
func (dg *DataGrid[K, T]) ClearFilter() {
	dg.SetFilter(nil)
}

// VisibleRows returns a reactive, memoized Getter[[]T] yielding the filtered
// and sorted rows.
func (dg *DataGrid[K, T]) VisibleRows() rx.Getter[[]T] {
	if dg == nil {
		return func(*rx.Track) []T { return nil }
	}
	return dg.visibleAt
}

// ResizeColumn updates the pixel width of colID, clamped to configured
// [minColWidth, maxColWidth] bounds. Unknown column IDs are ignored.
func (dg *DataGrid[K, T]) ResizeColumn(colID string, width int) {
	if dg == nil || colID == "" {
		return
	}
	dg.mu.RLock()
	sig, ok := dg.colWidths[colID]
	dg.mu.RUnlock()
	if !ok || sig == nil {
		return
	}
	sig.Set(clampWidth(width, dg.minColWidth, dg.maxColWidth))
}

// ColumnWidth returns a reactive Getter[int] yielding the current pixel width
// for colID (or 0 if colID is unknown).
func (dg *DataGrid[K, T]) ColumnWidth(colID string) rx.Getter[int] {
	if dg == nil || colID == "" {
		return func(*rx.Track) int { return 0 }
	}
	dg.mu.RLock()
	sig, ok := dg.colWidths[colID]
	dg.mu.RUnlock()
	if !ok || sig == nil {
		return func(*rx.Track) int { return 0 }
	}
	return sig.Get
}

// TotalWidth returns a reactive Getter[int] yielding the sum of all column widths.
func (dg *DataGrid[K, T]) TotalWidth() rx.Getter[int] {
	if dg == nil {
		return func(*rx.Track) int { return 0 }
	}
	return func(t *rx.Track) int {
		total := 0
		for _, c := range dg.cols {
			if sig := dg.colWidths[c.ID]; sig != nil {
				total += sig.Get(t)
			}
		}
		return total
	}
}

// StickyHeaderAttrs returns a composable h.Item applying accessible role="row"
// and strict-CSP-safe sticky header positioning (position: sticky; top: 0;
// z-index: 1).
func (dg *DataGrid[K, T]) StickyHeaderAttrs() h.Item {
	return h.Group(
		h.Role("row"),
		stickyHeaderStyle,
	)
}

// Select selects the row with key in O(1) reactive fan-out (powered by rx.Selector).
func (dg *DataGrid[K, T]) Select(key K) {
	if dg == nil {
		return
	}
	if dg.ctx != nil {
		rx.Batch(dg.ctx, func() {
			dg.selectedKey.Set(key)
			dg.hasSelected.Set(true)
		})
		return
	}
	dg.selectedKey.Set(key)
	dg.hasSelected.Set(true)
}

// ClearSelection clears the active row selection.
func (dg *DataGrid[K, T]) ClearSelection() {
	if dg == nil {
		return
	}
	var zeroK K
	if dg.ctx != nil {
		rx.Batch(dg.ctx, func() {
			dg.hasSelected.Set(false)
			dg.selectedKey.Set(zeroK)
		})
		return
	}
	dg.hasSelected.Set(false)
	dg.selectedKey.Set(zeroK)
}

// Selected returns a reactive Getter[K] yielding the currently selected row key
// (zero value when HasSelection is false).
func (dg *DataGrid[K, T]) Selected() rx.Getter[K] {
	if dg == nil {
		return func(*rx.Track) K {
			var zero K
			return zero
		}
	}
	return dg.selectedKey.Get
}

// HasSelection reports whether any row is currently selected.
func (dg *DataGrid[K, T]) HasSelection(t *rx.Track) bool {
	if dg == nil {
		return false
	}
	return dg.hasSelected.Get(t)
}

// IsSelected reports whether key is the currently selected row with O(1)
// rx.Selector reactivity (only the previously selected and newly selected rows
// re-evaluate when selection changes).
func (dg *DataGrid[K, T]) IsSelected(t *rx.Track, key K) bool {
	if dg == nil || !dg.hasSelected.Get(t) {
		return false
	}
	if dg.selector != nil {
		return dg.selector.Is(t, key)
	}
	return dg.selectedKey.Get(t) == key
}

// HeaderCellAttrs returns accessible role="columnheader" and reactive aria-sort
// attributes ("ascending", "descending", or "none") for colID.
func (dg *DataGrid[K, T]) HeaderCellAttrs(colID string) h.Item {
	if dg == nil {
		return h.Role("columnheader")
	}
	return h.Group(
		h.Role("columnheader"),
		h.BindAttr("aria-sort", func(t *rx.Track) string {
			if dg.sortCol.Get(t) != colID {
				return "none"
			}
			if dg.sortDesc.Get(t) {
				return "descending"
			}
			return "ascending"
		}),
	)
}
