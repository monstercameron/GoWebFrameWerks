// Package redirectapp is the fixture for the first-load redirect browser test
// (tests/browser/redirect.test.mjs). Each "old" route has a guard that sends
// the visitor to a "new" one.
package redirectapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// NewApp returns the fixture app. "/app" holds the same redirect under a path
// prefix. hashMode selects hash routing.
func NewApp(hashMode bool, opts ...app.Option) *app.App {
	var muxOpts []router.MuxOption
	if hashMode {
		muxOpts = append(muxOpts, router.WithHashMode())
	}
	mux := router.New(muxOpts...)
	mux.Handle("/", page("home"))
	mux.Handle("/plain", page("plain"))
	mux.Handle("/new", page("new"))
	mux.Handle("/other", page("other"))
	mux.Handle("/old", page("old"), redirectTo("/new?view=data#section"))
	mux.Handle("/older", page("older"), redirectTo("/old"))
	mux.Prefix("/app", func(m *router.Mux) {
		m.Handle("/old", page("app-old"), redirectTo("/app/new?view=data"))
		m.Handle("/new", page("app-new"))
	})
	return app.New(mux, opts...)
}

func redirectTo(target string) router.RouteOption {
	return router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.SafeLocalRedirect(target, "/", 301)
	})
}

func page(name string) router.PageFunc {
	return func(_ context.Context, rc *router.Context) h.Node {
		arrival := rc.Arrival().String()
		return h.Div(h.TestID("page"), h.Data("name", name), h.Data("arrival", arrival),
			h.H2(h.ID("section"), h.T(name)),
			h.Button(h.TestID("nav"), h.Click(func() { rc.Navigate("/other") }), h.T("other")),
			h.Button(h.TestID("nav-old"), h.Click(func() { rc.Navigate("/old") }), h.T("old")),
		)
	}
}
