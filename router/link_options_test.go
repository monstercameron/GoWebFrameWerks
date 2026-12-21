package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestLinkWithActiveOptions covers #29 papercut 1: LinkWith adds an active
// class and can match by prefix. The zero LinkOptions keep Link's exact match.
func TestLinkWithActiveOptions(t *testing.T) {
	tests := []struct {
		name        string
		opts        router.LinkOptions
		wantCurrent bool
		wantClass   bool
		wantActive  bool
	}{
		{name: "zero options match exactly", opts: router.LinkOptions{}, wantCurrent: false, wantClass: false, wantActive: false},
		{name: "exact match leaves active class off", opts: router.LinkOptions{ActiveClass: "is-active"}, wantCurrent: false, wantClass: true, wantActive: false},
		{name: "prefix match marks sub-page current", opts: router.LinkOptions{MatchPrefix: true}, wantCurrent: true, wantClass: false, wantActive: false},
		{name: "prefix match with active class", opts: router.LinkOptions{ActiveClass: "is-active", MatchPrefix: true}, wantCurrent: true, wantClass: true, wantActive: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			m := router.New()
			m.Handle("/settings", func(context.Context, *router.Context) h.Node { return h.None() })
			m.Handle("/settings/profile", func(context.Context, *router.Context) h.Node { return h.None() })
			rc := m.Bind(ctx, "/settings/profile", nil)
			rCtx := router.WithContext(ctx, rc)

			cond, ok := router.LinkWith("/settings", tc.opts, h.T("Settings")).(*view.CondNode)
			if !ok {
				t.Fatal("LinkWith did not return *view.CondNode")
			}
			el, ok := cond.Then(rCtx).(*view.ElementNode)
			if !ok {
				t.Fatal("LinkWith did not render an element")
			}
			var gotClass *view.DynamicStyleItem
			var current bool
			for _, it := range el.Items {
				switch v := it.(type) {
				case view.DynamicStyleItem:
					gotClass = &v
				case view.DynamicAttr:
					if v.Name == "aria-current" {
						current = v.Eval(rx.Untracked()) == "page"
					}
				}
			}
			if current != tc.wantCurrent {
				t.Fatalf("aria-current page = %v, want %v", current, tc.wantCurrent)
			}
			if (gotClass != nil) != tc.wantClass {
				t.Fatalf("active class item present = %v, want %v", gotClass != nil, tc.wantClass)
			}
			if gotClass != nil {
				if gotClass.ClassName != "is-active" {
					t.Fatalf("active class = %q, want %q", gotClass.ClassName, "is-active")
				}
				if active := gotClass.When(rx.Untracked()); active != tc.wantActive {
					t.Fatalf("active class applied = %v, want %v", active, tc.wantActive)
				}
			}
		})
	}
}

// TestLinkAlwaysRenders pins that a link's condition is always true, so the
// anchor renders regardless of tracking state.
func TestLinkAlwaysRenders(t *testing.T) {
	cond, ok := router.Link("/a", h.T("A")).(*view.CondNode)
	if !ok {
		t.Fatal("Link did not return *view.CondNode")
	}
	if !cond.When(nil) {
		t.Error("Link When(nil) = false, want true")
	}
}
