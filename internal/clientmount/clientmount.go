// Package clientmount holds the steps of a client start that do not touch a
// DOM: binding the app's context, resolving and rendering the first route, and
// owning the page that is on screen. The browser runtime (app.App.Mount) and the
// headless harness (testkit) both run these steps, so they cannot drift apart.
package clientmount

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Runner is the part of app.ParallelRunner that a client start uses.
type Runner interface {
	BindRuntime(ctx context.Context) context.Context
	Close() error
}

// Config is what a client start needs from an *app.App. Nil fields are skipped.
type Config struct {
	Mux       *router.Mux
	Parallel  Runner
	BindI18n  func(ctx context.Context, bootLocale string) context.Context
	BindFlags func(ctx context.Context, bootFlags map[string]bool) context.Context
	Setup     func(ctx context.Context) context.Context
	OnError   func(ctx context.Context, err error)
	OnMount   func(ctx context.Context)
	// StartURL turns the parts of a browser location into the route URL.
	StartURL func(pathname, search, hash string, hashMode bool) string
}

// BindParallel attaches the app's parallel runner to ctx and closes it when
// owner is disposed.
func (c Config) BindParallel(ctx context.Context, owner *rx.Owner) context.Context {
	if c.Parallel == nil {
		return ctx
	}
	ctx = c.Parallel.BindRuntime(ctx)
	owner.OnCleanup(func() {
		_ = c.Parallel.Close() // nothing can act on a close error during teardown
	})
	return ctx
}

// BindContext binds the locale and the feature flags and then runs the setup
// hooks, which may read both. Boot values are empty without server HTML.
func (c Config) BindContext(ctx context.Context, bootLocale string, bootFlags map[string]bool) context.Context {
	if c.BindI18n != nil {
		ctx = c.BindI18n(ctx, bootLocale)
	}
	if c.BindFlags != nil {
		ctx = c.BindFlags(ctx, bootFlags)
	}
	if c.Setup != nil {
		if next := c.Setup(ctx); next != nil {
			ctx = next
		}
	}
	return ctx
}

// configOf is immutable wiring: package app sets it once from init, on native
// builds only, and it holds no per-App state.
var configOf func(app any) Config

// Register installs the function that reads a Config from an *app.App. Only the
// init function of package app may call it.
func Register(fn func(app any) Config) { configOf = fn }

// ConfigOf returns the Config of an *app.App.
func ConfigOf(app any) Config {
	if configOf == nil {
		return Config{}
	}
	return configOf(app)
}

// Pages owns the page that is on screen: which rx.Owner it lives under and which
// context it renders with.
type Pages struct {
	root *rx.Owner

	mu      sync.Mutex
	ctx     context.Context
	page    *rx.Owner
	commits uint64
}

// NewPages returns a Pages for the app root context ctx, whose owner is root.
// The current page is disposed with root.
func NewPages(ctx context.Context, root *rx.Owner) *Pages {
	p := &Pages{root: root, ctx: ctx}
	root.OnCleanup(func() {
		if prev := p.swap(nil); prev != nil {
			prev.Dispose()
		}
	})
	return p
}

func (p *Pages) swap(next *rx.Owner) (prev *rx.Owner) {
	p.mu.Lock()
	defer p.mu.Unlock()
	prev, p.page = p.page, next
	return prev
}

// Context returns the root context, which carries the router after BindRouter.
func (p *Pages) Context() context.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ctx
}

// BindRouter binds mux to the root context at url. onCommit runs for every later
// navigation that commits another route.
func (p *Pages) BindRouter(mux *router.Mux, url string, onCommit func(res *router.MatchResult, node h.Node)) *router.Context {
	var wrapped func(res *router.MatchResult, node h.Node)
	if onCommit != nil {
		wrapped = func(res *router.MatchResult, node h.Node) {
			p.mu.Lock()
			p.commits++
			p.mu.Unlock()
			onCommit(res, node)
		}
	}
	rc := mux.Bind(p.Context(), url, wrapped)
	p.mu.Lock()
	p.ctx = router.WithContext(p.ctx, rc)
	p.mu.Unlock()
	return rc
}

func (p *Pages) commitCount() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.commits
}

// Open resolves url with its guards and redirects, renders the page, commits the
// match to rc and calls mount to put the page on screen. report receives a render
// error; the node is then the error page, or empty. A redirect to another site is
// not rendered, committed or mounted: the caller must check res.Redirect.
//
// The commit and the mount are one rxinternal mount, so that what the page did to
// its own address while it was built happens when it is on screen.
//
// The page gets its own owner, so the next page can replace it. With keep, it
// renders under the root owner instead and lives as long as the app.
func (p *Pages) Open(mux *router.Mux, rc *router.Context, url string, keep bool, report func(ctx context.Context, err error), mount func(res *router.MatchResult, node h.Node)) (*router.MatchResult, error) {
	startCommits := p.commitCount()
	ctx := p.Context()
	res, err := mux.Resolve(ctx, url)
	if err != nil {
		return nil, err
	}
	if res.Redirect != nil && res.Redirect.External {
		return res, nil
	}
	// Before the render, so that page code reads the target's address.
	rc.ReplaceRedirect(res)
	var page *rx.Owner
	if !keep {
		page = p.root.NewChild()
		ctx = rx.WithOwner(ctx, page)
	}
	node, renderErr := res.Render(ctx)
	if renderErr != nil && report != nil {
		report(ctx, renderErr)
	}
	if node == nil {
		node = h.None()
	}
	if page != nil {
		res.SetPageOwner(page)
	}
	rt := p.root.Runtime()
	rxinternal.BeginMount(rt)
	defer rxinternal.EndMount(rt)
	rc.CommitMatch(res)
	if p.commitCount() == startCommits && (res.Context == nil || res.Context == rc) {
		mount(res, node)
	}
	return res, nil
}

// Enter makes the page of res the current one, disposes the page before it and
// returns the context to mount the new page with. A nil res gets a new owner.
func (p *Pages) Enter(res *router.MatchResult) context.Context {
	var next *rx.Owner
	if res != nil {
		next = res.PageOwner()
	}
	if next == nil {
		next = p.root.NewChild()
	}
	if prev := p.swap(next); prev != nil && prev != next && res == nil {
		prev.Dispose()
	}
	return p.pageContext(res, next)
}

// Restart disposes the current page and returns a context with a new owner, to
// mount the page of res again after a failed hydration.
func (p *Pages) Restart(res *router.MatchResult) context.Context {
	if prev := p.swap(nil); prev != nil {
		prev.Dispose()
	}
	next := p.root.NewChild()
	p.swap(next)
	if res != nil {
		res.SetPageOwner(next)
	}
	return p.pageContext(res, next)
}

func (p *Pages) pageContext(res *router.MatchResult, owner *rx.Owner) context.Context {
	ctx := rx.WithOwner(p.Context(), owner)
	if res != nil && res.Context != nil {
		ctx = router.WithContext(ctx, res.Context)
	}
	return ctx
}
