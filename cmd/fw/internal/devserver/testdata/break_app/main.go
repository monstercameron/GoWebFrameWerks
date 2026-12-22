//go:build js && wasm

// Command break_app is the page the devtools.Break pause test drives. Its bump
// function is the Go frame the test expects Chrome to show when the break pauses.
package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/devtools"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var clicks = rx.New(0)

func bump() {
	clicks.Update(func(v int) int { return v + 1 })
	devtools.Break("pause.demo", devtools.Int("clicks", clicks.Peek()))
}

func home(context.Context, *router.Context) h.Node {
	return h.Main(
		h.P(h.ID("count"), h.Text(func(t *rx.Track) string { return "Count: " + strconv.Itoa(clicks.Get(t)) })),
		h.Button(h.ID("bump"), h.Type("button"), h.Click(bump), h.T("Bump")),
	)
}

func main() {
	mux := router.New()
	mux.HandleIndex(home)
	a := app.New(mux)
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
