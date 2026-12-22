// Package externalcssapp is the fixture for the external-stylesheet browser test
// (tests/browser/external-css.test.mjs). "/" is served with WithExternalCSS and
// "/inline" with the default inline output; both routes hydrate the same client.
package externalcssapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	// revealStyle is component CSS. It is added after hydration by CSSOM when the
	// toggle opens, so it covers the client-side insert path.
	revealStyle = css.Style(css.Color("rgb(7, 7, 7)"))
	otherStyle  = css.Style(css.Color("rgb(4, 5, 6)"))
)

// NewApp returns the fixture app. The global rules are the ones that must
// arrive exactly once, however the page was rendered.
func NewApp(opts ...app.Option) *app.App {
	globals := app.WithGlobalCSS(
		css.Reset(css.BoxSizing("border-box")),
		css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"}),
		css.Global(css.LayerBaseState, "button.fw-probe", css.Color("rgb(1, 2, 3)")),
		css.Global(css.LayerBaseState, "button.fw-probe", css.Padding("5px")),
	)
	mux := router.New()
	mux.Handle("/", page)
	mux.Handle("/inline", page)
	mux.Handle("/csr", page)
	mux.Handle("/other", other)
	return app.New(mux, append([]app.Option{globals}, opts...)...)
}

func page(ctx context.Context, rc *router.Context) h.Node {
	open := rx.New(false)
	return h.Div(h.TestID("page"),
		h.Button(h.Attr("class", "fw-probe"), h.TestID("probe"), h.T("probe")),
		h.Button(h.TestID("toggle"), h.Click(func() { open.Set(!open.Peek()) }), h.T("toggle")),
		h.Button(h.TestID("nav"), h.Click(func() { rc.Navigate("/other") }), h.T("nav")),
		h.If(open.Get, func(context.Context) h.Node {
			return h.P(h.TestID("revealed"), revealStyle, h.T("revealed"))
		}),
	)
}

func other(context.Context, *router.Context) h.Node {
	return h.Div(h.TestID("page-other"),
		h.Button(h.Attr("class", "fw-probe"), h.TestID("probe"), h.T("other")),
		h.P(otherStyle, h.T("other page")),
	)
}
