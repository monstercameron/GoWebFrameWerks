package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// NewRoot constructs a single-component App backed by an internal router.Mux
// that routes "/" and any fallback path to root. This enables full SSR,
// hydration, CSS injection, Head directives, i18n, and Handler() without
// requiring callers to import router or construct a Mux manually.
func NewRoot(root func(context.Context) view.Node, opts ...Option) *App {
	mux := router.New()
	page := func(ctx context.Context, _ *router.Context) view.Node {
		if root == nil {
			return view.NoneNode{}
		}
		if node := root(ctx); node != nil {
			return node
		}
		return view.NoneNode{}
	}
	mux.Handle("/", page)
	mux.NotFound(page)
	return New(mux, opts...)
}

// Mount constructs a single-component App with NewRoot(root, opts...) and
// mounts or hydrates it into selector (e.g. "#app"). On non-Wasm targets it
// returns the native stub result matching (*App).Mount.
func Mount(selector string, root func(context.Context) view.Node, opts ...Option) error {
	return NewRoot(root, opts...).Mount(selector)
}
