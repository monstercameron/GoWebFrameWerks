//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	i18ndash "github.com/monstercameron/GoWebFrameWerks/examples/04-i18n-rtl-dashboard"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	a := i18ndash.NewApp()
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, a.Handler(app.WithAssets(assets.MustOpen("examples/04-i18n-rtl-dashboard")))); err != nil {
		log.Fatal(err)
	}
}
