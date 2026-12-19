//go:build js && wasm

// Command static is the terminal as a page of plain static files: no server
// renders it and nothing is fetched from one. The screen lives in the URL
// fragment, so the page can sit under any path, for example a project site.
package main

import restaurant "github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant"

func main() {
	if err := restaurant.NewApp(restaurant.WithHashRouting()).Mount("#app"); err != nil {
		println("restaurant: mount failed:", err.Error())
	}
}
