//go:build js && wasm

// Command pseudo_app is the page the fw_styles pseudo-state test inspects. The
// test finds source lines by the "mark:" comments.
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

var press = css.Style( // mark:press
	css.Decls("background-color: rgb(1, 1, 1)"),
	css.Hover(css.Decls("background-color: rgb(2, 2, 2)")),
	css.Active(css.Decls("background-color: rgb(3, 3, 3)")),
)

var checkedBox = css.Global(css.LayerBase, "#agree:checked", css.Decls("outline-style: solid")) // mark:checked

func home(context.Context, *router.Context) h.Node {
	return h.Main(
		h.Button(h.ID("press"), h.Type("button"), press, h.T("Press")),
		h.Input(h.ID("agree"), h.Type("checkbox"), h.Checked(false)),
	)
}

func main() {
	mux := router.New()
	mux.HandleIndex(home)
	a := app.New(mux, app.WithGlobalCSS(checkedBox))
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
