// Package ui is the page of the ModalDialog browser proof.
package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// NewApp is the application both the server and the Wasm client mount.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux)
}

// HomePage renders a dialog that starts open, a dialog the page opens, and a
// dialog the page can unmount. Dev-keyed signals and a focus record let the test
// see each step.
func HomePage(context.Context, *router.Context) h.Node {
	bootOpen := rx.New(true).DevKey("bootOpen")
	open := rx.New(false).DevKey("open")
	hostOpen := rx.New(false).DevKey("hostOpen")
	active := rx.New("").DevKey("activeAfterClose")
	flips := rx.New(0).DevKey("flips")
	dlg := &h.ElRef{}

	return h.Main(
		h.ModalDialog(bootOpen,
			h.ID("boot"),
			h.P(h.T("Boot body")),
			h.ModalBody(bootOpen, func(context.Context) h.Node { return h.Div(h.T("Boot contents")) }),
		),
		h.Button(h.ID("mount"), h.Type("button"), h.Click(func() { hostOpen.Set(true) }), h.T("Mount")),
		h.Button(h.ID("open"), h.Type("button"), h.Click(func() { open.Set(true) }), h.T("Open")),
		h.If(hostOpen.Get, func(context.Context) h.Node {
			return h.ModalDialog(open,
				h.ID("dlg"),
				h.Ref(dlg),
				h.On("close", func(h.Event) { active.Set(activeElementID()) }),
				h.ModalBody(open, func(context.Context) h.Node {
					return h.Div(
						h.P(h.T("Dialog body")),
						h.Button(h.ID("flip"), h.Type("button"), h.Click(func() {
							open.Set(false)
							open.Set(true)
							flips.Update(func(n int) int { return n + 1 })
						}), h.T("Flip")),
						h.Button(h.ID("closeref"), h.Type("button"), h.Click(func() { dlg.Close() }), h.T("Close by ref")),
						h.Button(h.ID("unmount"), h.Type("button"), h.Click(func() { hostOpen.Set(false) }), h.T("Unmount")),
						h.Form(h.Attr("method", "dialog"),
							h.Button(h.ID("submit"), h.Type("submit"), h.T("Submit form"))),
					)
				}),
			)
		}),
	)
}
