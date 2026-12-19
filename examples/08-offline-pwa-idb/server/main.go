//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	offlinepwa "github.com/monstercameron/GoWebFrameWerks/examples/08-offline-pwa-idb"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	hnd := offlinepwa.NewApp().Handler(
		app.WithAssets(assets.MustOpen("examples/08-offline-pwa-idb")),
		app.WithPWA(offlinepwa.PWAConfig()),
		app.WithHealthChecks("/livez", "/readyz"),
	)
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
