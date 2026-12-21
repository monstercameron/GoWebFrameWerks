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
	t.Run("element is tagged, in place only in a page", func(t *testing.T) {
		orig := li()
		got, ok := tagRoots(orig, 42).(*view.ElementNode)
		if !ok {
			t.Fatalf("tagRoots(element) is not an *ElementNode")
		}
		if v, n := attrValue(t, got, OwnerAttr); v != "42" || n != 1 {
			t.Errorf("owner attr = %q (%d times), want 42 once", v, n)
		}
		if same := got == orig; same != tagInPlace {
			t.Errorf("tagRoots returned the original node = %v, want %v", same, tagInPlace)
		}
		want := 0
		if tagInPlace {
			want = 1
		}
		if _, n := attrValue(t, orig, OwnerAttr); n != want {
			t.Errorf("original node has the owner attr %d times, want %d", n, want)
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
		if same := got == frag; same != tagInPlace {
			t.Errorf("tagRoots returned the original fragment = %v, want %v", same, tagInPlace)
		}
		if same := got.Items[0] == frag.Items[0]; same != tagInPlace {
			t.Errorf("fragment root kept its identity = %v, want %v", same, tagInPlace)
		}
	})
	t.Run("the caller's item slice is not written into", func(t *testing.T) {
		items := make([]view.Item, 1, 4)
		items[0] = view.Attr{Name: OwnerAttr, Value: "1", Set: true}
		tagRoots(&view.ElementNode{Tag: "li", Items: items}, 2)
		if got := items[0].(view.Attr).Value; got != "1" {
			t.Errorf("caller's item = %q, want 1", got)
		}
		if got := items[:2][1]; got != nil {
			t.Errorf("caller's spare capacity = %#v, want nil", got)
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
