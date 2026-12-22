//go:build !js || !wasm

package main

import (
	"os"

	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

// main prints the service worker that a server of this checkout sends.
func main() {
	if _, err := os.Stdout.Write(pwa.ServiceWorkerJS(pwa.ServerConfig{Name: "Notify", BuildHash: "test"})); err != nil {
		os.Exit(1)
	}
}
