//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/ui"
)

func main() {
	a := ui.NewApp()
	opts := []app.HandlerOption{
		app.WithCrossOriginIsolation(app.COEPCredentialless),
		app.WithHealthChecks("/healthz", "/readyz"),
	}
	if info, err := os.Stat("dist"); err == nil && info.IsDir() {
		opts = append(opts, app.WithAssets(os.DirFS("dist")))
	}

	addr := ":8080"
	if envAddr := os.Getenv("ADDR"); envAddr != "" {
		addr = envAddr
	}

	hnd := a.Handler(opts...)
	if err := app.ListenAndServe(addr, hnd); err != nil {
		log.Fatal(err)
	}
}
