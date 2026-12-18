//go:build !js || !wasm

package main

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSiteAppRoutesAndAllDemosRenderWithoutPanic(t *testing.T) {
	a := newSiteApp()
	if a == nil {
		t.Fatal("got nil app, want non-nil *app.App")
	}

	routes := []string{
		"/",
		"/demos",
		"/benchmarks",
		"/architecture",
	}
	for _, d := range demoCatalog {
		routes = append(routes, "/demos/"+d.ID)
	}

	pool := parallel.NewPool(siteParallelReg)
	t.Cleanup(func() { _ = pool.Close() })

	for _, path := range routes {
		t.Run(path, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			ctx = i18n.WithBundle(ctx, siteI18nBundle)
			ctx = pool.BindRuntime(ctx)

			res, err := a.Mux().Resolve(ctx, path)
			if err != nil {
				t.Fatalf("Resolve(%q) error: %v", path, err)
			}
			node, renderErr := res.Render(ctx)
			if renderErr != nil {
				t.Fatalf("Render(%q) error: %v", path, renderErr)
			}
			if node == nil {
				t.Fatalf("Render(%q) returned nil node", path)
			}
		})
	}
}
