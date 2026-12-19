//go:build !js || !wasm

package testkit

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
)

type ssrIndex struct {
	elements     map[string]*domNode
	openMarkers  map[string]*domNode
	closeMarkers map[string]*domNode
}

func isSSRBoundaryElement(n *domNode) bool {
	if n == nil || n.kind != kindElement || n.attrs["data-fw"] != "" {
		return false
	}
	if n.attrs[app.RenderStaticAttr] == "1" {
		return true
	}
	if name := n.attrs[app.IslandAttrName]; name != "" && app.IsValidIslandName(name) {
		return true
	}
	return false
}

func buildSSRIndex(root *domNode) *ssrIndex {
	idx := &ssrIndex{
		elements:     make(map[string]*domNode),
		openMarkers:  make(map[string]*domNode),
		closeMarkers: make(map[string]*domNode),
	}
	var walk func(n *domNode)
	walk = func(n *domNode) {
		if n == nil {
			return
		}
		if n != root && isSSRBoundaryElement(n) {
			return
		}
		if n.kind == kindElement {
			if fw := n.attrs["data-fw"]; fw != "" {
				idx.elements[fw] = n
			}
		} else if n.kind == kindComment {
			if strings.HasPrefix(n.text, "$") {
				idx.openMarkers[n.text[1:]] = n
			} else if strings.HasPrefix(n.text, "/") {
				idx.closeMarkers[n.text[1:]] = n
			}
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return idx
}

type childCursor struct {
	parent *domNode
	pos    int
}

func newCursor(parent *domNode) *childCursor {
	return &childCursor{parent: parent, pos: 0}
}

func (c *childCursor) nextElement(tag string) *domNode {
	if c == nil || c.parent == nil {
		return nil
	}
	for c.pos < len(c.parent.children) {
		n := c.parent.children[c.pos]
		c.pos++
		if n.kind == kindElement && n.tag == tag {
			return n
		}
		if n.kind == kindElement {
			return nil
		}
	}
	return nil
}

func (c *childCursor) advancePast(target *domNode) {
	if c == nil || c.parent == nil || target == nil {
		return
	}
	for i := c.pos; i < len(c.parent.children); i++ {
		if c.parent.children[i] == target {
			c.pos = i + 1
			return
		}
	}
}

// skipRawHTML advances the cursor past the top-level elements that a
// RawHTMLNode produced in the SSR output, so the next static sibling is
// matched against its own element instead of the raw markup's first one.
func (c *childCursor) skipRawHTML(raw string) {
	if c == nil || c.parent == nil {
		return
	}
	want := 0
	for _, n := range parseHTMLFragment(raw) {
		if n.kind == kindElement {
			want++
		}
	}
	for ; want > 0 && c.pos < len(c.parent.children); c.pos++ {
		if c.parent.children[c.pos].kind == kindElement {
			want--
		}
	}
}
