//go:build !js || !wasm

// Command server runs the SSR HTTP server for example 14, serving the
// ModeAuto bridge script alongside the main GoWebFrameWerks handler.
package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	mux := http.NewServeMux()
	mux.Handle(app.AutoBridgePath, app.AutoBridgeHandler())
	mux.Handle(app.AutoEndpointPath, app.NewAutoServerHandler(map[string]app.AutoHandlerFunc{
		"catalogue": func(_ context.Context, req app.AutoActionRequest) (h.Node, error) {
			return h.Div(
				h.Data(app.RenderModeAttr, app.ModeAuto.String()),
				h.Data(app.RenderComponentAttr, req.Component),
				h.T("Server handled action: "+req.Action),
			), nil
		},
	}))
	mux.Handle("/", catalog.NewApp().Handler(
		app.WithHealthChecks("/livez", "/readyz"),
	))

	if err := app.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
