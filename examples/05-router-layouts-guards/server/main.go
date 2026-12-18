//go:build !js || !wasm

package main

import (
	"flag"
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	routingsample "github.com/monstercameron/GoWebFrameWerks/examples/05-router-layouts-guards"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	flag.Parse()

	a := routingsample.NewApp()
	if err := app.ListenAndServe(*addr, a.Handler()); err != nil {
		log.Fatal(err)
	}
}
