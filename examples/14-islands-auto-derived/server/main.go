//go:build !js || !wasm

// Command server runs the SSR HTTP server for example 14, serving the compiled
// Wasm client bundle (via fw-manifest.json and app.WithAssets), the ModeAuto
// bridge script, and a real server-side Auto handler for pre-Wasm filtering.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/monstercameron/GoWebFrameWerks/app"
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func resolveAssetsDir() string {
	if env := os.Getenv("ASSETS_DIR"); env != "" {
		return env
	}
	for _, candidate := range []string{
		"dist",
		filepath.Join("examples", "14-islands-auto-derived", "dist"),
	} {
		if info, err := os.Stat(filepath.Join(candidate, "fw-manifest.json")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func newServerHandler(assetsDir string) http.Handler {
	opts := []app.HandlerOption{
		app.WithHealthChecks("/livez", "/readyz"),
	}
	if assetsDir != "" {
		if info, err := os.Stat(assetsDir); err == nil && info.IsDir() {
			opts = append(opts, app.WithAssets(os.DirFS(assetsDir)))
		}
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
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	assetsDir := resolveAssetsDir()
	if assetsDir == "" {
		log.Printf("warning: no dist/fw-manifest.json found; run `fw build` in examples/14-islands-auto-derived (or set ASSETS_DIR) to serve client Wasm")
	} else {
		log.Printf("serving client assets from %s", assetsDir)
	}

	if err := app.ListenAndServe(addr, newServerHandler(assetsDir)); err != nil {
		log.Fatal(err)
	}
}
