//go:build js && wasm

// Command styles_app is the page the fw_styles and fw_css_coverage tests
// inspect. The tests find source lines by the "mark:" comments.
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var tokens = css.NewTokens("app", css.VarDecl{Name: "button-bg", Value: "#eeeeee"}) // mark:token

var darkTokens = css.GlobalMedia(css.LayerTokens, "(prefers-color-scheme: dark)", ":root", css.RawDecl("--app-button-bg", "#808080")) // mark:dark

var button = css.Style( // mark:button
	css.Decls("background: var(--app-button-bg); color: rgb(0, 0, 0)"),
	css.FocusVisible(css.Decls("outline: 3px solid rgb(0, 128, 0)")),
)

var aboutText = css.Style(css.Decls("font-style: italic")) // mark:about

var deadStyle = css.Style(css.Decls("color: rgb(1, 2, 3)")) // mark:dead

func home(context.Context, *router.Context) h.Node {
	saving := rx.New(true)
	return h.Main(
		h.Button(h.ID("save"), h.Type("button"), button,
			css.When(saving.Get, css.Color("rgb(200, 0, 0)")), // mark:when
			h.T("Save")),
	)
}

func about(context.Context, *router.Context) h.Node {
	return h.Main(h.P(h.ID("about"), aboutText, h.T("About")))
}

func main() {
	_ = deadStyle
	mux := router.New()
	mux.HandleIndex(home)
	mux.Handle("/about", about)
	a := app.New(mux, app.WithGlobalCSS(tokens.Global(), darkTokens))
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
