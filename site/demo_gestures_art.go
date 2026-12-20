package main

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// Artwork for demo 15: a dimensioned drawing of a turned shaft for the zoom
// plate, and the small file icons for the drop plate. Every shape takes its
// colours from the site's CSS variables, so both themes read, and every stroke
// is non-scaling so it stays a hairline at any zoom.

const (
	drawW = 400.0 // drawing width in user units; the shaft scale is 2 units per mm
	drawH = 200.0
)

var (
	aSheet     = sx("fill: var(--fw-bg); stroke: var(--fw-border-strong); stroke-width: 1px; vector-effect: non-scaling-stroke")
	aFrame     = sx("fill: none; stroke: var(--fw-steel); stroke-width: 0.75px; vector-effect: non-scaling-stroke")
	aBody      = sx("fill: var(--fw-surface-alt); stroke: var(--fw-fg); stroke-width: 1.6px; stroke-linejoin: round; vector-effect: non-scaling-stroke")
	aEdge      = sx("fill: none; stroke: var(--fw-fg-soft); stroke-width: 1px; vector-effect: non-scaling-stroke")
	aHair      = sx("fill: none; stroke: var(--fw-steel); stroke-width: 0.75px; vector-effect: non-scaling-stroke")
	aHatch     = sx("fill: none; stroke: var(--fw-steel); stroke-width: 0.9px; vector-effect: non-scaling-stroke")
	aCentre    = sx("fill: none; stroke: var(--fw-red); stroke-width: 0.9px; stroke-dasharray: 9 2.5 2 2.5; vector-effect: non-scaling-stroke")
	aDim       = sx("fill: none; stroke: var(--fw-blue); stroke-width: 1px; vector-effect: non-scaling-stroke")
	aDimFill   = sx("fill: var(--fw-blue); stroke: none")
	aText      = sx("fill: var(--fw-fg-soft); font-family: var(--fw-font-code); font-size: 6px")
	aTextDim   = sx("fill: var(--fw-blue); font-family: var(--fw-font-code); font-size: 7.5px; font-weight: 600")
	aTextBig   = sx("fill: var(--fw-fg); font-family: var(--fw-font-display); font-size: 8px; font-weight: 600")
	aDrawing   = sx("display: block; width: 100%; height: 100%")
	previewFit = sx("object-fit: contain")

	aMiniPart = sx("fill: var(--fw-fg-soft); stroke: none")
	aMiniView = sx("fill: var(--fw-accent-tint); stroke: var(--fw-blue); stroke-width: 1px; vector-effect: non-scaling-stroke")

	aIconBody  = sx("fill: var(--fw-bg); stroke: var(--fw-fg-soft); stroke-width: 1.4px; stroke-linejoin: round")
	aIconFold  = sx("fill: var(--fw-surface-alt); stroke: var(--fw-fg-soft); stroke-width: 1.4px; stroke-linejoin: round")
	aIconInk   = sx("fill: none; stroke: var(--fw-muted); stroke-width: 1.6px; stroke-linecap: round")
	aIconSolid = sx("fill: var(--fw-steel); stroke: none")
	aIconBad   = sx("fill: var(--fw-rose-tint); stroke: var(--fw-red); stroke-width: 1.6px; stroke-linecap: round")
	aIconText  = sx("fill: var(--fw-fg-soft); font-family: var(--fw-font-code); font-size: 8px; font-weight: 600")
	aTray      = sx("fill: none; stroke: var(--fw-muted); stroke-width: 1.6px; stroke-linecap: round; stroke-linejoin: round")
)

// num writes a drawing coordinate with at most two decimals.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func svgLine(cls h.Item, x1, y1, x2, y2 float64) h.Node {
	return h.Line(cls, h.Attr("x1", num(x1)), h.Attr("y1", num(y1)), h.Attr("x2", num(x2)), h.Attr("y2", num(y2)))
}

func svgPath(cls h.Item, d string) h.Node { return h.Path(cls, h.Attr("d", d)) }

func svgText(cls h.Item, x, y float64, anchor, s string, extra ...h.Item) h.Node {
	items := append([]h.Item{cls, h.Attr("x", num(x)), h.Attr("y", num(y)), h.Attr("text-anchor", anchor), h.T(s)}, extra...)
	return h.Elem("text", items...)
}

// arrowHead is a filled dimension arrow whose tip sits at (x, y) and points
// along (dx, dy), a unit axis direction.
func arrowHead(x, y, dx, dy float64) h.Node {
	const long, half = 5.0, 1.6
	bx, by := x-dx*long, y-dy*long
	px, py := -dy*half, dx*half
	pts := num(x) + "," + num(y) + " " + num(bx+px) + "," + num(by+py) + " " + num(bx-px) + "," + num(by-py)
	return h.Polygon(aDimFill, h.Attr("points", pts))
}

