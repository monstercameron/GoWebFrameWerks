//go:build !js || !wasm

// Command server runs the SSR HTTP server for example 14, building and serving
// the compiled Wasm client bundle via examples/internal/assets (or ASSETS_DIR),
// the ModeAuto bridge script, and a real server-side Auto handler for pre-Wasm
// filtering.
package main

import (
	"context"
	"io/fs"
	"log"
	"net/http"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func openAssets() fs.FS {
	if override := os.Getenv("ASSETS_DIR"); override != "" {
		return os.DirFS(override)
	}
	return assets.MustOpen("examples/14-islands-auto-derived")
}

func newServerHandler(assetsFS fs.FS) http.Handler {
	opts := []app.HandlerOption{
		app.WithHealthChecks("/livez", "/readyz"),
	}
	if assetsFS != nil {
		opts = append(opts, app.WithAssets(assetsFS))
	}

	mux := http.NewServeMux()
	mux.Handle(app.AutoBridgePath, app.AutoBridgeHandler())
	mux.Handle(app.AutoEndpointPath, app.NewAutoServerHandler(map[string]app.AutoHandlerFunc{
		"catalogue": handleCatalogueAutoAction,
	}))
	mux.Handle("/", catalog.NewApp().Handler(opts...))
	return mux
}

func handleCatalogueAutoAction(ctx context.Context, req app.AutoActionRequest) (h.Node, error) {
	renderCtx, owner := rx.NewRootContext(ctx)
	defer owner.Dispose()

	query := req.Values["q"]
	sortOpt := catalog.ParseSortOption(req.Values["sort"])
	if req.Action == "reset" {
		query = ""
		sortOpt = catalog.SortNameAsc
	}
	// Render while renderCtx's owner is still alive, then dispose cleanly on return.
	// NewAutoServerHandler calls RenderNodeSSR after this handler returns, so
	// returning a reactive node after defer owner.Dispose() would render against a
	// disposed owner.
	html := app.RenderNodeSSR(renderCtx, catalog.RenderCatalogue(renderCtx, query, sortOpt), nil, nil, nil)
	return h.RawHTML(sanitize.TrustedHTML(html)), nil
}

func main() {
	addr := assets.Addr(":8080")
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, newServerHandler(openAssets())); err != nil {
		log.Fatal(err)
	}
}
