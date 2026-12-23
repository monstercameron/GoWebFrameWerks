package a11y

import (
	"context"
	"math"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Placement specifies where an overlay popup is positioned relative to its anchor.
type Placement uint8

const (
	// BottomStart aligns the popup below the anchor, flush with the start (left) edge.
	BottomStart Placement = iota
	// Bottom centers the popup below the anchor.
	Bottom
	// BottomEnd aligns the popup below the anchor, flush with the end (right) edge.
	BottomEnd
	// TopStart aligns the popup above the anchor, flush with the start (left) edge.
	TopStart
	// Top centers the popup above the anchor.
	Top
	// TopEnd aligns the popup above the anchor, flush with the end (right) edge.
	TopEnd
	// RightStart aligns the popup to the right of the anchor, flush with the top edge.
	RightStart
	// Right centers the popup to the right of the anchor.
	Right
	// RightEnd aligns the popup to the right of the anchor, flush with the bottom edge.
	RightEnd
	// LeftStart aligns the popup to the left of the anchor, flush with the top edge.
	LeftStart
	// Left centers the popup to the left of the anchor.
	Left
	// LeftEnd aligns the popup to the left of the anchor, flush with the bottom edge.
	LeftEnd
)

// String returns the canonical hyphenated placement name.
func (p Placement) String() string {
	switch p {
	case BottomStart:
		return "bottom-start"
	case Bottom:
		return "bottom"
	case BottomEnd:
		return "bottom-end"
	case TopStart:
		return "top-start"
	case Top:
		return "top"
	case TopEnd:
		return "top-end"
	case RightStart:
		return "right-start"
	case Right:
		return "right"
	case RightEnd:
		return "right-end"
	case LeftStart:
		return "left-start"
	case Left:
		return "left"
	case LeftEnd:
		return "left-end"
	default:
		return "bottom-start"
	}
}

// Rect represents a rectangle in viewport coordinates.
type Rect struct {
	X, Y, Width, Height float64
}

// EdgeInset holds per-side viewport clearances in CSS pixels. Each side is
// added to PositionOptions.Padding when computing flip and shift bounds;
// negative, NaN, or infinite values are treated as 0.
type EdgeInset struct {
	Top, Right, Bottom, Left float64
}

func (e EdgeInset) clamped() EdgeInset {
	return EdgeInset{
		Top:    safeInset(e.Top),
		Right:  safeInset(e.Right),
		Bottom: safeInset(e.Bottom),
		Left:   safeInset(e.Left),
	}
}

func safeInset(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

// PositionOptions configures viewport-aware overlay positioning.
type PositionOptions struct {
	Placement Placement
	Offset    float64
	Padding   float64
	// Inset adds per-side viewport clearances on top of Padding (for example,
	// Bottom for a fixed bottom bar) for both flip overflow checks and
	// cross-axis shift clamping. Negative, NaN, or infinite sides are treated
	// as 0.
	Inset EdgeInset
	Flip  bool
	Shift bool
	// Logical makes Placement follow the popup's text direction: in a
	// right-to-left context the start and end placements trade sides, so
	// BottomStart aligns the popup with the anchor's right edge and Left and
	// Right swap. The default (false) keeps the physical placements.
	Logical bool
	// ZIndex, when positive, is applied to the popup as its z-index so a
	// sticky header or another stacking layer cannot cover it. The default
	// (0) leaves the stacking order to the page.
	ZIndex int
}

// MirrorPlacement returns the placement on the opposite side of the
// horizontal axis: start and end swap for top and bottom placements, and left
// and right swap for side placements. It is how a Logical placement resolves
// in a right-to-left context.
func MirrorPlacement(p Placement) Placement {
	switch p {
	case BottomStart:
		return BottomEnd
	case BottomEnd:
		return BottomStart
	case TopStart:
		return TopEnd
	case TopEnd:
		return TopStart
	case RightStart:
		return LeftStart
	case Right:
		return Left
	case RightEnd:
		return LeftEnd
	case LeftStart:
		return RightStart
	case Left:
		return Right
	case LeftEnd:
		return RightEnd
	default:
		return p
	}
}

// resolvePlacement applies MirrorPlacement to opts when it is Logical and the
// popup's direction is right-to-left.
func resolvePlacement(opts PositionOptions, rtl bool) PositionOptions {
	if opts.Logical && rtl {
		opts.Placement = MirrorPlacement(normalizePlacement(opts.Placement))
	}
	return opts
}

// DefaultPositionOptions returns the recommended defaults for overlay positioning
// (BottomStart, 6px offset, 8px viewport padding, Flip enabled, Shift enabled).
func DefaultPositionOptions() PositionOptions {
	return PositionOptions{
		Placement: BottomStart,
		Offset:    6,
		Padding:   8,
		Flip:      true,
		Shift:     true,
	}
}

// OverlayPosition holds the resolved coordinates, final placement, and flags
// indicating whether flipping or cross-axis shifting occurred.
type OverlayPosition struct {
	X, Y      float64
	Placement Placement
	Flipped   bool
	Shifted   bool
}

// ComputeOverlayPosition calculates the viewport-aware position for popup
// relative to anchor inside viewport according to opts.
func ComputeOverlayPosition(anchor, popup, viewport Rect, opts PositionOptions) OverlayPosition {
	placement := normalizePlacement(opts.Placement)
	x, y := rawPlacementCoords(anchor, popup, placement, opts.Offset)
	flipped := false
	shifted := false

	inset := opts.Inset.clamped()
	padTop := opts.Padding + inset.Top
	padRight := opts.Padding + inset.Right
	padBottom := opts.Padding + inset.Bottom
	padLeft := opts.Padding + inset.Left

	if opts.Flip && hasAxisSize(viewport, placement) {
		curOverflow := mainAxisOverflow(x, y, popup, viewport, placement, padTop, padRight, padBottom, padLeft)
		if curOverflow > 0 {
			opp := oppositePlacement(placement)
			fx, fy := rawPlacementCoords(anchor, popup, opp, opts.Offset)
			oppOverflow := mainAxisOverflow(fx, fy, popup, viewport, opp, padTop, padRight, padBottom, padLeft)
			if oppOverflow < curOverflow {
				x, y = fx, fy
				placement = opp
				flipped = true
			}
		}
	}

	if opts.Shift {
		if isVerticalPlacement(placement) {
			if viewport.Width > 0 {
				minX := viewport.X + padLeft
				maxX := viewport.X + viewport.Width - popup.Width - padRight
				if maxX < minX {
					maxX = minX
				}
				nx := clampFloat(x, minX, maxX)
				if nx != x {
					x = nx
					shifted = true
				}
			}
		} else if viewport.Height > 0 {
			minY := viewport.Y + padTop
			maxY := viewport.Y + viewport.Height - popup.Height - padBottom
			if maxY < minY {
				maxY = minY
			}
			ny := clampFloat(y, minY, maxY)
			if ny != y {
				y = ny
				shifted = true
			}
		}
	}

	return OverlayPosition{
		X:         x,
		Y:         y,
		Placement: placement,
		Flipped:   flipped,
		Shifted:   shifted,
	}
}

// containingBlock describes the coordinate space of a position:fixed popup, in
// viewport pixels. A fixed popup is placed against the viewport only when no
// ancestor has a transform, filter, perspective or contain; otherwise that
// ancestor's padding box is its containing block, positioned at (X, Y) and
// scaled by Scale. MarginLeft and MarginTop are the popup's own margins in the
// block's pixels: left and top place the margin box, so they are taken off to
// put the border box on the target. The zero value is the viewport.
type containingBlock struct {
	X, Y                  float64
	Scale                 float64
	MarginLeft, MarginTop float64
}

// toLocal converts pos, computed in viewport pixels, into left and top offsets
// in the containing block's own (unscaled) pixels. A scale of zero or less is
// treated as 1.
func (cb containingBlock) toLocal(pos OverlayPosition) OverlayPosition {
	scale := cb.Scale
	if scale <= 0 {
		scale = 1
	}
	pos.X = (pos.X-cb.X)/scale - cb.MarginLeft
	pos.Y = (pos.Y-cb.Y)/scale - cb.MarginTop
	return pos
}

func normalizePlacement(p Placement) Placement {
	if p > LeftEnd {
		return BottomStart
	}
	return p
}

func isVerticalPlacement(p Placement) bool {
	return p <= TopEnd
}

func hasAxisSize(viewport Rect, p Placement) bool {
	if isVerticalPlacement(p) {
		return viewport.Height > 0
	}
	return viewport.Width > 0
}

func oppositePlacement(p Placement) Placement {
	switch p {
	case BottomStart:
		return TopStart
	case Bottom:
		return Top
	case BottomEnd:
		return TopEnd
	case TopStart:
		return BottomStart
	case Top:
		return Bottom
	case TopEnd:
		return BottomEnd
	case RightStart:
		return LeftStart
	case Right:
		return Left
	case RightEnd:
		return LeftEnd
	case LeftStart:
		return RightStart
	case Left:
		return Right
	case LeftEnd:
		return RightEnd
	default:
		return BottomStart
	}
}

func rawPlacementCoords(anchor, popup Rect, p Placement, offset float64) (x, y float64) {
	switch p {
	case BottomStart:
		return anchor.X, anchor.Y + anchor.Height + offset
	case Bottom:
		return anchor.X + (anchor.Width-popup.Width)/2, anchor.Y + anchor.Height + offset
	case BottomEnd:
		return anchor.X + anchor.Width - popup.Width, anchor.Y + anchor.Height + offset
	case TopStart:
		return anchor.X, anchor.Y - popup.Height - offset
	case Top:
		return anchor.X + (anchor.Width-popup.Width)/2, anchor.Y - popup.Height - offset
	case TopEnd:
		return anchor.X + anchor.Width - popup.Width, anchor.Y - popup.Height - offset
	case RightStart:
		return anchor.X + anchor.Width + offset, anchor.Y
	case Right:
		return anchor.X + anchor.Width + offset, anchor.Y + (anchor.Height-popup.Height)/2
	case RightEnd:
		return anchor.X + anchor.Width + offset, anchor.Y + anchor.Height - popup.Height
	case LeftStart:
		return anchor.X - popup.Width - offset, anchor.Y
	case Left:
		return anchor.X - popup.Width - offset, anchor.Y + (anchor.Height-popup.Height)/2
	case LeftEnd:
		return anchor.X - popup.Width - offset, anchor.Y + anchor.Height - popup.Height
	default:
		return anchor.X, anchor.Y + anchor.Height + offset
	}
}

func mainAxisOverflow(x, y float64, popup, viewport Rect, p Placement, padTop, padRight, padBottom, padLeft float64) float64 {
	var ov float64
	switch p {
	case BottomStart, Bottom, BottomEnd:
		ov = (y + popup.Height) - (viewport.Y + viewport.Height - padBottom)
	case TopStart, Top, TopEnd:
		ov = (viewport.Y + padTop) - y
	case RightStart, Right, RightEnd:
		ov = (x + popup.Width) - (viewport.X + viewport.Width - padRight)
	case LeftStart, Left, LeftEnd:
		ov = (viewport.X + padLeft) - x
	}
	if ov < 0 {
		return 0
	}
	return ov
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, -1) || v < lo {
		return lo
	}
	if math.IsInf(v, 1) || v > hi {
		return hi
	}
	return v
}

var overlayBaseStyle = css.Style(
	css.Position("fixed"),
	css.Top(css.Length("var(--fw-ov-y)")),
	css.Left(css.Length("var(--fw-ov-x)")),
)

// PositionedOverlay holds reactive viewport-aware coordinates and placement
// for an overlay popup anchored to another element.
type PositionedOverlay struct {
	anchor    *h.ElRef
	popup     *h.ElRef
	opts      PositionOptions
	x         *rx.Signal[float64]
	y         *rx.Signal[float64]
	placement *rx.Signal[Placement]
	updateFn  func()
}

// PositionOverlay binds popup to anchor using viewport-aware positioning.
// On js/wasm it reads bounding rects from the DOM and listens for scroll
// (capture, passive) and resize events, cleaning up automatically when ctx's
// owner is disposed. On native builds Update is a safe no-op initialized from
// the element refs' current BoundingRect values.
func PositionOverlay(ctx context.Context, anchor, popup *h.ElRef, opts PositionOptions) *PositionedOverlay {
	return platformPositionOverlay(ctx, anchor, popup, opts)
}

func newPositionedOverlay(anchor, popup *h.ElRef, opts PositionOptions, initial OverlayPosition) *PositionedOverlay {
	return &PositionedOverlay{
		anchor:    anchor,
		popup:     popup,
		opts:      opts,
		x:         rx.New(initial.X),
		y:         rx.New(initial.Y),
		placement: rx.New(initial.Placement),
	}
}

// X returns the reactive horizontal offset in pixels, measured from the popup's
// containing block. It equals the viewport offset unless an ancestor of the popup
// has a transform, filter, perspective or contain, which makes that ancestor the
// containing block of the fixed popup.
func (o *PositionedOverlay) X(t *rx.Track) float64 {
	if o == nil {
		return 0
	}
	return o.x.Get(t)
}

// Y returns the reactive vertical offset in pixels, measured from the popup's
// containing block (see X).
func (o *PositionedOverlay) Y(t *rx.Track) float64 {
	if o == nil {
		return 0
	}
	return o.y.Get(t)
}

// Placement returns the reactive resolved placement (reflecting any flip).
func (o *PositionedOverlay) Placement(t *rx.Track) Placement {
	if o == nil {
		var zero Placement
		return zero
	}
	return o.placement.Get(t)
}

// Update recomputes the overlay position from the current DOM geometry.
// Safe no-op on native builds or nil receivers.
func (o *PositionedOverlay) Update() {
	if o == nil || o.updateFn == nil {
		return
	}
	o.updateFn()
}

// Style returns a Strict-CSP composable h.Item positioning the overlay via a
// compiled stylesheet class and reactive CSS custom properties (--fw-ov-x,
// --fw-ov-y) with zero inline style attributes.
//
// The placement is the element's left and top, not a transform. The anim Slide
// and Scale presets (anim.If, anim.Presence) animate the individual CSS
// translate and scale properties, which act on the popup where it is placed:
// a transform would be scaled about the popup's centre together with the
// popup, drifting it away from its anchor for the length of an entrance. The
// popup therefore keeps its placement, and follows coordinate updates, during
// enter, exit and reversal, and a custom anim.Transition may animate
// "transform" without losing it.
func (o *PositionedOverlay) Style() h.Item {
	if o == nil {
		return nil
	}
	items := []h.Item{overlayBaseStyle}
	if o.opts.ZIndex > 0 {
		items = append(items, css.Style(css.ZIndex(o.opts.ZIndex)))
	}
	items = append(items,
		css.BindPx("--fw-ov-x", o.x.Get),
		css.BindPx("--fw-ov-y", o.y.Get),
	)
	return h.Group(items...)
}
