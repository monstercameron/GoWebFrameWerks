//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	notepad "github.com/monstercameron/GoWebFrameWerks/examples/12-notepad-journal"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	hnd := notepad.NewApp().Handler(
		app.WithHealthChecks("/livez", "/readyz"),
	)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
