//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	offlinepwa "github.com/monstercameron/GoWebFrameWerks/examples/08-offline-pwa-idb"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	hnd := offlinepwa.NewApp().Handler(
		app.WithPWA(offlinepwa.PWAConfig()),
		app.WithHealthChecks("/livez", "/readyz"),
	)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
