//go:build js && wasm

package main

import (
	i18ndash "github.com/monstercameron/GoWebFrameWerks/examples/04-i18n-rtl-dashboard"
)

func main() {
	if err := i18ndash.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
}
