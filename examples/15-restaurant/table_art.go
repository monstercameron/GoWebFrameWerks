package restaurant

import (
	"math"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Chair and table-top marks for the floor plan. The drawing is a 64 x 64 plan
// view: the ring around the table top takes the status colour (--st), and a
// chair fills in for each guest seated, so a glance shows both.

// chair is one seat mark: its top-left corner and size on the 64 x 64 grid.
type chair struct{ X, Y, W, H int }

const (
	chairLong  = 9
	chairShort = 5
)

var (
	tableTop     = css.Style(css.Decls("fill: var(--art-plate); stroke: var(--st); stroke-width: 3; transition: stroke 240ms ease-out"), css.Media(reducedQuery, css.Decls("transition: none")))
	chairEmpty   = css.Style(css.Decls("fill: color-mix(in srgb, var(--art-rim) 16%, transparent); stroke: var(--art-rim); stroke-width: 1.5; transition: fill 200ms ease-out, stroke 200ms ease-out"), css.Media(reducedQuery, css.Decls("transition: none")))
	chairTaken   = css.Style(css.Decls("fill: var(--st); stroke: var(--st)"))
	tableArtBox  = css.Style(css.Decls("display: block; flex: none; width: 64px; height: 64px; overflow: visible"))
	tableArtSlot = css.Style(css.Decls("grid-column: 2; grid-row: 1 / span 4; align-self: center; justify-self: end; display: flex"))
)

// chairSpots places seats around a table of the given shape. Seats are spread
// evenly along the long sides first, so 2 seats face each other and 6 split
// three and three. A stool carries a single seat mark however many it counts.
func chairSpots(shape pos.Shape, seats int) []chair {
	if seats < 1 {
		return nil
	}
	switch shape {
	case pos.Round:
		out := make([]chair, 0, seats)
		for i := 0; i < seats; i++ {
			a := -math.Pi/2 + 2*math.Pi*float64(i)/float64(seats)
			s, c := math.Sincos(a)
			out = append(out, chair{X: int(math.Round(32+26*c)) - chairLong/2, Y: int(math.Round(32+26*s)) - chairLong/2, W: chairLong, H: chairLong})
		}
		return out
	case pos.Stool:
		return []chair{{X: 32 - chairLong/2, Y: 32 - chairLong/2, W: chairLong, H: chairLong}}
	case pos.Rect:
		top := (seats + 1) / 2
		out := make([]chair, 0, seats)
		for i := 0; i < top; i++ {
			out = append(out, chair{X: spread(i, top, 12, 52) - chairLong/2, Y: 12, W: chairLong, H: chairShort})
		}
		for i := 0; i < seats-top; i++ {
			out = append(out, chair{X: spread(i, seats-top, 12, 52) - chairLong/2, Y: 47, W: chairLong, H: chairShort})
		}
		return out
	}
	// Square: one seat to a side in turn, top and bottom first.
	sides := [4]int{}
	for i := 0; i < seats; i++ {
		sides[i%4]++
	}
	out := make([]chair, 0, seats)
	for i := 0; i < sides[0]; i++ {
		out = append(out, chair{X: spread(i, sides[0], 20, 44) - chairLong/2, Y: 7, W: chairLong, H: chairShort})
	}
	for i := 0; i < sides[1]; i++ {
		out = append(out, chair{X: spread(i, sides[1], 20, 44) - chairLong/2, Y: 52, W: chairLong, H: chairShort})
	}
	for i := 0; i < sides[2]; i++ {
		out = append(out, chair{X: 7, Y: spread(i, sides[2], 20, 44) - chairLong/2, W: chairShort, H: chairLong})
	}
	for i := 0; i < sides[3]; i++ {
		out = append(out, chair{X: 52, Y: spread(i, sides[3], 20, 44) - chairLong/2, W: chairShort, H: chairLong})
	}
	return out
}

// spread returns the i-th of count evenly spaced centres between lo and hi.
func spread(i, count, lo, hi int) int {
	if count <= 1 {
		return (lo + hi) / 2
	}
	return lo + (hi-lo)*i/(count-1)
}

// tableArt draws a table's plan view. The covers getter decides how many seat
// marks are filled, so the drawing follows the party without being rebuilt.
func tableArt(shape pos.Shape, seats int, covers rx.Getter[int]) h.Node {
	items := []h.Item{h.ViewBox("0 0 64 64"), h.Aria("hidden", "true"), tableArtBox}
	for i, c := range chairSpots(shape, seats) {
		i := i
		items = append(items, h.SVGRect(chairEmpty, css1(func(tr *rx.Track) bool { return covers(tr) > i }, chairTaken),
			h.Attr("x", n(c.X)), h.Attr("y", n(c.Y)), h.Width(n(c.W)), h.Height(n(c.H)), h.Attr("rx", n(min(c.W, c.H)/2))))
	}
	switch shape {
	case pos.Round:
		items = append(items, h.Circle(tableTop, h.Attr("cx", "32"), h.Attr("cy", "32"), h.R("16")))
	case pos.Stool:
		items = append(items, h.Circle(tableTop, h.Attr("cx", "32"), h.Attr("cy", "32"), h.R("11")))
	case pos.Rect:
		items = append(items, h.SVGRect(tableTop, h.Attr("x", "6"), h.Attr("y", "20"), h.Width("52"), h.Height("24"), h.Attr("rx", "5")))
	default:
		items = append(items, h.SVGRect(tableTop, h.Attr("x", "17"), h.Attr("y", "17"), h.Width("30"), h.Height("30"), h.Attr("rx", "5")))
	}
	return h.Svg(items...)
}
