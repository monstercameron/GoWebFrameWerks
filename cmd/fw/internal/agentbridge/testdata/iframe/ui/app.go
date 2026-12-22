// Package ui is the page of the IFrame browser proof. The test writes
// frameOrigin, the origin of the dev server, into origin.go before the build,
// because h.IFrame checks Src against Origins at build time.
package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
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

// tall pushes the first frame below the fold. A frame that is in view loads
// before Wasm boots, so its load event fires before hydration attaches the
// handler; below the fold it waits (loading="lazy") until the test scrolls to it.
var tall = css.Style(css.Decls("height: 400vh"))

// HomePage renders two frames. The first is server-rendered and hydrated; the
// second appears on a click, so the client mounts it. Each frame reports what
// the browser sees through a dev-keyed signal the test reads.
func HomePage(context.Context, *router.Context) h.Node {
	hydratedState := rx.New("pending").DevKey("hydratedState")
	hydratedLoads := rx.New(0).DevKey("hydratedLoads")
	lateOpen := rx.New(false).DevKey("lateOpen")
	lateState := rx.New("pending").DevKey("lateState")
	lateLoads := rx.New(0).DevKey("lateLoads")

	return h.Main(
		h.Button(h.ID("show"), h.Type("button"), h.Click(func() { lateOpen.Set(true) }), h.T("Show late frame")),
		h.Div(tall),
		h.IFrame(h.IFrameOpts{
			Src:     frameOrigin + "/frame.html",
			Origins: []string{frameOrigin},
			Title:   "Hydrated frame",
		},
			h.ID("hydrated"),
			h.On("load", func(h.Event) { hydratedLoads.Update(func(n int) int { return n + 1 }) }),
			h.OnMount(func(_ context.Context, el *h.ElRef) { hydratedState.Set(frameState(el)) }),
		),
		h.If(lateOpen.Get, func(context.Context) h.Node {
			return h.IFrame(h.IFrameOpts{
				Src:     frameOrigin + "/frame.html",
				Origins: []string{frameOrigin},
				Title:   "Late frame",
				Sandbox: []string{"allow-scripts"},
				Allow:   []string{"fullscreen"},
			},
				h.ID("late"),
				h.On("load", func(h.Event) { lateLoads.Update(func(n int) int { return n + 1 }) }),
				h.OnMount(func(_ context.Context, el *h.ElRef) { lateState.Set(frameState(el)) }),
			)
		}),
	)
}
