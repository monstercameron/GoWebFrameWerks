package h

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

// StaticResumeAttr is the HTML attribute marking an immutable subtree that
// client-side hydration may skip in O(1) without descending into its children.
const StaticResumeAttr = "data-fw-static"

// StaticAttr returns data-fw-static="1" for direct use on element builders
// (for example: h.Article(h.StaticAttr(), ...)).
func StaticAttr() Item {
	return Attr(StaticResumeAttr, "1")
}

// Static marks an immutable UI subtree with data-fw-static="1" so hydration
// skips descending into its DOM children in O(1).
//
// If node is an *view.ElementNode, Static returns a shallow copy with
// data-fw-static="1" appended (preserving existing attributes without mutating
// the original node or duplicating the attribute). Otherwise it wraps node in
// <div data-fw-static="1">...</div>. A nil node returns None().
func Static(node Node) Node {
	if node == nil {
		return None()
	}
	if el, ok := node.(*view.ElementNode); ok {
		if el == nil {
			return None()
		}
		for _, it := range el.Items {
			if a, ok := it.(view.Attr); ok && a.Name == StaticResumeAttr && a.Set && a.Value == "1" {
				return el
			}
		}
		items := make([]Item, len(el.Items)+1)
		copy(items, el.Items)
		items[len(el.Items)] = StaticAttr()
		return &view.ElementNode{
			Tag:     el.Tag,
			Items:   items,
			SafeTag: el.SafeTag,
		}
	}
	return elem("div", StaticAttr(), node)
}
