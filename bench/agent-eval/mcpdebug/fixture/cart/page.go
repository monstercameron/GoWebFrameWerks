package cart

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Page renders the shop with its header badge.
func Page(ctx context.Context) h.Node {
	s := NewStore(ctx)
	return h.Main(
		h.Header(
			h.Span(h.TestID("badge"), h.Text(func(t *rx.Track) string {
				return "Cart (" + strconv.Itoa(s.Count.Get(t)) + ")"
			})),
		),
		h.H1(h.T("Shop")),
		h.Button(h.TestID("add-apple"), h.Type("button"), h.Click(s.AddApple), h.T("Add apple")),
		h.Button(h.TestID("add-pear"), h.Type("button"), h.Click(s.AddPear), h.T("Add pear")),
		h.Ul(
			h.Li(h.TestID("line-apples"), h.Text(func(t *rx.Track) string {
				return "Apples: " + strconv.Itoa(s.Apples.Get(t))
			})),
			h.Li(h.TestID("line-pears"), h.Text(func(t *rx.Track) string {
				return "Pears: " + strconv.Itoa(s.Pears.Get(t))
			})),
		),
	)
}

// NewApp serves the shop at the index route.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		return Page(ctx)
	})
	return app.New(mux)
}
