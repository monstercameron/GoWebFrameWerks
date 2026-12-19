package anim

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestPresenceNonElementWrapperUsesStylesheetClassNotInlineStyle(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	show := rx.New(true)
	node := Presence(show.Get, Transition{}, func(_ context.Context, _ rx.Read[Phase]) h.Node {
		return h.Fragment(h.Span(h.T("one")), h.Span(h.T("two")))
	})

	cond, ok := node.(*view.CondNode)
	if !ok || cond == nil || cond.Then == nil {
		t.Fatalf("got %T, want non-nil *view.CondNode with Then branch", node)
	}

	wrapped := cond.Then(ctx)
	el, ok := wrapped.(*view.ElementNode)
	if !ok || el == nil {
		t.Fatalf("got %T, want *view.ElementNode wrapper", wrapped)
	}

	hasDisplayContentsClass := false
	for _, it := range el.Items {
		if attr, ok := it.(view.Attr); ok && strings.EqualFold(attr.Name, "style") {
			t.Errorf("Presence wrapper emitted forbidden inline style attr %+v", attr)
		}
		if sty, ok := it.(view.StyleItem); ok {
			for _, e := range sty.StyleEntries() {
				if strings.Contains(e.CSS, "display:contents") {
					hasDisplayContentsClass = true
				}
			}
		}
	}
	if !hasDisplayContentsClass {
		t.Errorf("Presence wrapper missing stylesheet class with display:contents")
	}
}
