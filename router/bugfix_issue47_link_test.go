package router_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestLinkHrefByMode guards issue #47: in hash mode the rendered href must
// carry the #/ prefix so that new tabs and copied links stay in the app, while
// the left click keeps being intercepted and navigates through the router.
func TestLinkHrefByMode(t *testing.T) {
	tests := []struct {
		name      string
		opts      []router.MuxOption
		href      string
		wantHref  string
		wantClick bool
	}{
		{name: "path mode keeps path", href: "/floor", wantHref: "/floor", wantClick: true},
		{name: "hash mode prefixes hash", opts: []router.MuxOption{router.WithHashMode()}, href: "/floor", wantHref: "#/floor", wantClick: true},
		{name: "hash mode root", opts: []router.MuxOption{router.WithHashMode()}, href: "/", wantHref: "#/", wantClick: true},
		{name: "hash mode external untouched", opts: []router.MuxOption{router.WithHashMode()}, href: "https://example.com/x", wantHref: "https://example.com/x", wantClick: false},
		{name: "hash mode fragment untouched", opts: []router.MuxOption{router.WithHashMode()}, href: "#top", wantHref: "#top", wantClick: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			m := router.New(tc.opts...)
			m.Handle("/floor", func(context.Context, *router.Context) h.Node { return h.None() })
			m.HandleIndex(func(context.Context, *router.Context) h.Node { return h.None() })
			rc := m.Bind(ctx, "/", nil)
			rCtx := router.WithContext(ctx, rc)

			cond, ok := router.Link(tc.href, h.T("x")).(*view.CondNode)
			if !ok {
				t.Fatal("Link did not return *view.CondNode")
			}
			el, ok := cond.Then(rCtx).(*view.ElementNode)
			if !ok {
				t.Fatal("Link did not render an element")
			}
			var gotHref string
			var clickFn func(view.EventData)
			for _, it := range el.Items {
				switch v := it.(type) {
				case view.Attr:
					if v.Name == "href" {
						gotHref = v.Value
					}
				case view.EventHandler:
					if v.Event == "click" {
						clickFn = v.Fn
					}
				}
			}
			if gotHref != tc.wantHref {
				t.Fatalf("href = %q, want %q", gotHref, tc.wantHref)
			}
			if (clickFn != nil) != tc.wantClick {
				t.Fatalf("click interceptor present = %v, want %v", clickFn != nil, tc.wantClick)
			}
		})
	}
}

// TestLinkHashModeClickNavigates checks that a left click in hash mode still
// prevents the default navigation and moves the router to the target path.
func TestLinkHashModeClickNavigates(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New(router.WithHashMode())
	m.Handle("/floor", func(context.Context, *router.Context) h.Node { return h.None() })
	m.HandleIndex(func(context.Context, *router.Context) h.Node { return h.None() })
	rc := m.Bind(ctx, "/", nil)
	rCtx := router.WithContext(ctx, rc)

	el := router.Link("/floor", h.T("floor")).(*view.CondNode).Then(rCtx).(*view.ElementNode)
	var clickFn func(view.EventData)
	for _, it := range el.Items {
		if v, ok := it.(view.EventHandler); ok && v.Event == "click" {
			clickFn = v.Fn
		}
	}
	if clickFn == nil {
		t.Fatal("Link lost its click interceptor")
	}
	prevented := false
	clickFn(view.EventData{Button: 0, PreventFn: func() { prevented = true }})
	if !prevented {
		t.Fatal("expected PreventDefault on a hash-mode Link click")
	}
	// On js/wasm the router navigates in a goroutine (dispatchNav), so yield
	// until it has run; natively it ran inside the click.
	for i := 0; i < 1000 && rc.Path(rx.Untracked()) != "/floor"; i++ {
		runtime.Gosched()
	}
	if got := rc.Path(rx.Untracked()); got != "/floor" {
		t.Fatalf("path after click = %q, want %q", got, "/floor")
	}
}
