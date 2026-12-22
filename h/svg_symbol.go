package h

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// SVGSymbol is an SVG drawing that a page defines once and draws many times.
// SVGSprite writes its definition as a <symbol>, and Use and UseLabelled draw
// it with a <use> element that refers to the definition by id, so a repeated
// icon costs two elements instead of a copy of its shapes. Make one with
// NewSVGSymbol, usually in a package variable.
type SVGSymbol struct {
	id      string
	viewBox string
	content []Item
}

// NewSVGSymbol returns a symbol with the given id, viewBox and content (shapes
// and attributes of the <symbol> element). The id is shared with every other id
// of the page, so give it a prefix such as "icon-". It must start with an ASCII
// letter and hold only letters, digits, "-", "_" and "."; a dev build panics
// with FW-SEC-UNSAFE-ATTR on any other id, and a production build returns a
// symbol that renders nothing.
//
// Shapes that should follow the text color of each use set it on themselves,
// for example with fill="currentColor".
func NewSVGSymbol(id, viewBox string, content ...Item) SVGSymbol {
	if !validSymbolID(id) {
		if !isProduction {
			panic(errcode.New(errcode.SecUnsafeAttr, "h.NewSVGSymbol: invalid symbol id", nil))
		}
		return SVGSymbol{}
	}
	return SVGSymbol{id: id, viewBox: viewBox, content: content}
}

func validSymbolID(id string) bool {
	if id == "" || !isASCIILetter(id[0]) {
		return false
	}
	for i := 1; i < len(id); i++ {
		if c := id[i]; !isASCIIAlnum(c) && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

// ID returns the id of the <symbol> element, or "" for a symbol that renders
// nothing.
func (s SVGSymbol) ID() string { return s.id }

// SVGSprite renders the definitions of symbols in one hidden <svg>. Render it
// once per page, in markup that is always present, such as the root layout;
// the uses may be anywhere in the document, before or after it, including
// streamed and client-rendered parts. A symbol listed twice is written once.
// Items are added to the <svg> element.
//
// The sprite is hidden with display="none", which needs no style under a strict
// CSP. Browsers do not paint a gradient, mask or clip path that is defined
// inside a hidden SVG, so a drawing that refers to one by url(#...) must stay
// inline. A <use> inside a shadow root does not find a sprite outside it.
func SVGSprite(symbols []SVGSymbol, items ...Item) Node {
	all := make([]Item, 0, len(symbols)+len(items)+5)
	all = append(all,
		strAttr("aria-hidden", "true"),
		strAttr("focusable", "false"),
	)
	all = appendUnlessSet(all, items, "width", "0")
	all = appendUnlessSet(all, items, "height", "0")
	all = appendUnlessSet(all, items, "display", "none")
	all = append(all, items...)
	seen := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		if s.id == "" || seen[s.id] {
			continue
		}
		seen[s.id] = true
		def := make([]Item, 0, len(s.content)+2)
		def = append(def, strAttr("id", s.id))
		if s.viewBox != "" {
			def = append(def, strAttr("viewBox", s.viewBox))
		}
		all = append(all, elem("symbol", append(def, s.content...)...))
	}
	return Svg(all...)
}

// Use draws the symbol as a decoration: the <svg> is hidden from assistive
// technology, so the text beside it must carry the meaning. It is 1em square
// unless items or CSS size it, and items (classes, attributes, events) apply to
// the <svg> element.
func (s SVGSymbol) Use(items ...Item) Node {
	return s.use(items, strAttr("aria-hidden", "true"))
}

// UseLabelled draws the symbol as an image named label, for an icon that carries
// meaning on its own, such as the only content of a button. It is sized like
// Use. An empty label draws a decoration, as Use does.
func (s SVGSymbol) UseLabelled(label string, items ...Item) Node {
	if strings.TrimSpace(label) == "" {
		return s.Use(items...)
	}
	return s.use(items, strAttr("role", "img"), strAttr("aria-label", label))
}

func (s SVGSymbol) use(items []Item, a11y ...Item) Node {
	if s.id == "" {
		return None()
	}
	all := make([]Item, 0, len(items)+len(a11y)+4)
	all = append(all, a11y...)
	all = append(all, strAttr("focusable", "false"))
	all = appendUnlessSet(all, items, "width", "1em")
	all = appendUnlessSet(all, items, "height", "1em")
	all = append(all, items...)
	all = append(all, elem("use", Href("#"+s.id)))
	return Svg(all...)
}

// appendUnlessSet appends the attribute name=value to dst unless items set name,
// so a default never becomes a second attribute of the same name.
func appendUnlessSet(dst, items []Item, name, value string) []Item {
	for _, it := range items {
		if a, ok := it.(view.Attr); ok && strings.EqualFold(a.Name, name) {
			return dst
		}
	}
	return append(dst, strAttr(name, value))
}
