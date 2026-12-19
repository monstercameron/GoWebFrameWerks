//go:build !js || !wasm

package main

import (
	"flag"
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	enterprisegrid "github.com/monstercameron/GoWebFrameWerks/examples/09-enterprise-1k-grid"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := flag.String("addr", assets.Addr(":8089"), "HTTP listen address")
	flag.Parse()

	a := enterprisegrid.NewApp()
	log.Printf("listening on %s", *addr)
	if err := app.ListenAndServe(*addr, a.Handler(app.WithAssets(assets.MustOpen("examples/09-enterprise-1k-grid")))); err != nil {
		log.Printf("server exited with error: %v", err)
		os.Exit(1)
	}
}
