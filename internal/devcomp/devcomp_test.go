package devcomp

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func attrValue(t *testing.T, el *view.ElementNode, name string) (string, int) {
	t.Helper()
	var val string
	n := 0
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == name {
			val = a.Value
			n++
		}
	}
	return val, n
}

func TestTagRoots(t *testing.T) {
	li := func() *view.ElementNode {
		return &view.ElementNode{Tag: "li", Items: []view.Item{view.Attr{Name: "class", Value: "row", Set: true}, view.TextNode{Content: "x"}}}
	}
	t.Run("element is copied and tagged", func(t *testing.T) {
		orig := li()
		got, ok := tagRoots(orig, 42).(*view.ElementNode)
		if !ok {
			t.Fatalf("tagRoots(element) is not an *ElementNode")
		}
		if v, n := attrValue(t, got, OwnerAttr); v != "42" || n != 1 {
			t.Errorf("owner attr = %q (%d times), want 42 once", v, n)
		}
		if got == orig {
			t.Errorf("tagRoots mutated and returned the original node, want a copy")
		}
		if _, n := attrValue(t, orig, OwnerAttr); n != 0 {
			t.Errorf("original node gained the owner attr, want it untouched")
		}
		if v, _ := attrValue(t, got, "class"); v != "row" {
			t.Errorf("class = %q, want row kept", v)
		}
	})
	t.Run("an existing owner attr is replaced once", func(t *testing.T) {
		el := &view.ElementNode{Tag: "li", Items: []view.Item{
			view.Attr{Name: OwnerAttr, Value: "1", Set: true},
			view.Attr{Name: OwnerAttr, Value: "2", Set: true},
		}}
		got := tagRoots(el, 9).(*view.ElementNode)
		if v, n := attrValue(t, got, OwnerAttr); v != "9" || n != 1 {
			t.Errorf("owner attr = %q (%d times), want 9 once", v, n)
		}
	})
	t.Run("fragment tags each top-level element only", func(t *testing.T) {
		frag := &view.FragmentNode{Items: []view.Item{
			li(), view.TextNode{Content: "gap"},
			&view.ElementNode{Tag: "p", Items: []view.Item{&view.ElementNode{Tag: "b"}}},
		}}
		got, ok := tagRoots(frag, 5).(*view.FragmentNode)
		if !ok || len(got.Items) != 3 {
			t.Fatalf("tagRoots(fragment) = %#v, want a 3-item fragment", got)
		}
		for _, i := range []int{0, 2} {
			el := got.Items[i].(*view.ElementNode)
			if v, n := attrValue(t, el, OwnerAttr); v != "5" || n != 1 {
				t.Errorf("item %d owner attr = %q (%d times), want 5 once", i, v, n)
			}
		}
		inner := got.Items[2].(*view.ElementNode).Items[0].(*view.ElementNode)
		if _, n := attrValue(t, inner, OwnerAttr); n != 0 {
			t.Errorf("a nested element was tagged, want only roots")
		}
		if frag.Items[0].(*view.ElementNode) == got.Items[0] {
			t.Errorf("fragment root was not copied")
		}
	})
	t.Run("other nodes pass through", func(t *testing.T) {
		n := view.TextNode{Content: "hi"}
		if got := tagRoots(n, 1); got != view.Node(n) {
			t.Errorf("tagRoots(text) = %#v, want it unchanged", got)
		}
		var nilEl *view.ElementNode
		if got := tagElement(nilEl, 1); got != nil {
			t.Errorf("tagElement(nil) = %#v, want nil", got)
		}
	})
}
