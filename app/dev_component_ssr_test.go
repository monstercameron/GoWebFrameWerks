//go:build !js || !wasm

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type cartItem struct {
	ID   int
	Name string
}

// cartPage is a page with a keyed list, a conditional branch and an explicitly
// named row, the shapes the component inspector must identify.
func cartPage(snap *[]devhook.ComponentInfo) func(context.Context, *router.Context) h.Node {
	list := rx.NewKeyedList([]cartItem{{7, "apple"}, {42, "pear"}}, func(i cartItem) int { return i.ID })
	return func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(
			h.H1(h.T("Cart")),
			h.Ul(h.For(list, func(ctx context.Context, item rx.Read[cartItem], _ rx.Read[int]) h.Node {
				rx.DevName(ctx, "CartRow")
				// SSR disposes each row's owner once it is rendered, so keep every snapshot.
				*snap = append(*snap, devhook.Components()...)
				return h.Li(h.Text(func(t *rx.Track) string { return item.Get(t).Name }))
			})),
			h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node {
				return h.P(h.T("shown"))
			}),
		)
	}
}

// TestSSRComponentOwnerAttr pins the contract of data-fw-owner: a dev build
// (-tags fwdev) run by fw dev tags every component's root elements and registers
// the component tree; every other build, production included, emits neither,
// whatever the environment says.
func TestSSRComponentOwnerAttr(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	var snap []devhook.ComponentInfo
	mux := router.New()
	mux.Handle("/", cartPage(&snap))
	a := app.New(mux, app.WithBuildHash("dev-component-ssr"))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	out, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString() error = %v, want nil", err)
	}

	got := strings.Count(out.HTML, "data-fw-owner=")
	if !devhook.Enabled {
		if got != 0 {
			t.Fatalf("SSR HTML has %d data-fw-owner attributes outside fwdev, want 0:\n%s", got, out.HTML)
		}
		if len(snap) != 0 {
			t.Errorf("components recorded outside fwdev: %+v", snap)
		}
		return
	}

	// Page root <main>, two rows and the If branch.
	if got != 4 {
		t.Fatalf("SSR HTML has %d data-fw-owner attributes, want 4 (page, two rows, branch):\n%s", got, out.HTML)
	}
	byKey := map[string]devhook.ComponentInfo{}
	var page devhook.ComponentInfo
	for _, c := range snap {
		switch {
		case c.Kind == "page":
			page = c
		case c.HasKey:
			byKey[c.Key] = c
		}
	}
	if page.OwnerID == 0 || page.Route == "" {
		t.Fatalf("snapshot has no routed page: %+v", snap)
	}
	for _, key := range []string{"7", "42"} {
		row, ok := byKey[key]
		if !ok {
			t.Fatalf("no component for row key %s: %+v", key, snap)
		}
		if row.Name != "CartRow" || row.Kind != "for-row" || row.ParentID != page.OwnerID {
			t.Errorf("row %s = %+v, want CartRow for-row under page %d", key, row, page.OwnerID)
		}
		if row.File == "" || row.Line <= 0 {
			t.Errorf("row %s has no source location: %+v", key, row)
		}
	}
}

// TestSSRComponentBranchKinds checks that every control-flow helper that calls a
// user function records that function as a component of its own kind.
func TestSSRComponentBranchKinds(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	if !devhook.Enabled {
		t.Skip("component identity is recorded only under -tags fwdev")
	}
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	var snap []devhook.ComponentInfo
	note := func() { snap = append(snap, devhook.Components()...) }
	on := func(*rx.Track) bool { return true }
	off := func(*rx.Track) bool { return false }
	mode := rx.New("b")
	opt := rx.New(new(int))
	items := []cartItem{{1, "a"}, {2, "b"}}
	list := rx.NewKeyedList([]cartItem{{9, "z"}}, func(i cartItem) int { return i.ID })

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.IfElse(on, func(context.Context) h.Node { note(); return h.P(h.T("then")) }, func(context.Context) h.Node { return h.P() }),
			h.IfElse(off, func(context.Context) h.Node { return h.P() }, func(context.Context) h.Node { note(); return h.P(h.T("else")) }),
			h.Unless(off, func(context.Context) h.Node { note(); return h.P(h.T("unless")) }),
			h.Maybe(func(t *rx.Track) *int { return opt.Get(t) }, func(_ context.Context, _ rx.Read[int]) h.Node { note(); return h.P(h.T("maybe")) }),
			h.Switch(func(t *rx.Track) string { return mode.Get(t) },
				h.Case("a", func(context.Context) h.Node { return h.P() }),
				h.Case("b", func(context.Context) h.Node { note(); return h.P(h.T("case")) }),
			),
			h.ForSlice(func(*rx.Track) []cartItem { return items }, func(i cartItem) int { return i.ID }, nil,
				func(_ context.Context, _ rx.Read[cartItem], _ rx.Read[int]) h.Node {
					note()
					return h.Span(h.T("slice"))
				}),
			h.ForEach(list, func(_ context.Context, _ rx.Read[cartItem]) h.Node { note(); return h.Span(h.T("each")) }),
		)
	})
	a := app.New(mux, app.WithBuildHash("dev-component-kinds"))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, err := a.RenderToString(context.Background(), req); err != nil {
		t.Fatalf("RenderToString() error = %v, want nil", err)
	}

	kinds := map[string]bool{}
	keyed := map[string]bool{}
	for _, c := range snap {
		kinds[c.Kind] = true
		if c.HasKey {
			keyed[c.Key] = true
		}
	}
	for _, want := range []string{"page", "if", "else", "unless", "switch", "for-row"} {
		if !kinds[want] {
			t.Errorf("no component of kind %q recorded; got kinds %v", want, kinds)
		}
	}
	for _, key := range []string{"1", "2", "9"} {
		if !keyed[key] {
			t.Errorf("no keyed row component for key %s; got keys %v", key, keyed)
		}
	}
}

// TestSSRComponentOwnerAttrNeedsTheDevServer pins that a fwdev build on its own,
// such as a test run, renders the same HTML as any other build.
func TestSSRComponentOwnerAttrNeedsTheDevServer(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(false))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	var snap []devhook.ComponentInfo
	mux := router.New()
	mux.Handle("/", cartPage(&snap))
	a := app.New(mux, app.WithBuildHash("dev-component-untagged"))
	out, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString() error = %v, want nil", err)
	}
	if strings.Contains(out.HTML, "data-fw-owner=") {
		t.Errorf("SSR HTML has data-fw-owner on a server fw dev did not start:\n%s", out.HTML)
	}
}
