//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	i18ndash "github.com/monstercameron/GoWebFrameWerks/examples/04-i18n-rtl-dashboard"
)

func main() {
	addr := ":8080"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	a := i18ndash.NewApp()
	if err := app.ListenAndServe(addr, a.Handler()); err != nil {
		log.Fatal(err)
	}
}
