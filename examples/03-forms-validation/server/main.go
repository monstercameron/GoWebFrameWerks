//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	forms "github.com/monstercameron/GoWebFrameWerks/examples/03-forms-validation"
)

func main() {
	addr := ":8080"
	if v := os.Getenv("PORT"); v != "" {
		addr = ":" + v
	}
	a := forms.NewApp()
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, a.Handler()); err != nil {
		log.Fatal(err)
	}
}
