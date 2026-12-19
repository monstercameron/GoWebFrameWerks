//go:build !js || !wasm

package main

import (
	"log"

	"github.com/monstercameron/GoWebFrameWerks/app"
	todo "github.com/monstercameron/GoWebFrameWerks/examples/02-todo-typed-css"
	"github.com/monstercameron/GoWebFrameWerks/examples/internal/assets"
)

func main() {
	addr := assets.Addr(":8080")
	a := todo.NewApp()
	log.Printf("listening on %s", addr)
	if err := app.ListenAndServe(addr, a.Handler(app.WithAssets(assets.MustOpen("examples/02-todo-typed-css")))); err != nil {
		log.Fatal(err)
	}
}
