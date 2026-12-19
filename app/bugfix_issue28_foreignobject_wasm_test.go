//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	issue28HTMLNS = "http://www.w3.org/1999/xhtml"
	issue28SVGNS  = "http://www.w3.org/2000/svg"
)

// TestIssue28ForeignObjectChildrenAreHTML pins issue #28 H-03: children of
// <foreignObject> are HTML and must be created in the XHTML namespace on both
// the template (fast) path and the createElement fallback, while an <svg>
// nested inside that HTML returns to the SVG namespace.
func TestIssue28ForeignObjectChildrenAreHTML(t *testing.T) {
	tests := []struct {
		name        string
		canTemplate bool
	}{
		{name: "template fast path", canTemplate: true},
		{name: "createElement fallback", canTemplate: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			_, _, rt := newTestWasmRuntime(t, nil)
			rt.js.canUseTemplateHTML = tc.canTemplate

			tree := h.Div(h.Svg(h.ForeignObject(
				h.Div(h.T("hi"), h.Svg(h.Circle())),
			)))
			parent := d.makeDiv("issue28-fo-" + tc.name)
			ctx, _ := rx.NewRootContext(context.Background())
			if _, err := mountRootNode(ctx, rt, parent, tree); err != nil {
				t.Fatalf("mountRootNode: %v", err)
			}

			wrapper := parent.Get("firstChild")
			svg := wrapper.Get("firstChild")
			fo := svg.Get("firstChild")
			htmlDiv := fo.Get("firstChild")
			if got := htmlDiv.Get("namespaceURI").String(); got != issue28HTMLNS {
				t.Fatalf("foreignObject child namespace got %q, want %q", got, issue28HTMLNS)
			}
			// The fake parser used by the template path gives every parsed element
			// the XHTML namespace, so the nested <svg> is only checked on the
			// createElement path; the browser parser handles it on the fast path.
			if tc.canTemplate {
				return
			}
			nestedSVG := htmlDiv.Get("lastChild")
			if got := nestedSVG.Get("namespaceURI").String(); got != issue28SVGNS {
				t.Fatalf("nested svg namespace got %q, want %q", got, issue28SVGNS)
			}
		})
	}
}
