//go:build !js || !wasm

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"

	assets "app"
	"app/shared"
	"app/ui"
)

func main() {
	a := ui.NewApp()
	rpc.Handle(a, shared.Hello, func(_ context.Context, req shared.HelloRequest) (shared.Greeting, error) {
		return shared.Greeting{Message: "Hello " + req.Name + " from the server"}, nil
	})
	// The browser asks for a favicon on its own; answer it, so the only console
	// errors of a test run are the ones the app causes.
	mux := http.NewServeMux()
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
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
