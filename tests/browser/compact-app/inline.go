package compactapp

import "github.com/monstercameron/GoWebFrameWerks/h"

// inlineIcons repeats each icon's shapes at every use.
func inlineIcons() icons {
	draw := func(d string, items ...h.Item) h.Node {
		all := append(items, h.Attr("width", "1em"), h.Attr("height", "1em"), h.ViewBox("0 0 24 24"),
			h.Path(h.Attr("d", d), h.Attr("fill", "currentColor")))
		return h.Svg(all...)
	}
	return icons{
		sprite: h.None(),
		check:  func() h.Node { return draw(checkPath, h.Aria("hidden", "true")) },
		remove: func() h.Node { return draw(removePath, h.Role("img"), h.Aria("label", "Remove")) },
	}
}
