//go:build js && wasm

package main

import offlinepwa "github.com/monstercameron/GoWebFrameWerks/examples/08-offline-pwa-idb"

func main() {
	if err := offlinepwa.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
	select {}
}
