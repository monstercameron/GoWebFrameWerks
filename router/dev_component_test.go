package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type devComp struct{ snap *[]devhook.ComponentInfo }

func (c devComp) View(context.Context) h.Node {
	*c.snap = append(*c.snap, devhook.Components()...)
	return h.Section(h.T("component"))
}

func TestDevComponentPagesAndLayouts(t *testing.T) {
	t.Cleanup(devcomp.SetTagging(true))
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)

	var snap []devhook.ComponentInfo
	note := func() { snap = append(snap, devhook.Components()...) }

	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		note()
		return h.Main(outlet)
	}, func(r *router.Mux) {
		r.Handle("/cart/{id}", func(context.Context, *router.Context) h.Node { note(); return h.H1(h.T("cart")) })
		r.Handle("/comp", router.Page(func(context.Context, *router.Context) router.Component { return devComp{snap: &snap} }))
		r.Handle("/loaded", router.Loaded(
			func(context.Context, *router.Context) (int, error) { return 1, nil },
			func(context.Context, *router.Context, rx.Read[int]) h.Node { note(); return h.P(h.T("loaded")) }))
	})
	mux.NotFound(func(context.Context, *router.Context) h.Node { note(); return h.P(h.T("missing")) })

	render := func(t *testing.T, path string) {
		t.Helper()
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		res, err := mux.Resolve(ctx, path)
		if err != nil {
			t.Fatalf("Resolve(%q) error = %v, want nil", path, err)
		}
		if _, err := res.Render(ctx); err != nil {
			t.Fatalf("Render(%q) error = %v, want nil", path, err)
		}
	}

	tests := []struct {
		path      string
		wantKind  string
		wantRoute string
	}{
		{path: "/cart/7", wantKind: "page", wantRoute: "/cart/{id}"},
		{path: "/comp", wantKind: "page", wantRoute: ""},
		{path: "/loaded", wantKind: "page", wantRoute: ""},
		{path: "/nope", wantKind: "page", wantRoute: "(not found)"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			snap = nil
			render(t, tc.path)
			if !devhook.Enabled {
				if len(snap) != 0 {
					t.Fatalf("components recorded outside fwdev: %+v", snap)
				}
				return
			}
			var page, layout *devhook.ComponentInfo
			for i := range snap {
				switch snap[i].Kind {
				case "page":
					page = &snap[i]
				case "layout":
					layout = &snap[i]
				}
			}
			if page == nil {
				t.Fatalf("no page component recorded: %+v", snap)
			}
			if page.Kind != tc.wantKind || page.File == "" || page.Line <= 0 {
				t.Errorf("page = %+v, want a page with a source location", *page)
			}
			if tc.wantRoute != "" && page.Route != tc.wantRoute {
				t.Errorf("page route = %q, want %q", page.Route, tc.wantRoute)
			}
			if tc.path != "/nope" && layout == nil {
				t.Errorf("no layout component recorded for %s: %+v", tc.path, snap)
			}
		})
	}
}
