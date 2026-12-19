//go:build !js || !wasm

package main

import (
	"log"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/app"
	jswidgetwrappers "github.com/monstercameron/GoWebFrameWerks/examples/13-js-widget-wrappers"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	core := jswidgetwrappers.NewApp().Handler(
		app.WithAssets(assets.MustOpen("examples/13-js-widget-wrappers")),
		app.WithHealthChecks("/healthz", "/readyz"),
	)

	mux := http.NewServeMux()
	for route, body := range jswidgetwrappers.DemoWidgetScripts {
		script := []byte(body)
		mux.HandleFunc(route, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(script)
		})
	}
	mux.Handle("/", core)

	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
