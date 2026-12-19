//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/ui"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	a := ui.NewApp()
	opts := []app.HandlerOption{
		app.WithAssets(assets.MustOpen("examples/10-parallel-workers")),
		app.WithCrossOriginIsolation(app.COEPCredentialless),
		app.WithHealthChecks("/healthz", "/readyz"),
	}

	addr := assets.Addr(":8080")
	log.Printf("listening on %s", addr)

	hnd := a.Handler(opts...)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
