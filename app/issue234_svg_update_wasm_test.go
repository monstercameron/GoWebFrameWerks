//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// svgShapes returns the namespaces of all circle and image elements below root,
// in document order.
func svgShapes(root js.Value) []string {
	var out []string
	var walk func(js.Value)
	walk = func(n js.Value) {
		for c := n.Get("firstChild"); !c.IsNull() && !c.IsUndefined(); c = c.Get("nextSibling") {
			if c.Get("nodeType").Int() != 1 {
				continue
			}
			if name := c.Get("localName").String(); name == "circle" || name == "image" {
				out = append(out, c.Get("namespaceURI").String())
			}
			walk(c)
		}
	}
	walk(root)
	return out
}

// Issue #234: what a control draws inside an svg after the first mount belongs
// to the SVG namespace, as it does on the first mount.
func TestIssue234UpdatesInsideSVGStaySVG(t *testing.T) {
	n := func(sig *rx.Signal[int]) func(*rx.Track) bool {
		return func(t *rx.Track) bool { return sig.Get(t) > 0 }
	}
	circle := func(context.Context) h.Node { return h.G(h.Circle(h.Attr("r", "2")), h.Elem("image")) }
	ints := func(sig *rx.Signal[int]) rx.Getter[[]int] {
		return func(t *rx.Track) []int {
			out := make([]int, sig.Get(t)*2+1)
			for i := range out {
				out[i] = i
			}
			return out
		}
	}
	cases := []struct {
		name    string
		control func(*rx.Signal[int]) h.Node
		want    int
	}{
		{"h.Key", func(sig *rx.Signal[int]) h.Node {
			return h.Key(sig.Get, func(ctx context.Context, _ int) h.Node { return circle(ctx) })
		}, 1},
		{"h.If", func(sig *rx.Signal[int]) h.Node { return h.If(n(sig), circle) }, 1},
		{"h.Switch", func(sig *rx.Signal[int]) h.Node {
			return h.Switch(sig.Get, h.Case(1, circle), h.Default[int](func(context.Context) h.Node { return h.None() }))
		}, 1},
		{"h.ForSlice", func(sig *rx.Signal[int]) h.Node {
			return h.ForSlice(ints(sig), strconv.Itoa, func(a, b int) bool { return a == b },
				func(ctx context.Context, _ rx.Read[int], _ rx.Read[int]) h.Node { return circle(ctx) })
		}, 3},
		{"h.If inside h.If", func(sig *rx.Signal[int]) h.Node {
			return h.If(n(sig), func(context.Context) h.Node { return h.If(n(sig), circle) })
		}, 1},
	}
	for _, tc := range cases {
		for _, template := range []bool{true, false} {
			t.Run(tc.name+"/template="+strconv.FormatBool(template), func(t *testing.T) {
				d := newFakeDOM(t)
				ctx, _, rt := newTestWasmRuntime(t, nil)
				rt.js.canUseTemplateHTML = template
				sig := rx.New(0)
				tree := h.Div(
					h.Svg(h.G(tc.control(sig))),
					h.Svg(h.ForeignObject(h.Div(h.If(n(sig), func(context.Context) h.Node { return h.P(h.T("html")) })))),
				)
				parent := d.makeDiv("issue234")
				if _, err := mountRootNode(ctx, rt, parent, tree); err != nil {
					t.Fatalf("mountRootNode: %v", err)
				}
				sig.Set(1)
				if r, ok := rx.RuntimeFromContext(ctx); ok {
					r.Flush()
				}
				got := svgShapes(parent)
				if len(got) != 2*tc.want {
					t.Fatalf("shapes got %d, want %d", len(got), 2*tc.want)
				}
				for i, ns := range got {
					if ns != issue28SVGNS {
						t.Errorf("shape %d namespace got %q, want %q", i, ns, issue28SVGNS)
					}
				}
				// foreignObject turns back to HTML, on updates too.
				p := parent.Get("firstChild").Get("lastChild").Get("firstChild").Get("firstChild").Get("firstChild")
				for !p.IsNull() && p.Get("nodeType").Int() != 1 {
					p = p.Get("nextSibling")
				}
				if p.IsNull() {
					t.Fatal("the branch in foreignObject was not drawn")
				}
				if ns := p.Get("namespaceURI").String(); ns != issue28HTMLNS {
					t.Errorf("paragraph in foreignObject namespace got %q, want %q", ns, issue28HTMLNS)
				}
				if rt.inSVG {
					t.Error("the runtime is left inside an svg after the update")
				}
			})
		}
	}
}
