// Package routingsample demonstrates GoWebFrameWerks routing, orthogonal nested
// layouts and prefixes, route guards, blocking loaders with RevalidateOnQuery
// and KeepAlive, OnBeforeLeave, Link, NotFound, and deepest-wins head merging.
package routingsample

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ItemData is the payload returned by the /items/{id} blocking loader.
type ItemData struct {
	ID    string
	Sort  string
	Title string
}

// Config configures optional hooks for NewAppWithConfig.
type Config struct {
	OnItemLoad func(id, sort string)
}

type forbiddenError struct {
	msg string
}

func (e forbiddenError) Error() string   { return e.msg }
func (e forbiddenError) HTTPStatus() int { return 403 }

// NewApp constructs the multi-page router sample application.
func NewApp() *app.App {
	return NewAppWithConfig(Config{})
}

// NewAppWithConfig constructs the multi-page router sample application with
// optional instrumentation hooks.
func NewAppWithConfig(cfg Config) *app.App {
	mux := router.New(router.WithViewTransition(), router.WithA11yFocus())

	mux.NotFound(notFoundPage)
	mux.ErrorPage(errorPage)

	mux.Layout(rootLayout, func(r *router.Mux) {
		r.HandleIndex(homePage)
		r.Handle("/login", loginPage)
		r.Handle("/editor", editorPage)

		r.Handle("/sso", func(_ context.Context, _ *router.Context) h.Node {
			return h.None()
		}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
			return router.ExternalRedirect("https://auth.example.com/sso", 302)
		}))

		r.Handle("/items/{id}",
			router.LoadedPage(
				func(_ context.Context, rc *router.Context) (ItemData, error) {
					id := rc.PathValue("id")
					sort := rc.Query("sort")
					if sort == "" {
						sort = "asc"
					}
					if cfg.OnItemLoad != nil {
						cfg.OnItemLoad(id, sort)
					}
					return ItemData{
						ID:    id,
						Sort:  sort,
						Title: "Item #" + id + " (" + sort + ")",
					}, nil
				},
				func(ctx context.Context, rc *router.Context, data rx.Read[ItemData]) router.Component {
					return &itemPage{
						rc:   rc,
						data: data,
					}
				},
			),
			router.KeepAlive(),
			router.RevalidateOnQuery("sort"),
		)

		r.Prefix("/admin", func(admin *router.Mux) {
			admin.Layout(adminLayout, func(ar *router.Mux) {
				ar.HandleIndex(adminIndexPage)
				ar.Handle("/users", adminUsersPage)
			}, router.WithGuard(adminGuard))
		})
	})

	return app.New(mux)
}

func adminGuard(_ context.Context, rc *router.Context) router.GuardResult {
	switch rc.Query("role") {
	case "admin":
		return router.Allow()
	case "guest":
		return router.Deny(forbiddenError{msg: "admin role required"})
	default:
		return router.SafeLocalRedirect("/login", "/", 302)
	}
}

func rootLayout(_ context.Context, rc *router.Context, outlet h.Node) h.Node {
	return h.Div(
		h.Attr("data-layout", "root"),
		head.TitleTemplate("%s | GoWebFrameWerks Router"),
		head.Title("App"),
		head.Meta("description", "Graduated router, nested layouts, guards, and loaders example"),
		h.Header(
			h.Nav(
				h.Attr("aria-label", "Primary"),
				router.Link("/", h.Text("Home")),
				h.Text(" "),
				router.Link("/items/42?sort=asc", h.Text("Item 42")),
				h.Text(" "),
				router.Link("/editor", h.Text("Editor")),
				h.Text(" "),
				router.Link("/admin?role=admin", h.Text("Admin")),
				h.Text(" "),
				router.Link("/login", h.Text("Login")),
			),
			h.P(
				h.Attr("data-navigating", "indicator"),
				h.BindText(func(t *rx.Track) string {
					if rc.Navigating(t) {
						return "Navigating..."
					}
					return "Ready"
				}),
			),
		),
		h.Main(
			h.Attr("tabindex", "-1"),
			outlet,
		),
	)
}

