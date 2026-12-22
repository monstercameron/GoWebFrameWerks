//go:build !js || !wasm

// Command server is the boot probe server for tests/browser/boot-loader.test.mjs.
// BOOT_LOAD selects the client load mode (eager, after-paint or idle).
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"

	assets "app"
	"app/ui"
)

func loadMode(name string) (app.ClientLoad, error) {
	switch name {
	case "", "eager":
		return app.LoadEager, nil
	case "after-paint":
		return app.LoadAfterPaint, nil
	case "idle":
		return app.LoadIdle, nil
	}
	return 0, fmt.Errorf("unknown BOOT_LOAD %q", name)
}

func main() {
	mode, err := loadMode(os.Getenv("BOOT_LOAD"))
	if err != nil {
		log.Fatal(err)
	}
	a := ui.NewApp(app.WithClientLoad(mode))
	mux := http.NewServeMux()
	mux.HandleFunc("/slow.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("slow"))
	})
	mux.Handle("/", a.Handler(app.WithAssets(assets.Dist())))
	srv := &http.Server{Addr: os.Getenv("ADDR"), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
