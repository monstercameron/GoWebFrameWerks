//go:build !js || !wasm

package testkit

import (
	"context"
	"net/url"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/clientmount"
	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MountApp starts the app given with WithApp at InitialURL the way App.Mount
// starts it in a browser when there is no server HTML, and returns the live
// TestDOM. Nothing is rendered on the server, so a page that begins with a
// loading state (such as an rx.NewResource over a local store) can be tested.
//
// It binds the locale, the feature flags and the setup values (app.WithSetup,
// app.WithProvide, app.WithProvideFactory), resolves the route with its guards
// and redirects, mounts the page and then runs app.WithOnMount. A navigation
// that commits another route disposes the old page and replaces it in the
// TestDOM; use TestDOM.Router to navigate, go back or go forward from a test. A
// query-only navigation keeps the page, as in a browser.
//
// Errors go to app.WithOnError, and the not-found and error pages of the router
// are mounted like any page. When a guard redirects the first load to another
// site, nothing is mounted. A path in hash mode belongs after "#" in InitialURL.
//
// An app.WithParallel runner is closed when the Env is disposed, as it is when
// a browser app shuts down.
func (e *Env) MountApp() *TestDOM {
	e.t.Helper()
	if e.app == nil {
		e.t.Fatalf("testkit.MountApp: no *app.App configured (use testkit.WithApp)")
		return nil
	}
	cfg := clientmount.ConfigOf(e.app)
	loc, err := url.Parse(e.initialURL)
	if err != nil {
		e.t.Fatalf("testkit.MountApp: InitialURL(%q): %v", e.initialURL, err)
		return nil
	}
	var search, hash string
	if loc.RawQuery != "" {
		search = "?" + loc.RawQuery
	}
	if loc.Fragment != "" {
		hash = "#" + loc.EscapedFragment()
	}
	startURL := cfg.StartURL(loc.EscapedPath(), search, hash, cfg.Mux.HashMode())

	owner := e.rootOwner.NewChild()
	ownerCtx := rx.WithOwner(e.ctx, owner)
	dom := newTestDOM(e.t, e, ownerCtx, owner)
	e.registerDOM(dom)

	// Setup may start goroutines that report errors while ctx is still built.
	var errCtx atomic.Pointer[context.Context]
	errCtx.Store(&ownerCtx)
	owner.SetErrorHandler(func(err error) bool {
		if cfg.OnError == nil {
			return false
		}
		cfg.OnError(*errCtx.Load(), err)
		return true
	})
	ctx := cfg.BindParallel(ownerCtx, owner)
	bootLocale := ""
	if e.localeSet {
		bootLocale = e.locale
	}
	ctx = cfg.BindContext(ctx, bootLocale, nil)

	pages := clientmount.NewPages(ctx, owner)
	dom.router = pages.BindRouter(cfg.Mux, startURL, func(res *router.MatchResult, node h.Node) {
		if node != nil {
			dom.replaceOrSwapPage(pages.Enter(res), res, node)
		}
		if cfg.Mux.A11yFocus() {
			dom.moveFocusOnRoute()
		}
	})
	routerbridge.SetOnReuseFocus(dom.router, func() {
		if cfg.Mux.A11yFocus() {
			dom.moveFocusOnRoute()
		}
	})
	dom.ctx = pages.Context()
	rootCtx := dom.ctx
	errCtx.Store(&rootCtx)

	res, err := pages.Open(cfg.Mux, dom.router, startURL, false, func(ctx context.Context, err error) {
		if cfg.OnError != nil {
			cfg.OnError(ctx, err)
			return
		}
		e.t.Logf("testkit.MountApp: rendering %q failed (register app.WithOnError to handle it): %v", startURL, err)
	}, func(res *router.MatchResult, node h.Node) {
		dom.replaceOrSwapPage(pages.Enter(res), res, node)
	})
	if err != nil {
		e.t.Fatalf("testkit.MountApp: resolving %q: %v", startURL, err)
		return dom
	}
	if res.Redirect != nil && res.Redirect.External {
		e.t.Logf("testkit.MountApp: %q redirects to another site, %q; nothing is mounted", startURL, res.Redirect.Target)
		return dom
	}
	if cfg.OnMount != nil {
		cfg.OnMount(rootCtx)
	}
	e.Flush()
	return dom
}

// Router returns the router context of the app in this TestDOM, or nil when the
// TestDOM came from Mount. A test uses it to read the current route
// (Router().Path(rx.Untracked())) and to press Back, Forward or Navigate.
func (d *TestDOM) Router() *router.Context {
	if d == nil {
		return nil
	}
	return d.router
}

// replaceOrSwapPage updates the shared layout outlet in place when possible,
// or empties the document and mounts node under ctx when the layout chain changed.
func (d *TestDOM) replaceOrSwapPage(ctx context.Context, res *router.MatchResult, node h.Node) {
	if res != nil && routerbridge.SharedLayoutDepth(res) > 0 {
		rxinternal.BeginMount(d.env.rt)
		defer rxinternal.EndMount(d.env.rt)
		if routerbridge.ApplyLayoutSlot(res) {
			return
		}
		node = routerbridge.RebuildFullLayout(res, ctx)
	}
	mountCtx := ctx
	if res != nil {
		if outer, isLayout := routerbridge.OuterLayoutOwner(res); outer != nil {
			mountCtx = rx.WithOwner(ctx, outer)
			if isLayout {
				mountCtx = routerbridge.WithPersistentLayoutContext(mountCtx)
			}
		}
	}
	d.replacePage(mountCtx, node)
}

// replacePage empties the document, as the client does on every route change,
// and mounts node under ctx.
func (d *TestDOM) replacePage(ctx context.Context, node h.Node) {
	rxinternal.BeginMount(d.env.rt)
	defer rxinternal.EndMount(d.env.rt)

	d.clearChildren(d.root)
	d.mu.Lock()
	d.title, d.titleTmpl = "", ""
	d.titleStack = nil
	d.titleTmplStack = nil
	clear(d.meta)
	clear(d.metaStacks)
	clear(d.headStacks)
	clear(d.jsonldStacks)
	d.focused = nil
	d.mu.Unlock()
	d.mountNode(ctx, d.root, node)
}

// moveFocusOnRoute does what router.WithA11yFocus does in a browser after a
// route change: it focuses the main landmark or first heading and puts the page
// title into the polite live region.
func (d *TestDOM) moveFocusOnRoute() {
	title := d.Title()
	d.mu.RLock()
	target := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && (n.tag == "main" || n.tag == "h1" || n.attrs["role"] == "main")
	})
	live := findNodeDFS(d.root, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["data-fw-a11y-live"] == "polite"
	})
	d.mu.RUnlock()
	if target != nil {
		d.mu.Lock()
		if _, ok := target.attrs["tabindex"]; !ok {
			if target.attrs == nil {
				target.attrs = make(map[string]string)
			}
			target.attrs["tabindex"] = "-1"
		}
		d.mu.Unlock()
		nodeHandle(d, target).Focus()
	}
	if live != nil && title != "" {
		text := &domNode{kind: kindText, text: title}
		d.setChildren(live, []*domNode{text})
	}
}
