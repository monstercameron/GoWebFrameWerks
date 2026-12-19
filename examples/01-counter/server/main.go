//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	counter "github.com/monstercameron/GoWebFrameWerks/examples/01-counter"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	handler := counter.NewApp().Handler(
		app.WithAssets(assets.MustOpen("examples/01-counter")),
		app.WithHealthChecks("/healthz", "/readyz"),
	)
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, handler); err != nil {
		log.Fatal(err)
	}
}
