//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	forms "github.com/monstercameron/GoWebFrameWerks/examples/03-forms-validation"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	a := forms.NewApp()
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, a.Handler(app.WithAssets(assets.MustOpen("examples/03-forms-validation")))); err != nil {
		log.Fatal(err)
	}
}
