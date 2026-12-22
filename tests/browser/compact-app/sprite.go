package compactapp

import "github.com/monstercameron/GoWebFrameWerks/h"

var (
	checkSymbol  = h.NewSVGSymbol("icon-check", "0 0 24 24", h.Path(h.Attr("d", checkPath), h.Attr("fill", "currentColor")))
	removeSymbol = h.NewSVGSymbol("icon-remove", "0 0 24 24", h.Path(h.Attr("d", removePath), h.Attr("fill", "currentColor")))
)

// spriteIcons defines each icon once and refers to it.
func spriteIcons() icons {
	return icons{
		sprite: h.SVGSprite([]h.SVGSymbol{checkSymbol, removeSymbol}),
		check:  func() h.Node { return checkSymbol.Use() },
		remove: func() h.Node { return removeSymbol.UseLabelled("Remove") },
	}
}
