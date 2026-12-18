package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestStaticAttr(t *testing.T) {
	item := StaticAttr()
	attr, ok := item.(view.Attr)
	if !ok {
		t.Fatalf("StaticAttr() type = %T, want view.Attr", item)
	}
	if attr.Name != "data-fw-static" || attr.Value != "1" || !attr.Set || attr.Bool {
		t.Fatalf("StaticAttr() = %+v, want data-fw-static=\"1\"", attr)
	}
}

func TestStaticElementAndNonElement(t *testing.T) {
	if _, ok := Static(nil).(view.NoneNode); !ok {
		if _, okPtr := Static(nil).(*view.NoneNode); !okPtr {
			t.Fatalf("Static(nil) type = %T, want NoneNode", Static(nil))
		}
	}

	// ElementNode gets a shallow copy with data-fw-static="1" appended.
	orig := Article(Attr("class", "prose"), P(T("hello")))
	origEl := orig.(*view.ElementNode)
	origLen := len(origEl.Items)

	marked := Static(orig)
	markedEl, ok := marked.(*view.ElementNode)
	if !ok {
		t.Fatalf("Static(article) type = %T, want *view.ElementNode", marked)
	}
	if markedEl.Tag != "article" {
		t.Fatalf("marked tag = %q, want article", markedEl.Tag)
	}
	if len(origEl.Items) != origLen {
		t.Fatalf("Static mutated original ElementNode items len: got %d, want %d", len(origEl.Items), origLen)
	}
	if len(markedEl.Items) != origLen+1 {
		t.Fatalf("marked items len = %d, want %d", len(markedEl.Items), origLen+1)
	}
	lastAttr, ok := markedEl.Items[len(markedEl.Items)-1].(view.Attr)
	if !ok || lastAttr.Name != "data-fw-static" || lastAttr.Value != "1" || !lastAttr.Set {
		t.Fatalf("last item = %#v, want data-fw-static=\"1\"", markedEl.Items[len(markedEl.Items)-1])
	}

	// Calling Static twice does not duplicate data-fw-static="1".
	twice := Static(marked).(*view.ElementNode)
	if twice != markedEl {
		t.Fatal("Static should be idempotent for already-marked ElementNode")
	}

	// Non-element nodes are wrapped in <div data-fw-static="1">...</div>.
	wrapped := Static(T("immutable"))
	wrappedEl, ok := wrapped.(*view.ElementNode)
	if !ok || wrappedEl.Tag != "div" {
		t.Fatalf("Static(Text) = %T (%v), want *view.ElementNode(div)", wrapped, wrapped)
	}
	foundAttr := false
	for _, it := range wrappedEl.Items {
		if a, ok := it.(view.Attr); ok && a.Name == "data-fw-static" && a.Value == "1" && a.Set {
			foundAttr = true
		}
	}
	if !foundAttr {
		t.Fatalf("wrapped div missing data-fw-static=\"1\": %+v", wrappedEl.Items)
	}
}
