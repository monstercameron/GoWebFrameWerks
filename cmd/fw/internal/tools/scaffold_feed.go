package tools

import "fmt"

const (
	feedWidgetsVersion = "v0.15.3"
	feedWireVersion    = "v0.1.1-0.20261221030811-a1ee0737cc10"
	feedSQLVersion     = "v0.1.1-0.20261221030811-a1ee0737cc10"
)

func feedTemplateFiles(modName string) map[string]string {
	return map[string]string{
		"go.mod": fmt.Sprintf(`module %s

go 1.28rc1

require (
	github.com/monstercameron/GoWebFrameWerks %s
	github.com/monstercameron/GoWebFrameWidgets %s
	github.com/monstercameron/GoWebFrameWire %s
	github.com/monstercameron/GoWebFrameWire/providers/sql %s
)
`, modName, PinnedFrameworkVersion(), feedWidgetsVersion, feedWireVersion, feedSQLVersion),
		"assets.go": defaultTemplateFiles(modName)["assets.go"],
		"shared/feed.go": `// Package shared defines the feed payloads used by browser, server and native callers.
package shared

import "github.com/monstercameron/GoWebFrameWerks/rpc"

// Post is one published feed item.
type Post struct {
	ID   string ` + "`json:\"id\"`" + `
	Body string ` + "`json:\"body\"`" + `
}

// PublishInput is the editable body accepted by Publish.
type PublishInput struct {
	Body string ` + "`json:\"body\"`" + `
}

// Registry contains the feed procedures shared by the Wasm and server apps.
var Registry = rpc.NewRegistry()

// List returns the current feed.
var List = rpc.Query[struct{}, []Post](Registry, "feed.list")

// Publish adds one feed item.
var Publish = rpc.Action[PublishInput, Post](Registry, "feed.publish")
`,
		"ui/app.go": fmt.Sprintf(`package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"

	"%s/shared"
)

func feedPage(ctx context.Context, _ *router.Context) h.Node {
	body := rx.New("")
	feed := shared.List.Resource(ctx, func(*rx.Track) struct{} { return struct{}{} })
	publish := shared.Publish.Bind(ctx)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		if _, ok := publish.Data(t); ok {
			feed.Refetch()
		}
	})
	return h.Main(
		h.H1(h.T("Shared feed")),
		widgets.Card(ctx, widgets.CardOpts{
			Title: kit.Lit("Publish a post"),
			Body: func(context.Context) h.Node {
				return h.Form(
					h.Submit(func() {
						if value := body.Peek(); value != "" {
							publish.Submit(shared.PublishInput{Body: value})
							body.Set("")
						}
					}),
					h.Label(h.HtmlFor("feed-body"), h.T("Post")),
					h.Textarea(h.ID("feed-body"), h.BindValue(body)),
					h.Button(h.Type("submit"), h.BindBoolAttr("disabled", publish.IsPending), h.T("Publish")),
				)
			},
		}),
		h.P(h.Role("status"), h.Text(func(t *rx.Track) string {
			if publish.Err(t) != nil {
				return "The post could not be published."
			}
			if publish.IsPending(t) {
				return "Publishing…"
			}
			if post, ok := publish.Data(t); ok {
				return "Published " + post.ID
			}
			return "Posts are shared through one typed RPC contract."
		})),
		h.Suspense(h.P(h.T("Loading feed…")), func(context.Context) h.Node {
			return h.Await(feed, func(_ context.Context, value rx.Read[[]shared.Post]) h.Node {
				items := value.Peek()
				children := make([]h.Item, 0, len(items))
				for _, post := range items {
					children = append(children, h.Li(h.T(post.Body)))
				}
				return h.Ul(children...)
			})
		}),
	)
}

// NewApp builds the shared browser and server app.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(feedPage)
	return app.New(mux, app.WithRPC(shared.Registry))
}
`, modName),
		"cmd/client/main.go": fmt.Sprintf(`//go:build js && wasm

package main

import "%s/ui"

func main() {
	_ = ui.NewApp().Mount("#app")
}
`, modName),
		"cmd/server/main.go": fmt.Sprintf(`//go:build !js || !wasm

package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWire/providers/sql/postgres"
	"github.com/monstercameron/GoWebFrameWire/wire"

	assets "%s"
	"%s/shared"
	"%s/ui"
)

func requireFeedSession(next http.Handler, token string) http.Handler {
	return wire.Chain(next, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			cookie, err := r.Cookie("feed_session")
			if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
}

func createFeedSession(w http.ResponseWriter, r *http.Request, token string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil || subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "feed_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func main() {
	a := ui.NewApp()
	var mu sync.Mutex
	posts := []shared.Post{{ID: "post-1", Body: "Welcome to the shared feed."}}
	var pool *sql.DB
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		var err error
		pool, err = postgres.Open(context.Background(), dsn)
		if err != nil {
			log.Fatal(err)
		}
		defer pool.Close()
		if err := pool.Ping(); err != nil {
			log.Fatal(err)
		}
	}
	rpc.Handle(a, shared.List, func(ctx context.Context, _ struct{}) ([]shared.Post, error) {
		if pool != nil {
			rows, err := pool.QueryContext(ctx, "SELECT id, body FROM feed_posts ORDER BY id")
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var result []shared.Post
			for rows.Next() {
				var post shared.Post
				if err := rows.Scan(&post.ID, &post.Body); err != nil {
					return nil, err
				}
				result = append(result, post)
			}
			return result, rows.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]shared.Post(nil), posts...), nil
	})
	rpc.Handle(a, shared.Publish, func(ctx context.Context, input shared.PublishInput) (shared.Post, error) {
		if pool != nil {
			var id int64
			err := pool.QueryRowContext(ctx, "INSERT INTO feed_posts (body) VALUES ($1) RETURNING id", input.Body).Scan(&id)
			return shared.Post{ID: strconv.FormatInt(id, 10), Body: input.Body}, err
		}
		mu.Lock()
		defer mu.Unlock()
		post := shared.Post{ID: "post-" + strconv.Itoa(len(posts)+1), Body: input.Body}
		posts = append(posts, post)
		return post, nil
	})
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	token := os.Getenv("FEED_TOKEN")
	if token == "" {
		token = "development-only-change-me"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /_feed/session", func(w http.ResponseWriter, r *http.Request) { createFeedSession(w, r, token) })
	appHandler := a.Handler(app.WithAssets(assets.Dist()), app.WithHealthChecks("/healthz", "/readyz"), app.WithSSRMode(app.SSRBuffered))
	mux.Handle("/", requireFeedSession(appHandler, token))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
`, modName, modName, modName),
		"README.md": `# Shared feed

Generated by fw new --template=feed. The same Go types and typed RPC
procedures are used by the Wasm client and native server. Widgets supplies the
accessible post form, and Wire wraps the Werks HTTP handler.

## Run locally

go mod tidy
fw check
go run ./cmd/server

Set FEED_TOKEN before starting the server. Exchange it for a HttpOnly session
with POST /_feed/session using a token form field, then open http://localhost:8080.
Build the browser client with fw build. Without DATABASE_URL the starter stores
posts in process memory. For shared PostgreSQL storage, apply scripts/001_feed.sql
to a disposable database, set DATABASE_URL, and run both servers with that same URL.
`,
		"scripts/001_feed.sql": "CREATE TABLE feed_posts (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, body TEXT NOT NULL);\n",
		"dist/.gitkeep":        "",
	}
}
