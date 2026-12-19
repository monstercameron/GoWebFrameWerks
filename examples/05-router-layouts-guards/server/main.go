//go:build !js || !wasm

package main

import (
	"flag"
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	routingsample "github.com/monstercameron/GoWebFrameWerks/examples/05-router-layouts-guards"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := flag.String("addr", assets.Addr(":8080"), "HTTP listen address")
	flag.Parse()

	a := routingsample.NewApp()
	log.Printf("listening on %s", *addr)
	if err := app.ListenAndServe(*addr, a.Handler(app.WithAssets(assets.MustOpen("examples/05-router-layouts-guards")))); err != nil {
		log.Fatal(err)
	}
}
