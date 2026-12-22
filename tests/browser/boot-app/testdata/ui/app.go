// Package ui is the boot probe fixture for tests/browser/boot-loader.test.mjs.
// The test copies this file into a `fw new` scaffold, so it lives under
// testdata where the root module does not compile it.
package ui

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// HomePage renders a readable server document with a bumpable counter and an
// image the browser test can hold, which keeps the window load event pending.
func HomePage(_ context.Context, _ *router.Context) h.Node {
	count := rx.New(0)
	return h.Main(
		h.H1(h.T("Boot probe")),
		h.P(h.TestID("count"), h.Text(func(t *rx.Track) string {
			return "Count: " + strconv.Itoa(count.Get(t))
		})),
		h.Button(
			h.Type("button"),
			h.TestID("bump"),
			h.Click(func() { count.Update(func(v int) int { return v + 1 }) }),
			h.T("Bump"),
		),
		h.Img(h.Src("/slow.png"), h.Alt(""), h.TestID("slow")),
	)
}

// NewApp returns the probe app with the boot indicator on. The server passes
// the load mode; the client calls NewApp with no options.
func NewApp(opts ...app.Option) *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux, append([]app.Option{app.WithBootIndicator()}, opts...)...)
}
