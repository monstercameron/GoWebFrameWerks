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
	return app.New(mux,
		app.WithDocument(document),
		app.WithOnMount(app.OnMountReplayBootEvents),
	)
}

// document puts the boot replay script ahead of the body, so it is listening
// before the frame or the image below is parsed and can load.
func document(ctx context.Context, s app.DocumentSlots) h.Node {
	s.Head = h.Fragment(h.Script(h.Src("/boot_replay.js")), s.Head)
	return app.DefaultDocument(ctx, s)
}

// tall pushes the second server frame far enough down that loading="lazy" holds
// it back until the test scrolls to it. Chrome starts a lazy frame up to 2500px
// ahead of the viewport.
var tall = css.Style(css.Decls("height: 20000px"))

// HomePage renders an image and three frames. The image and the first frame are
// server-rendered and in view, so they load before Wasm boots; the far frame is
// server-rendered and loads after hydration; the late frame appears on a click,
// so the client mounts it. Each reports what the browser sees through a
// dev-keyed signal the test reads.
func HomePage(context.Context, *router.Context) h.Node {
	hydratedState := rx.New("pending").DevKey("hydratedState")
	hydratedLoads := rx.New(0).DevKey("hydratedLoads")
	lateOpen := rx.New(false).DevKey("lateOpen")
	lateState := rx.New("pending").DevKey("lateState")
	lateLoads := rx.New(0).DevKey("lateLoads")
	imageLoads := rx.New(0).DevKey("imageLoads")
	farLoads := rx.New(0).DevKey("farLoads")

	return h.Main(
		h.Button(h.ID("show"), h.Type("button"), h.Click(func() { lateOpen.Set(true) }), h.T("Show late frame")),
		h.Img(h.ID("dot"), h.Src("/dot.svg"), h.Alt(""),
			h.On("load", func(h.Event) { imageLoads.Update(func(n int) int { return n + 1 }) }),
		),
		h.IFrame(h.IFrameOpts{
			Src:     frameOrigin + "/frame.html",
			Origins: []string{frameOrigin},
			Title:   "Hydrated frame",
		},
			h.ID("hydrated"),
			h.On("load", func(h.Event) { hydratedLoads.Update(func(n int) int { return n + 1 }) }),
			h.OnMount(func(_ context.Context, el *h.ElRef) { hydratedState.Set(frameState(el)) }),
		),
		h.Div(tall),
		h.IFrame(h.IFrameOpts{
			Src:     frameOrigin + "/frame.html",
			Origins: []string{frameOrigin},
			Title:   "Far frame",
		},
			h.ID("far"),
			h.On("load", func(h.Event) { farLoads.Update(func(n int) int { return n + 1 }) }),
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
