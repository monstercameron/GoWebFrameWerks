// Package ui defines the shared CSR + SSR application for example 06.
package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/shared"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// NewApp constructs the shared GoWebFrameWerks application wired with
// shared.RPC and a streaming Suspense feed route.
func NewApp() *app.App {
	mux := router.New()
	mux.Handle("/", feedPage)
	return app.New(mux, app.WithRPC(shared.RPC))
}

func feedPage(ctx context.Context, _ *router.Context) h.Node {
	feedRes := shared.LoadFeed.Resource(ctx, func(*rx.Track) shared.FeedRequest {
		return shared.FeedRequest{Limit: 10}
	})
	createAct := shared.CreatePost.Use(ctx)
	author := rx.NewSignal("gopher")
	body := rx.NewSignal("")

	return h.Div(
		h.H1(h.Text("Full-Stack RPC & Streaming SSR")),
		h.Form(
			h.OnSubmit(func(h.Event) {
				b := body.Peek()
				if b == "" {
					return
				}
				createAct.Submit(shared.CreatePostRequest{
					Author: author.Peek(),
					Body:   b,
				})
				body.Set("")
			}),
			h.Input(
				h.Type("text"),
				h.Placeholder("Author"),
				h.BindValue(author),
			),
			h.Input(
				h.Type("text"),
				h.Placeholder("Write a post..."),
				h.BindValue(body),
			),
			h.Button(
				h.Type("submit"),
				h.BindBoolAttr("disabled", func(t *rx.Track) bool {
					return createAct.Pending(t)
				}),
				h.Text("Post"),
			),
		),
		h.P(
			h.BindText(func(t *rx.Track) string {
				if createAct.Pending(t) {
					return "Submitting..."
				}
				if err := createAct.Err(t); err != nil {
					return "Error: " + err.Error()
				}
				if out, ok := createAct.Value(t); ok {
					return "Created post " + out.Post.ID
				}
				return ""
			}),
		),
		h.Suspense(
			h.P(h.Text("Loading feed...")),
			func(_ context.Context) h.Node {
				return h.Await(feedRes, func(_ context.Context, v rx.Read[shared.FeedResponse]) h.Node {
					feed := v.Peek()
					items := make([]h.Item, 0, len(feed.Posts))
					for _, p := range feed.Posts {
						items = append(items, h.Li(h.Text(p.Author+": "+p.Body)))
					}
					return h.Ul(items...)
				})
			},
		),
	)
}
