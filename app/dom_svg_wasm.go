//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// enterSVG sets whether new elements go into the SVG namespace and returns the
// function that puts the previous value back.
//
// rt.inSVG follows the walk of the first mount. A branch or row that is drawn
// later is not part of that walk, so every control remembers the value it was
// mounted with and restores it here before it draws again.
func (rt *wasmRuntime) enterSVG(inSVG bool) func() {
	if rt.inSVG == inSVG {
		return func() {}
	}
	prev := rt.inSVG
	rt.inSVG = inSVG
	return func() { rt.inSVG = prev }
}

// enterParent is enterSVG for content that is mounted into parent, an element
// that is already in the page: server-rendered content or a portal target.
func (rt *wasmRuntime) enterParent(parent js.Value) func() {
	return rt.enterSVG(isSVGParent(parent))
}

// isSVGParent reports whether children of el are SVG elements. A foreignObject
// is an SVG element with HTML children.
func isSVGParent(el js.Value) bool {
	return !jsNil(el) && jsString(el.Get("namespaceURI")) == svgNamespace &&
		jsString(el.Get("localName")) != "foreignObject"
}

// mountNodeInParent mounts node into parent, which is already in the page, in
// the namespace that parent asks for.
func mountNodeInParent(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, node view.Node) (mountedRange, error) {
	defer rt.enterParent(parent)()
	return mountNode(ctx, rt, parent, beforeNode, node)
}
