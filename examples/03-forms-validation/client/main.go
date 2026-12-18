//go:build js && wasm

package main

import (
	forms "github.com/monstercameron/GoWebFrameWerks/examples/03-forms-validation"
)

func main() {
	a := forms.NewApp()
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
