//go:build js && wasm

package main

import todo "github.com/monstercameron/GoWebFrameWerks/examples/02-todo-typed-css"

func main() {
	if err := todo.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
}
