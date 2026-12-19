package app

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// Mount mounts or hydrates an application into selector (e.g. "#app").
//
// Pass a root component for single-component apps:
//
//	app.Mount("#app", MyApp)
//
// Or pass nil with WithRouter(mux) for router-backed apps:
//
//	app.Mount("#app", nil, app.WithRouter(mux))
//
// Mount blocks on js/wasm until the app is disposed; code after it (such as
// app.MountIslands) never runs, so call MountIslands before Mount or from a
// WithOnMount hook.
//
// On non-Wasm targets, Mount returns the native stub result matching (*App).Mount.
func Mount(selector string, root func(context.Context) h.Node, opts ...Option) error {
	a := &App{
		buildHash: "dev",
	}
	for _, opt := range opts {
		if fn, ok := opt.(optionFunc); ok && fn != nil {
			fn(a)
		}
	}
	if a.mux == nil {
		mux := router.New()
		page := func(ctx context.Context, _ *router.Context) h.Node {
			if root == nil {
				return h.None()
			}
			if node := root(ctx); node != nil {
				return node
			}
			return h.None()
		}
		mux.Handle("/", page)
		mux.NotFound(page)
		a.mux = mux
	}
	return a.Mount(selector)
}

func normalizeIndexPath(p string) string {
	if p == "" || p == "/index.html" {
		return "/"
	}
	if strings.HasSuffix(p, "/index.html") {
		p = strings.TrimSuffix(p, "/index.html")
		if p == "" {
			return "/"
		}
	}
	return p
}
