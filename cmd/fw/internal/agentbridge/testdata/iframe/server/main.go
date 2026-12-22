//go:build !js || !wasm

package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"

	assets "app"
	"app/ui"
)

func main() {
	a := ui.NewApp()
	mux := http.NewServeMux()
	mux.Handle("/boot_replay.js", app.BootReplayHandler())
	mux.Handle("/", a.Handler(app.WithAssets(assets.Dist())))
	srv := &http.Server{
		Addr:              os.Getenv("ADDR"),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