// dimH is a horizontal dimension line from x1 to x2 at height y, with arrows
// on both ends.
func dimH(x1, x2, y float64) []h.Item {
	return []h.Item{svgLine(aDim, x1, y, x2, y), arrowHead(x1, y, -1, 0), arrowHead(x2, y, 1, 0)}
}

// dimV is the vertical counterpart of dimH.
func dimV(x, y1, y2 float64) []h.Item {
	return []h.Item{svgLine(aDim, x, y1, x, y2), arrowHead(x, y1, 0, -1), arrowHead(x, y2, 0, 1)}
}

// hatchPath is a 45 degree hatch clipped to a rectangle, as one path.
func hatchPath(x0, y0, x1, y1, step float64) string {
	var b strings.Builder
	for c := x0 + y0 + step; c < x1+y1; c += step {
		lo, hi := max(x0, c-y1), min(x1, c-y0)
		if lo >= hi {
			continue
		}
		b.WriteString("M" + num(lo) + "," + num(c-lo) + "L" + num(hi) + "," + num(c-hi))
	}
	return b.String()
}

// shaftOutline is the turned part: three diameters with end chamfers, drawn
// about the centre line y = 100.
const shaftOutline = "M70,78 L73,75 L150,75 L150,82 L250,82 L250,78 L327,78 L330,81 L330,119 L327,122 L250,122 L250,118 L150,118 L150,125 L73,125 L70,122 Z"

// shaftDrawing returns the children of the zoom plate's SVG: a drawing sheet
// with a ruler frame, a turned shaft with a hatched section, a thread, a
// keyseat, a centre line, dimensions and a title block.
func shaftDrawing() []h.Item {
	out := make([]h.Item, 0, 160)
	add := func(n ...h.Item) { out = append(out, n...) }

	// Sheet, double frame and ruler ticks every 10 units along the top and left.
	add(h.SVGRect(aSheet, h.Attr("x", "4"), h.Attr("y", "4"), h.Attr("width", "392"), h.Attr("height", "192")),
		h.SVGRect(aFrame, h.Attr("x", "10"), h.Attr("y", "10"), h.Attr("width", "380"), h.Attr("height", "180")))
	var ticks, left strings.Builder
	for x := 10; x <= 390; x += 10 {
		l := 2.5
		if x%50 == 0 {
			l = 5
		}
		ticks.WriteString("M" + strconv.Itoa(x) + ",10 L" + strconv.Itoa(x) + "," + num(10+l))
		ticks.WriteString("M" + strconv.Itoa(x) + ",190 L" + strconv.Itoa(x) + "," + num(190-l))
	}
	for y := 10; y <= 190; y += 10 {
		l := 2.5
		if y%50 == 0 {
			l = 5
		}
		left.WriteString("M10," + strconv.Itoa(y) + " L" + num(10+l) + "," + strconv.Itoa(y))
		left.WriteString("M390," + strconv.Itoa(y) + " L" + num(390-l) + "," + strconv.Itoa(y))
	}
	add(svgPath(aFrame, ticks.String()), svgPath(aFrame, left.String()))
	for _, x := range []int{50, 100, 150, 200, 250, 300, 350} {
		add(svgText(aText, float64(x), 21, "middle", strconv.Itoa(x)))
	}

	// The part: body, chamfer edges, hatched local section, keyseat, thread.
	add(svgPath(aBody, shaftOutline),
		svgLine(aEdge, 73, 75, 73, 125), svgLine(aEdge, 327, 78, 327, 122),
		svgPath(aHatch, hatchPath(80, 75, 140, 125, 5)),
		svgLine(aEdge, 80, 75, 80, 125), svgLine(aEdge, 140, 75, 140, 125),
		h.SVGRect(aEdge, h.Attr("x", "175"), h.Attr("y", "94"), h.Attr("width", "60"), h.Attr("height", "12"), h.Attr("rx", "6")),
		svgLine(aHair, 175, 100, 235, 100))
	var thread strings.Builder
	for x := 254; x <= 324; x += 4 {
		thread.WriteString("M" + strconv.Itoa(x) + ",78 L" + strconv.Itoa(x) + ",80.5 M" + strconv.Itoa(x) + ",119.5 L" + strconv.Itoa(x) + ",122")
	}
	add(svgPath(aHair, thread.String()), svgLine(aHair, 250, 80.5, 327, 80.5), svgLine(aHair, 250, 119.5, 327, 119.5))

	// Centre lines.
	add(svgLine(aCentre, 54, 100, 346, 100), svgLine(aCentre, 205, 86, 205, 114))

	// Diameter dimension on the left, with its extension lines and a vertical label.
	add(svgLine(aDim, 66, 75, 42, 75), svgLine(aDim, 66, 125, 42, 125))
	add(dimV(48, 75, 125)...)
	add(svgText(aTextDim, 41, 100, "middle", "Ø25.00 h6", h.Attr("transform", "rotate(-90 41 100)")))

	// Leaders: the middle diameter and the thread.
	add(svgLine(aDim, 200, 62, 200, 82), arrowHead(200, 82, 0, 1), svgText(aTextDim, 188, 58, "start", "Ø18.00 g6"))
	add(svgLine(aDim, 300, 78, 318, 58), svgLine(aDim, 318, 58, 372, 58), arrowHead(300, 78, -0.6, 0.8), svgText(aTextDim, 322, 55, "start", "M22×1.5 6g"))

	// Length dimensions: three segments and the overall length.
	add(svgLine(aDim, 70, 128, 70, 156), svgLine(aDim, 150, 128, 150, 142), svgLine(aDim, 250, 128, 250, 142), svgLine(aDim, 330, 125, 330, 156))
	add(dimH(70, 150, 138)...)
	add(dimH(150, 250, 138)...)
	add(dimH(250, 330, 138)...)
	add(svgText(aTextDim, 110, 135, "middle", "40.0"), svgText(aTextDim, 200, 135, "middle", "50.0"), svgText(aTextDim, 290, 135, "middle", "40.0"))
	add(dimH(70, 330, 153)...)
	add(svgText(aTextDim, 200, 150, "middle", "130.0 ±0.1"))

	// Notes and the surface finish mark.
	add(svgPath(aEdge, "M128,66 L132,70 L138,60 L160,60"), svgText(aText, 140, 57, "start", "Ra 0.8"),
		svgText(aText, 205, 113, "middle", "KEYSEAT 4 × 2.5"),
		svgText(aText, 110, 71, "middle", "SECTION A-A"),
		svgText(aText, 72, 186, "start", "ALL DIMENSIONS IN mm"))

	// Title block.
	add(h.SVGRect(aFrame, h.Attr("x", "262"), h.Attr("y", "166"), h.Attr("width", "124"), h.Attr("height", "20")),
		svgLine(aFrame, 342, 166, 342, 186), svgLine(aFrame, 262, 176, 342, 176),
		svgText(aTextBig, 267, 174, "start", "SHAFT 04-B"), svgText(aText, 267, 183, "start", "ISO 2768-m · h6 / g6"),
		svgText(aText, 364, 172, "middle", "SCALE"), svgText(aTextBig, 364, 183, "middle", "2:1"))
	return out
}

