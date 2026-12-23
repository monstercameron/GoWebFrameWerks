//go:build !js || !wasm

package router_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestStickyLinkSSRMatchesClientHref renders a sticky Link through SSR and
// requires the href the client would bind for the same location.
func TestStickyLinkSSRMatchesClientHref(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	page := func(context.Context, *router.Context) h.Node { return h.None() }
	m := router.New(router.StickyQuery("mode", "utm_*"))
	m.HandleIndex(page)
	m.Handle("/about", page)
	rc := m.Bind(ctx, "/about?mode=light&utm_source=ad", nil)
	rCtx := router.WithContext(ctx, rc)

	node := router.Link("/", h.T("home")).(*view.CondNode).Then(rCtx)
	out := app.RenderNodeSSR(rCtx, node, nil, nil, nil)
	if want := `href="/?mode=light&amp;utm_source=ad"`; !strings.Contains(out, want) {
		t.Fatalf("SSR link = %q, want it to contain %s", out, want)
	}
}

// TestBugfixIssue247SSRLink renders links without a path through SSR. Each must
// carry the address of the page that is rendered.
func TestBugfixIssue247SSRLink(t *testing.T) {
	m := router.New()
	m.Handle("/budgets", func(context.Context, *router.Context) h.Node {
		return h.Nav(
			router.Link("?open=7", h.T("open")),
			router.LinkWith("?open=8", router.LinkOptions{MergeQuery: true}, h.T("open and keep")),
		)
	})
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	res, err := m.Resolve(ctx, "/budgets?month=1")
	if err != nil {
		t.Fatal(err)
	}
	node, err := res.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := app.RenderNodeSSR(router.WithContext(ctx, res.Context), node, nil, nil, nil)
	for _, want := range []string{`href="/budgets?open=7"`, `href="/budgets?month=1&amp;open=8"`} {
		if !strings.Contains(out, want) {
			t.Errorf("SSR = %q, want it to contain %s", out, want)
		}
	}
}
