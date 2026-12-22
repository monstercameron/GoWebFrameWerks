//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"

	"cartfix/cart"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	handler := cart.NewApp().Handler(
		app.WithAssets(os.DirFS("dist")),
		app.WithHealthChecks("/healthz", "/readyz"),
	)
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, handler); err != nil {
		log.Fatal(err)
	}
}