func adminLayout(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
	return h.Section(
		h.Attr("data-layout", "admin"),
		head.Title("Admin"),
		head.Meta("robots", "noindex"),
		h.H2(h.Text("Admin Console")),
		h.Nav(
			h.Attr("aria-label", "Admin"),
			router.Link("/admin?role=admin", h.Text("Overview")),
			h.Text(" "),
			router.Link("/admin/users?role=admin", h.Text("Users")),
		),
		h.Div(
			h.Attr("data-admin-outlet", "true"),
			outlet,
		),
	)
}

func homePage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		head.Title("Home"),
		h.H1(h.Text("Router, Nested Layouts, Guards & Loaders")),
		h.P(h.Text("Welcome to the graduated routing benchmark.")),
	)
}

func loginPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		head.Title("Sign In"),
		h.H1(h.Text("Sign In")),
		h.P(h.Text("Please authenticate with role=admin to access /admin.")),
		router.Link("/admin?role=admin", h.Text("Continue as Admin")),
	)
}

func adminIndexPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		head.Title("Admin Dashboard"),
		h.H1(h.Text("Admin Dashboard")),
		h.P(h.Text("Protected by adminGuard and wrapped in root + admin layouts.")),
	)
}

func adminUsersPage(_ context.Context, _ *router.Context) h.Node {
	return h.Div(
		head.Title("Admin Users"),
		h.H1(h.Text("Admin Users")),
		h.P(h.Text("Nested /admin/users route.")),
	)
}

type itemPage struct {
	rc   *router.Context
	data rx.Read[ItemData]
}

func (p *itemPage) View(_ context.Context) h.Node {
	idSig := p.rc.PathValueSignal("id")
	sortSig := p.rc.QuerySignal("sort")
	initial := p.data.Peek()

	return h.Article(
		head.Title("Item "+initial.ID),
		h.H1(h.BindText(func(t *rx.Track) string {
			return p.data.Get(t).Title
		})),
		h.P(
			h.Attr("data-item-id", initial.ID),
			h.BindText(func(t *rx.Track) string {
				id := idSig.Get(t)
				sort := sortSig.Get(t)
				if sort == "" {
					sort = p.data.Get(t).Sort
				}
				return "ID=" + id + " Sort=" + sort
			}),
		),
		h.Div(
			h.Button(
				h.Type("button"),
				h.OnClick(func(_ h.Event) {
					next := "desc"
					if p.rc.Query("sort") == "desc" {
						next = "asc"
					}
					p.rc.SetQuery("sort", next, router.WithReplace(), router.WithScroll(false))
				}),
				h.Text("Toggle Sort"),
			),
			h.Text(" "),
			router.Link("/items/"+nextItemID(initial.ID)+"?sort=asc", h.Text("Next Item")),
		),
	)
}

func nextItemID(cur string) string {
	n, err := strconv.Atoi(cur)
	if err != nil || n < 1 {
		return "1"
	}
	return strconv.Itoa(n + 1)
}

func editorPage(ctx context.Context, _ *router.Context) h.Node {
	dirty := rx.NewSignal(false)
	router.OnBeforeLeave(ctx, func(_ router.Location) bool {
		return !dirty.Peek()
	})

	return h.Div(
		head.Title("Editor"),
		h.H1(h.Text("Guarded Editor")),
		h.P(h.BindText(func(t *rx.Track) string {
			if dirty.Get(t) {
				return "Unsaved changes (navigation blocked)"
			}
			return "Clean (navigation allowed)"
		})),
		h.Button(
			h.Type("button"),
			h.OnClick(func(_ h.Event) {
				dirty.Set(!dirty.Peek())
			}),
			h.Text("Toggle Dirty"),
		),
	)
}

func notFoundPage(_ context.Context, rc *router.Context) h.Node {
	return h.Div(
		head.Title("Not Found"),
		h.H1(h.Text("404 Not Found")),
		h.P(h.Text("No route matched "+rc.Path(rx.Untracked))),
		router.Link("/", h.Text("Back Home")),
	)
}

func errorPage(_ context.Context, _ *router.Context, err error) h.Node {
	msg := "Access denied"
	if err != nil {
		msg = err.Error()
	}
	return h.Div(
		head.Title("Access Denied"),
		h.H1(h.Text("403 Forbidden")),
		h.P(h.Text(msg)),
		router.Link("/login", h.Text("Sign In")),
	)
}
