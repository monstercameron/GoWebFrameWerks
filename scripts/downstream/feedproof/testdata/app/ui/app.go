package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"

	"app/shared"
)

func feedPage(feedID string) func(context.Context, *router.Context) h.Node {
	return func(ctx context.Context, rc *router.Context) h.Node {
		id := feedID
		if id == "" {
			id = rc.PeekPathValue("feed")
		}
		return feedView(ctx, id)
	}
}

func feedView(ctx context.Context, id string) h.Node {
	feed := shared.ReadFeed.Resource(ctx, func(*rx.Track) shared.FeedArgs { return shared.FeedArgs{FeedID: id} },
		// The key replays the server-rendered value, so hydration keeps its nodes.
		rx.WithKey[shared.FeedPage]("feed:"+id))
	s := newSession(ctx, id)
	field := kit.TextField(ctx, kit.TextFieldOpts{
		Label:     kit.Lit("Draft"),
		Name:      "draft",
		Value:     s.draft,
		Multiline: true,
		OnInput:   s.edit,
	})
	button := func(id, label string, do func()) h.Node {
		return h.Button(h.ID(id), h.Type("button"), h.Click(do), h.T(label))
	}
	text := func(id string, value *rx.Signal[string]) h.Node {
		return h.P(h.ID(id), h.Text(func(t *rx.Track) string { return value.Get(t) }))
	}
	return h.Main(
		h.H1(h.T("Shared feed")),
		h.Suspense(h.P(h.T("Loading feed…")), func(context.Context) h.Node {
			return h.Await(feed, func(_ context.Context, value rx.Read[shared.FeedPage]) h.Node {
				page := value.Peek()
				items := make([]h.Item, 0, len(page.Posts)+1)
				rows := make([]shared.Post, 0, len(page.Posts))
				for _, p := range page.Posts {
					items = append(items, h.Li(h.T(p.Body)))
					rows = append(rows, shared.Post{ID: p.PostID, Body: p.Body})
				}
				return h.Div(h.ID("ssr-posts"), h.Ul(items...), PostTable(rows))
			})
		}),
		widgets.Card(ctx, widgets.CardOpts{
			Title: kit.Lit("Write a post"),
			Body: func(context.Context) h.Node {
				return h.Div(
					field,
					button("suggest", "Suggest", s.suggest),
					button("apply", "Apply suggestion", s.apply),
					button("undo", "Undo", s.undo),
					button("review", "Review", s.review),
					button("publish", "Publish reviewed", s.publish),
					text("suggestion", s.suggestion),
					text("reviewed", s.reviewed),
				)
			},
		}),
		text("connection", s.connection),
		text("sequences", s.sequences),
		h.Pre(h.ID("live"), h.Text(func(t *rx.Track) string { return s.live.Get(t) })),
	)
}

// NewApp builds the shared browser and server app. The server passes the
// options that bind rendering to its procedures.
func NewApp(opts ...app.Option) *app.App {
	mux := router.New()
	mux.HandleIndex(feedPage("team"))
	mux.Handle("/feeds/{feed}", feedPage(""))
	return app.New(mux, append([]app.Option{app.WithRPC(shared.Registry)}, opts...)...)
}
