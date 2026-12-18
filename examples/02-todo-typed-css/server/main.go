//go:build !js || !wasm

package main

import (
	"log"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/app"
	todo "github.com/monstercameron/GoWebFrameWerks/examples/02-todo-typed-css"
)

func main() {
	addr := ":8080"
	if port := os.Getenv("PORT"); port != "" {
		addr = ":" + port
	}
	a := todo.NewApp()
	if err := app.ListenAndServe(addr, a.Handler()); err != nil {
		log.Fatal(err)
	}
}
