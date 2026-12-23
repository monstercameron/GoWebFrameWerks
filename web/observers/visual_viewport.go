package observers

// VisualViewportEntry is the part of the page that a person sees, in CSS pixels
// of the page. An on-screen keyboard makes it smaller, and so does zooming in
// with two fingers. Neither changes ViewportSize.
type VisualViewportEntry struct {
	// Width and Height are the size of the visible part.
	Width  float64
	Height float64
	// OffsetTop and OffsetLeft are the distance from the top left corner of the
	// layout viewport, where position: fixed starts, to the visible part.
	OffsetTop  float64
	OffsetLeft float64
	// Scale is the zoom of a pinch gesture, and 1 without one.
	Scale float64
	// Covered is how far something at the lower edge of the layout viewport must
	// move up to stand above the on-screen keyboard: use it as the bottom of a
	// fixed element. It is 0 when there is no keyboard, also while a person only
	// zooms in and the lower edge is out of sight for that reason.
	Covered float64
}

// scrollbarMax is the largest difference in pixels that is not a keyboard: a
// scrollbar that takes up space (at most 17px), or rounding.
const scrollbarMax = 24

// layoutViewport is the box that position: fixed uses. inner is
// window.innerWidth and innerHeight, client is documentElement.clientWidth and
// clientHeight, or zero when it is not known.
//
// Neither is right everywhere. inner includes scrollbars, and Safari on iOS
// makes it smaller while a person zooms in. client leaves out the space that a
// phone browser gains when its address bar slides away.
func layoutViewport(inner, client SizeEntry) SizeEntry {
	if client.Width <= 0 || client.Height <= 0 {
		return inner
	}
	if client.Width > inner.Width+1 {
		return client // zoomed in on iOS
	}
	out := inner
	if inner.Width-client.Width <= scrollbarMax {
		out.Width = client.Width
	}
	if d := inner.Height - client.Height; d > 0 && d <= scrollbarMax {
		out.Height = client.Height
	}
	return out
}

// coveredPixels is VisualViewportEntry.Covered for the visible part v.
//
// Zooming keeps the shape of the visible part, and a keyboard takes away height
// only. So the width says how high the visible part would be without a keyboard.
// Scale is not used: a page wider than the screen starts with a scale below 1.
func coveredPixels(layout SizeEntry, v VisualViewportEntry) float64 {
	if layout.Width <= 0 || layout.Height <= 0 || v.Width <= 0 {
		return 0
	}
	if keyboard := layout.Height - v.Height*layout.Width/v.Width; keyboard <= scrollbarMax {
		return 0
	}
	// The visible part can be moved down inside the layout viewport, and then the
	// keyboard covers less of it. Safari reports offsets below 0 while it bounces.
	return max(0, layout.Height-max(0, v.OffsetTop)-v.Height)
}

// wholeViewport is the entry of a page that nothing covers and nobody zooms.
func wholeViewport(layout SizeEntry) VisualViewportEntry {
	return VisualViewportEntry{Width: layout.Width, Height: layout.Height, Scale: 1}
}