// shaftMini is the minimap silhouette of the part, in drawing coordinates.
func shaftMini() h.Node {
	return svgPath(aMiniPart, shaftOutline)
}

// fileIcon is the type icon of a dropped file: a page with a folded corner and
// a glyph for pictures, text or data. A rejected file gets a red barred circle.
func fileIcon(kind, ext string, rejected bool) h.Node {
	items := []h.Item{h.Attr("viewBox", "0 0 36 44"), h.Attr("width", "30"), h.Attr("height", "37"), h.Aria("hidden", "true"),
		svgPath(aIconBody, "M5,2 H22 L32,12 V42 H5 Z"), svgPath(aIconFold, "M22,2 V12 H32")}
	switch kind {
	case "image":
		items = append(items, h.Circle(aIconSolid, h.Attr("cx", "14"), h.Attr("cy", "21"), h.Attr("r", "3")),
			svgPath(aIconSolid, "M9,38 L16,27 L21,33 L25,29 L29,38 Z"))
	case "text":
		items = append(items, svgPath(aIconInk, "M10,22 H27 M10,27 H24 M10,32 H27 M10,37 H20"))
	default:
		x := 18.5
		if rejected {
			x = 16
		}
		items = append(items, svgText(aIconText, x, 28, "middle", ext))
	}
	if rejected {
		items = append(items, h.Circle(aIconBad, h.Attr("cx", "27"), h.Attr("cy", "36"), h.Attr("r", "7")),
			svgPath(aIconBad, "M22,41 L32,31"))
	}
	return h.Svg(items...)
}

// trayIcon is the upload tray drawn above the drop zone's text.
func trayIcon() h.Node {
	return h.Svg(h.Attr("viewBox", "0 0 32 28"), h.Attr("width", "32"), h.Attr("height", "28"), h.Aria("hidden", "true"),
		svgPath(aTray, "M16,18 V3 M9,9 L16,2 L23,9 M3,17 V24 H29 V17"))
}

// fileKind sorts a dropped file for its icon and its extension label.
func fileKind(name, mime string) (kind, ext string) {
	ext = "FILE"
	if i := strings.LastIndexByte(name, '.'); i >= 0 && i < len(name)-1 {
		ext = strings.ToUpper(name[i+1:])
		if len(ext) > 4 {
			ext = ext[:4]
		}
	}
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image", ext
	case strings.HasPrefix(mime, "text/"), strings.HasSuffix(name, ".csv"), strings.HasSuffix(name, ".json"):
		return "text", ext
	}
	return "other", ext
}
