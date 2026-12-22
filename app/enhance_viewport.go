package app

import (
	"math"
	"strconv"
	"strings"
)

// viewportEdge is one side of an EnhanceOnViewport rootMargin: a length in
// pixels, or a percentage of the viewport width (left, right) or height
// (top, bottom).
type viewportEdge struct {
	value   float64
	percent bool
}

func (e viewportEdge) resolve(size float64) float64 {
	if e.percent {
		return e.value * size / 100
	}
	return e.value
}

// viewportMargin is a parsed rootMargin with the CSS shorthand already
// expanded to four sides. The zero value is a margin of 0.
type viewportMargin struct {
	top, right, bottom, left viewportEdge
}

// parseRootMargin reads a CSS-style rootMargin of one to four lengths, such as
// "200px" or "10% 0px". Unitless numbers are read as pixels. A malformed value
// yields the zero margin, which matches how an invalid rootMargin is treated
// by the IntersectionObserver fallback path.
func parseRootMargin(s string) viewportMargin {
	fields := strings.Fields(s)
	if len(fields) == 0 || len(fields) > 4 {
		return viewportMargin{}
	}
	var e [4]viewportEdge
	for i, f := range fields {
		edge, ok := parseViewportEdge(f)
		if !ok {
			return viewportMargin{}
		}
		e[i] = edge
	}
	switch len(fields) {
	case 1:
		return viewportMargin{top: e[0], right: e[0], bottom: e[0], left: e[0]}
	case 2:
		return viewportMargin{top: e[0], right: e[1], bottom: e[0], left: e[1]}
	case 3:
		return viewportMargin{top: e[0], right: e[1], bottom: e[2], left: e[1]}
	default:
		return viewportMargin{top: e[0], right: e[1], bottom: e[2], left: e[3]}
	}
}

func parseViewportEdge(tok string) (viewportEdge, bool) {
	percent := strings.HasSuffix(tok, "%")
	if percent {
		tok = strings.TrimSuffix(tok, "%")
	} else {
		tok = strings.TrimSuffix(tok, "px")
	}
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return viewportEdge{}, false
	}
	return viewportEdge{value: v, percent: percent}, true
}

// viewportRect is a client rectangle in CSS pixels, as returned by
// getBoundingClientRect.
type viewportRect struct {
	top, right, bottom, left float64
}

// intersectsViewport reports whether r overlaps the vw by vh viewport grown by
// m, with edge contact counting as overlap as it does for IntersectionObserver.
// An empty rectangle (a display:none element reports all zeros) never counts,
// so the caller falls back to the observer for it.
func intersectsViewport(r viewportRect, vw, vh float64, m viewportMargin) bool {
	if r.right == r.left && r.bottom == r.top {
		return false
	}
	top := -m.top.resolve(vh)
	bottom := vh + m.bottom.resolve(vh)
	left := -m.left.resolve(vw)
	right := vw + m.right.resolve(vw)
	return r.bottom >= top && r.top <= bottom && r.right >= left && r.left <= right
}
