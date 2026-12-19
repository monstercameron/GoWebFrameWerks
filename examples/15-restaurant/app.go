package restaurant

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	storeKey = rx.NewKey[*Store]()
	hashKey  = rx.NewKey[bool]()
)

// useStore returns the app's state layer.
func useStore(ctx context.Context) *Store { return rx.MustUse(ctx, storeKey) }

// managerGuard keeps manager-only screens behind the manager role: anyone else
// is sent back to the floor with an explanation.
func managerGuard(ctx context.Context, _ *router.Context) router.GuardResult {
	if useStore(ctx).CurrentRole(rx.Untracked()) == pos.Manager {
		return router.Allow()
	}
	return router.SafeLocalRedirect("/floor?denied=1", "/floor", 302)
}

// Option adjusts how NewApp wires the terminal.
type Option func(*config)

type config struct{ hash bool }

// WithHashRouting keeps the current screen in the URL fragment (/#/tables/3)
// instead of the path, so the page can be served as plain static files from
// any subpath with no server behind it. A hash-routed app is client-only: it
// cannot be rendered on the server.
func WithHashRouting() Option { return func(c *config) { c.hash = true } }

// NewApp builds the application shared by the browser client and the server.
func NewApp(opts ...Option) *app.App {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	muxOpts := []router.MuxOption{router.WithA11yFocus()}
	if cfg.hash {
		muxOpts = append(muxOpts, router.WithHashMode())
	}
	mux := router.New(muxOpts...)
	mux.NotFound(notFoundPage)
	mux.Layout(shellLayout, func(r *router.Mux) {
		r.HandleIndex(safe(floorPage))
		r.Handle("/floor", safe(floorPage))
		r.Handle("/tables/{id}", safe(tablePage))
		r.Handle("/tables/{id}/bill", safe(billPage))
		r.Handle("/kds/{station}", safe(kdsPage))
		r.Handle("/sim", safe(simPage))
		r.Handle("/reports", safe(reportsPage), router.WithGuard(managerGuard))
		r.Handle("/history", safe(historyPage), router.WithGuard(managerGuard))
		r.Handle("/settings", safe(settingsPage), router.WithGuard(managerGuard))
	})
	return app.New(mux,
		app.WithGlobalCSS(themeGlobals()...),
		app.WithDocument(document),
		app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: Locales, CookieName: "fw_locale", Bundle: NewBundle()}),
		app.WithProvideFactory(storeKey, NewStore),
		app.WithProvide(hashKey, cfg.hash),
		app.WithOnError(func(_ context.Context, err error) { reportCrash(err) }),
	)
}

// document is the HTML shell: the default document plus the portal root the
// dialogs, drawers and toasts render into.
func document(_ context.Context, s app.DocumentSlots) h.Node {
	return h.Html(h.Lang(s.Lang), h.Dir(s.Dir),
		h.Head(h.Meta(h.Charset("utf-8")),
			h.Meta(h.Name("viewport"), h.Content("width=device-width, initial-scale=1, viewport-fit=cover")),
			h.Meta(h.Name("color-scheme"), h.Content("light dark")),
			s.Head, s.Preloads, s.Styles),
		h.Body(s.Body, app.PortalSlot("modal-root"), s.BootScripts))
}

// safe wraps a screen in the framework's error boundary. A panic while a
// screen renders shows a clear message with a way out, in place of a blank
// page; the shell around it keeps working.
func safe(page func(context.Context, *router.Context) h.Node) func(context.Context, *router.Context) h.Node {
	return func(ctx context.Context, rc *router.Context) h.Node {
		return h.ErrorBoundary(func(_ error, reset func()) h.Node {
			return h.Div(emptyBox, h.TestID("crash"), h.Role("alert"), icon("alert", sx("width: 40px; height: 40px")),
				h.H1(pageTitle, tr(ctx, "crash.title")), h.P(sx("max-width: 46ch"), tr(ctx, "crash.body")),
				h.Div(wrapRow, sx("justify-content: center"),
					h.Button(btnBase, h.Type("button"), h.TestID("crash-retry"), tr(ctx, "crash.retry"), h.Click(reset)),
					router.Link("/floor", btnPrimary, tr(ctx, "order.to_floor"))))
		}, func(ctx context.Context) h.Node { return page(ctx, rc) })
	}
}

// navLink is an in-app link. With history routing it is the router's link. In
// hash mode the router would still render href="/floor", which opens the wrong
// page from a middle-click, "open in new tab" or a copied address, so the link
// is built here with the fragment in its href and the same click handling.
//
// TODO(router): router.Link should prefix the fragment itself in hash mode.
func navLink(path string, items ...h.Item) h.Node {
	return h.If(func(*rx.Track) bool { return true }, func(ctx context.Context) h.Node {
		if hash, _ := rx.Use(ctx, hashKey); !hash {
			return router.Link(path, items...)
		}
		rc := router.From(ctx)
		attrs := make([]h.Item, 0, len(items)+3)
		attrs = append(attrs, h.Href("#"+path), h.BindAttr("aria-current", func(t *rx.Track) string {
			if cur := rc.Path(t); cur == path || strings.HasPrefix(cur, path+"/") {
				return "page"
			}
			return ""
		}), h.On("click", func(ev h.Event) {
			if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
				return
			}
			ev.PreventDefault()
			rc.Navigate(path)
		}))
		return h.A(append(attrs, items...)...)
	})
}
