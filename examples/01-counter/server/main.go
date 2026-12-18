//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	counter "github.com/monstercameron/GoWebFrameWerks/examples/01-counter"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	handler := counter.NewApp().Handler(app.WithHealthChecks("/healthz", "/readyz"))
	if err := app.ListenAndServe(addr, handler); err != nil {
		log.Fatal(err)
	}
}
