package cdp

import "context"

// Color is a DOM.RGBA colour. A is the opacity; zero leaves it out of the
// protocol message, which then reads the colour as opaque.
type Color struct {
	R int     `json:"r"`
	G int     `json:"g"`
	B int     `json:"b"`
	A float64 `json:"a,omitempty"`
}

// OverlayHighlightRect draws a highlight over a rectangle of the page, in CSS
// pixels, until OverlayHideHighlight is called.
func (s *Session) OverlayHighlightRect(ctx context.Context, x, y, width, height float64, fill, outline Color) error {
	return s.Call(ctx, "Overlay.highlightRect", map[string]any{
		"x": x, "y": y, "width": width, "height": height,
		"color": fill, "outlineColor": outline,
	}, nil)
}

// OverlayHideHighlight removes the highlight drawn by OverlayHighlightRect.
func (s *Session) OverlayHideHighlight(ctx context.Context) error {
	return s.Call(ctx, "Overlay.hideHighlight", nil, nil)
}
