//go:build !js || !wasm

package main

import (
	"flag"
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	enterprisegrid "github.com/monstercameron/GoWebFrameWerks/examples/09-enterprise-1k-grid"
)

func main() {
	addr := flag.String("addr", ":8089", "HTTP listen address")
	flag.Parse()

	a := enterprisegrid.NewApp()
	if err := app.ListenAndServe(*addr, a.Handler()); err != nil {
		log.Printf("server exited with error: %v", err)
		os.Exit(1)
	}
}
