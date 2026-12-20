package restaurant

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

// iconStroke keeps every icon's line at 2 CSS pixels whatever size the icon is
// drawn at, so 12, 16 and 24 px icons share one weight and the line lands on
// whole device pixels at 1x and 2x alike.
var iconStroke = css.Style(css.Decls("vector-effect: non-scaling-stroke"))

// iconPaths are 24x24 stroke icons drawn for this app. They are inline SVG
// built with the h package, so they need no font, no file and no CDN.
var iconPaths = map[string]string{
	"floor":     "M3 3h8v8H3zM13 3h8v5h-8zM13 10h8v11h-8zM3 13h8v8H3z",
	"kitchen":   "M12 3c1 3 4 4 4 8a4 4 0 0 1-8 0c0-1.5.5-2.5 1.5-3.5C10 9 11 10 11 11c0-3-1-5 1-8zM6 20h12",
	"bar":       "M4 4h16l-8 9zM12 13v7M8 20h8",
	"reports":   "M4 20V10M10 20V4M16 20v-8M22 20H2",
	"history":   "M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5M12 7v5l3 2",
	"sim":       "M5 4l14 8-14 8z",
	"settings":  "M4 6h10M18 6h2M4 12h2M10 12h10M4 18h12M20 18h0M16 4v4M8 10v4M18 16v4",
	"user":      "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0",
	"check":     "M5 12.5l4.5 4.5L19 7",
	"alert":     "M12 3l10 18H2zM12 10v5M12 18h0",
	"clock":     "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2",
	"plus":      "M12 5v14M5 12h14",
	"minus":     "M5 12h14",
	"trash":     "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13",
	"undo":      "M9 14L4 9l5-5M4 9h10a6 6 0 0 1 0 12h-4",
	"redo":      "M15 14l5-5-5-5M20 9H10a6 6 0 0 0 0 12h4",
	"search":    "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM21 21l-5-5",
	"receipt":   "M6 3h12v18l-3-2-3 2-3-2-3 2zM9 8h6M9 12h6",
	"card":      "M3 6h18v12H3zM3 10h18M7 15h3",
	"cash":      "M3 7h18v10H3zM12 14.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z",
	"split":     "M12 4v6M12 10l-6 6v4M12 10l6 6v4",
	"print":     "M7 9V3h10v6M7 17H4v-7h16v7h-3M7 14h10v7H7z",
	"x":         "M6 6l12 12M18 6L6 18",
	"chevron":   "M9 5l7 7-7 7",
	"chevron-l": "M15 5l-7 7 7 7",
	"circle":    "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z",
	"merge":     "M4 4v6l8 6 8-6V4M12 16v5",
	"move":      "M5 12h14M13 6l6 6-6 6",
	"bell":      "M6 17V11a6 6 0 0 1 12 0v6l2 2H4zM10 21h4",
	"flame":     "M12 3c1 3 4 4 4 8a4 4 0 0 1-8 0c0-1.5.5-2.5 1.5-3.5C10 9 11 10 11 11c0-3-1-5 1-8z",
	"note":      "M5 4h14v12l-4 4H5zM15 20v-4h4M8 9h8M8 13h4",
	"lock":      "M6 11h12v9H6zM8 11V8a4 4 0 0 1 8 0v3",
	"sun":       "M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 2v2M12 20v2M4 12H2M22 12h-2M5 5l1.5 1.5M17.5 17.5L19 19M19 5l-1.5 1.5M6.5 17.5L5 19",
	"moon":      "M20 14a8 8 0 1 1-10-10 6.5 6.5 0 0 0 10 10z",
	"globe":     "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18",
	"pause":     "M8 5v14M16 5v14",
	"pulse":     "M3 12h4l3-8 4 16 3-8h4",
	"table":     "M4 9h16M6 9v10M18 9v10M4 5h16v4H4z",
	"fire":      "M12 3c1 3 4 4 4 8a4 4 0 0 1-8 0c0-1.5.5-2.5 1.5-3.5C10 9 11 10 11 11c0-3-1-5 1-8z",
	"hourglass": "M6 3h12M6 21h12M7 3c0 6 5 6 5 9s-5 3-5 9M17 3c0 6-5 6-5 9s5 3 5 9",
	"sparkles":  "M12 3l2 6 6 2-6 2-2 6-2-6-6-2 6-2z",
	"keyboard":  "M3 6h18v12H3zM7 10h0M11 10h0M15 10h0M18 10h0M7 14h10",
	"list":      "M8 6h13M8 12h13M8 18h13M3 6h0M3 12h0M3 18h0",
	"star":      "M12 3l2.8 5.7 6.2.9-4.5 4.4 1 6.2L12 17.3 6.5 20.2l1-6.2L3 9.6l6.2-.9z",
}

// icon renders a decorative icon; the surrounding control carries the name.
func icon(name string, extra ...h.Item) h.Node {
	items := []h.Item{h.ViewBox("0 0 24 24"), h.Fill("none"), h.Stroke("currentColor"), h.StrokeWidth("2"),
		h.Attr("stroke-linecap", "round"), h.Attr("stroke-linejoin", "round"), h.Aria("hidden", "true"),
		iconBase, h.Path(iconStroke, h.D(iconPaths[name]))}
	return h.Svg(append(items, extra...)...)
}

// statusIcon pairs each table status with a distinct glyph, so status is never
// carried by colour alone.
var statusIcon = [...]string{"circle", "bell", "user", "note", "hourglass", "table", "receipt", "check", "sparkles"}

var _ = css.Px

// backIcon points toward the start of the line: left in English and Spanish,
// right in Arabic.
func backIcon(ctx context.Context) h.Node {
	return h.Key(i18n.Locale(ctx), func(_ context.Context, loc string) h.Node {
		if loc == "ar" {
			return icon("chevron")
		}
		return icon("chevron-l")
	})
}
