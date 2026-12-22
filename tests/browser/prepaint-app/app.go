// Package prepaintapp is the fixture for the pre-paint browser test
// (tests/browser/prepaint.test.mjs). The page sets data-theme on <html> from
// localStorage, the color scheme, or a fallback, before first paint.
package prepaintapp

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// NewApp returns the fixture app. "/" carries the pre-paint directive; "/plain"
// does not, and serves as the control.
func NewApp(opts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			head.PrePaint("data-theme",
				head.WithPrePaintStorage("theme"),
				head.WithPrePaintColorScheme("light", "dark"),
				head.WithPrePaintValues("light", "dark"),
				head.WithPrePaintFallback("light")),
			h.TestID("page"),
			h.T("theme probe"),
		)
	})
	mux.Handle("/plain", func(context.Context, *router.Context) h.Node {
		return h.Div(h.TestID("page"), h.T("plain"))
	})
	return app.New(mux, opts...)
}
