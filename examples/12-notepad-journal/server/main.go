//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	notepad "github.com/monstercameron/GoWebFrameWerks/examples/12-notepad-journal"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	hnd := notepad.NewApp().Handler(
		app.WithAssets(assets.MustOpen("examples/12-notepad-journal")),
		app.WithHealthChecks("/livez", "/readyz"),
	)
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
