package virtual

import (
	"context"
	"math"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// GridConfig configures 2D fixed-cell virtualization for Grid.
type GridConfig struct {
	RowCount       int
	ColCount       int
	RowHeight      float64
	ColWidth       float64
	ViewportHeight float64
	ViewportWidth  float64
	RowOverscan    int
	ColOverscan    int
}

// GridWindow describes the visible half-open 2D cell window
// [RowStart:RowEnd] x [ColStart:ColEnd] and total virtual dimensions.
type GridWindow struct {
	RowStart    int
	RowEnd      int
	ColStart    int
	ColEnd      int
	TotalHeight float64
	TotalWidth  float64
}

// ComputeGridWindow computes the visible 2D cell window and total scrollable
// dimensions for cfg at scroll offsets (scrollTop, scrollLeft).
func ComputeGridWindow(cfg GridConfig, scrollTop, scrollLeft float64) GridWindow {
	rowRange := ComputeRange(scrollTop, cfg.ViewportHeight, cfg.RowHeight, cfg.RowCount, cfg.RowOverscan)
	colRange := ComputeRange(scrollLeft, cfg.ViewportWidth, cfg.ColWidth, cfg.ColCount, cfg.ColOverscan)
	return GridWindow{
		RowStart:    rowRange.Start,
		RowEnd:      rowRange.End,
		ColStart:    colRange.Start,
		ColEnd:      colRange.End,
		TotalHeight: rowRange.TotalHeight,
		TotalWidth:  colRange.TotalHeight,
	}
}

// Grid manages 2D virtualization math, reactive scroll/viewport state, and
// cell pixel-offset helpers.
type Grid struct {
	opMu       sync.Mutex
	ctx        context.Context
	cfg        *rx.Signal[GridConfig]
	scrollTop  *rx.Signal[float64]
	scrollLeft *rx.Signal[float64]
	windowAt   func(t *rx.Track) GridWindow
}

// NewGrid constructs a reactive 2D virtualization helper configured with cfg.
// When ctx carries an rx.Owner, Window() is memoized automatically.
func NewGrid(ctx context.Context, cfg GridConfig) *Grid {
	g := &Grid{
		ctx:        ctx,
		cfg:        rx.NewEqual(cfg, nil),
		scrollTop:  rx.New(0.0),
		scrollLeft: rx.New(0.0),
	}

	evalWindow := func(t *rx.Track) GridWindow {
		return ComputeGridWindow(
			g.cfg.Get(t),
			g.scrollTop.Get(t),
			g.scrollLeft.Get(t),
		)
	}

	if ctx != nil {
		if _, ok := rx.OwnerFromContext(ctx); ok {
			memo := rx.NewMemo(ctx, evalWindow)
			g.windowAt = memo.Get
			return g
		}
	}
	g.windowAt = evalWindow
	return g
}

// Config returns the current GridConfig snapshot.
func (g *Grid) Config() GridConfig {
	if g == nil {
		return GridConfig{}
	}
	return g.cfg.Peek()
}

// SetConfig replaces the GridConfig reactively.
func (g *Grid) SetConfig(cfg GridConfig) {
	if g == nil {
		return
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.cfg.Set(cfg)
}

// SetScroll updates the vertical and horizontal scroll offsets atomically.
func (g *Grid) SetScroll(scrollTop, scrollLeft float64) {
	if g == nil {
		return
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	if g.ctx != nil {
		rx.Batch(g.ctx, func() {
			g.scrollTop.Set(scrollTop)
			g.scrollLeft.Set(scrollLeft)
		})
		return
	}
	g.scrollTop.Set(scrollTop)
	g.scrollLeft.Set(scrollLeft)
}

// SetViewport updates the viewport width and height reactively.
func (g *Grid) SetViewport(width, height float64) {
	if g == nil {
		return
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	cfg := g.cfg.Peek()
	cfg.ViewportWidth = width
	cfg.ViewportHeight = height
	g.cfg.Set(cfg)
}

// SetCounts updates the row and column counts reactively.
func (g *Grid) SetCounts(rows, cols int) {
	if g == nil {
		return
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()
	cfg := g.cfg.Peek()
	cfg.RowCount = rows
	cfg.ColCount = cols
	g.cfg.Set(cfg)
}

// Compute calculates the GridWindow for the grid's current configuration at the
// supplied scroll offsets without mutating scroll signals.
func (g *Grid) Compute(scrollTop, scrollLeft float64) GridWindow {
	if g == nil {
		return GridWindow{}
	}
	return ComputeGridWindow(g.cfg.Peek(), scrollTop, scrollLeft)
}

// Window returns a reactive Getter[GridWindow] tracking config and scroll state.
func (g *Grid) Window() rx.Getter[GridWindow] {
	if g == nil {
		return func(*rx.Track) GridWindow { return GridWindow{} }
	}
	return g.windowAt
}

// CellTop returns the top pixel offset for row r. Negative rows or invalid row
// heights clamp to 0.
func (g *Grid) CellTop(r int) float64 {
	if g == nil || r <= 0 {
		return 0
	}
	h := g.cfg.Peek().RowHeight
	if h <= 0 || math.IsNaN(h) || math.IsInf(h, 0) {
		return 0
	}
	return float64(r) * h
}

// CellLeft returns the left pixel offset for column c. Negative columns or
// invalid column widths clamp to 0.
func (g *Grid) CellLeft(c int) float64 {
	if g == nil || c <= 0 {
		return 0
	}
	w := g.cfg.Peek().ColWidth
	if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
		return 0
	}
	return float64(c) * w
}
