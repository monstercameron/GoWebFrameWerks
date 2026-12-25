package router

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// NavOption configures imperative navigation via Context.Navigate or Context.SetQuery.
type NavOption interface {
	applyNav(*navConfig)
}

type navOptionFn func(*navConfig)

func (f navOptionFn) applyNav(c *navConfig) { f(c) }

type navConfig struct {
	replace     bool
	scroll      bool
	hasScroll   bool
	scrollSaved bool
	fromHistory bool
	historyIdx  int
	noSticky    bool
	mergeQuery  bool
}

// WithReplace replaces the current history entry instead of pushing a new one.
func WithReplace() NavOption {
	return navOptionFn(func(c *navConfig) { c.replace = true })
}

// WithScroll controls whether navigation scrolls after committing: to the element
// the fragment names, or else to the top. Without this option a navigation to
// another page scrolls, one that changes only the query or fragment of the page
// scrolls to a fragment but never to the top, and SetQuery does not scroll.
func WithScroll(scroll bool) NavOption {
	return navOptionFn(func(c *navConfig) {
		c.scroll = scroll
		c.hasScroll = true
	})
}

type leaveGuardEntry struct {
	id uint64
	fn func(to Location) bool
}

// Navigate navigates imperatively to to using the bound Mux/history controller.
//
// A target without a path is relative to the current address, as in a browser:
// "?open=7" stays on the page and replaces the query, "#notes" also keeps the
// query, and "" is the current page without its fragment. In a page function the
// current address is that of the page being built. See WithMergeQuery to add to
// the query instead of replacing it.
//
// While a page is being built, by its page function or by an rx.Effect that the
// page function creates, a target on the same page takes effect once the page is
// on screen. The page is not built a second time for it, and until then the query
// reads as before. A target on another page replaces the one being built.
func (c *Context) Navigate(to string, opts ...NavOption) {
	if c == nil {
		return
	}
	from := c.here()
	var cfg navConfig
	cfg.scroll = true
	for _, opt := range opts {
		if opt != nil {
			opt.applyNav(&cfg)
		}
	}
	target := c.mux.resolveTarget(from, to, cfg.mergeQuery, cfg.noSticky)
	if c.holdNavigation(target, func() { c.Navigate(to, opts...) }) {
		return
	}
	c.target().navigateWithConfig(target, cfg)
}

// Back navigates one step backward in session history.
func (c *Context) Back() {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	hc := c.history
	c.mu.Unlock()
	if hc == nil {
		return
	}
	hc.back()
}

// Forward navigates one step forward in session history.
func (c *Context) Forward() {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	hc := c.history
	c.mu.Unlock()
	if hc == nil {
		return
	}
	hc.forward()
}

func (c *Context) addLeaveGuard(fn func(to Location) bool) uint64 {
	c = c.target()
	c.mu.Lock()
	c.nextLeaveID++
	id := c.nextLeaveID
	c.leaveGuards = append(c.leaveGuards, leaveGuardEntry{id: id, fn: fn})
	c.checkLeave = checkLeaveGuards
	c.mu.Unlock()
	return id
}

func (c *Context) removeLeaveGuard(id uint64) {
	c = c.target()
	c.mu.Lock()
	for i := range c.leaveGuards {
		if c.leaveGuards[i].id == id {
			copy(c.leaveGuards[i:], c.leaveGuards[i+1:])
			c.leaveGuards[len(c.leaveGuards)-1] = leaveGuardEntry{}
			c.leaveGuards = c.leaveGuards[:len(c.leaveGuards)-1]
			break
		}
	}
	c.mu.Unlock()
}

func checkLeaveGuards(c *Context, to Location) bool {
	c = c.target()
	c.mu.Lock()
	if len(c.leaveGuards) == 0 {
		c.mu.Unlock()
		return true
	}
	snap := make([]leaveGuardEntry, len(c.leaveGuards))
	copy(snap, c.leaveGuards)
	c.mu.Unlock()

	for _, g := range snap {
		if g.fn != nil && !g.fn(cloneLocation(to)) {
			return false
		}
	}
	return true
}

// OnBeforeLeave registers a navigation guard that is invoked before leaving the
// current route. It is automatically removed when ctx's rx.Owner is disposed.
func OnBeforeLeave(ctx context.Context, guard func(to Location) bool) {
	if guard == nil {
		return
	}
	rc := From(ctx)
	if rc == nil {
		return
	}
	id := rc.addLeaveGuard(guard)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			rc.removeLeaveGuard(id)
		})
	}
}

// OnActivate registers fn to run when the current route becomes active:
// after initial mount, and again each time a cached KeepAlive() route is
// re-shown after navigating back to it. If registered after the route is
// already active, fn runs immediately. Hooks registered in a child rx.Owner
// scope are automatically removed when that child scope disposes; route-level
// hooks are cleared when the route is finally disposed or evicted.
func OnActivate(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	lc := ensureRouteLifecycle(ctx)
	if lc == nil {
		return
	}
	id, fireNow := lc.addActivate(fn)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o != lc.pageOwner {
		o.OnCleanup(func() {
			lc.removeActivate(id)
		})
	}
	if fireNow {
		fn()
	}
}

// OnDeactivate registers fn to run when the current route becomes inactive:
// when navigating away from a KeepAlive() route (before hiding it, without
// disposing its owner), or before unmount when leaving/disposing a
// non-KeepAlive route or evicting a cached KeepAlive() route. Hooks registered
// in a child rx.Owner scope are automatically removed when that child scope
// disposes; route-level hooks are cleared when the route is finally disposed
// or evicted.
func OnDeactivate(ctx context.Context, fn func()) {
	if fn == nil {
		return
	}
	lc := ensureRouteLifecycle(ctx)
	if lc == nil {
		return
	}
	id := lc.addDeactivate(fn)
	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o != lc.pageOwner {
		o.OnCleanup(func() {
			lc.removeDeactivate(id)
		})
	}
}

// Active returns a reactive getter reporting whether path matches the current
// router path (exact or prefix match). A path that is only a query or a fragment
// belongs to every page, so it always matches.
func Active(ctx context.Context, path string, exact bool) rx.Getter[bool] {
	rc := From(ctx)
	if rc == nil {
		return func(*rx.Track) bool { return false }
	}
	active := activeMatch(path, exact)
	return func(t *rx.Track) bool { return active(rc, t) }
}

// activeMatch returns the test for a link to href being current. A target without
// a path is on whatever page is open, like the same link written with its path.
// A link with a path and a fragment (e.g. /services#brief) targets an in-page
// section rather than the page itself, so it is not marked aria-current="page".
func activeMatch(href string, exact bool) func(rc *Context, t *rx.Track) bool {
	if _, pathless := pathlessTarget(href); pathless {
		return func(*Context, *rx.Track) bool { return true }
	}
	target, _, hash := parseRawURL(href)
	if hash != "" {
		return func(*Context, *rx.Track) bool { return false }
	}
	return func(rc *Context, t *rx.Track) bool { return isPathActive(rc.Path(t), target, exact) }
}

func isPathActive(cur, target string, exact bool) bool {
	cur = normalizePath(cur)
	target = normalizePath(target)
	if exact {
		return cur == target
	}
	if target == "/" {
		return strings.HasPrefix(cur, "/")
	}
	return cur == target || strings.HasPrefix(cur, target+"/")
}

func scanLinkAttrs(items []h.Item, hasBlankTarget, hasDownload *bool) {
	for _, it := range items {
		if it == nil {
			continue
		}
		switch v := it.(type) {
		case view.ItemGroup:
			scanLinkAttrs(v.Items, hasBlankTarget, hasDownload)
		case view.Attr:
			if strings.EqualFold(v.Name, "target") && v.Value != "" && !strings.EqualFold(v.Value, "_self") {
				*hasBlankTarget = true
			}
			if strings.EqualFold(v.Name, "download") && v.Set {
				*hasDownload = true
			}
		}
	}
}

// linkHref returns the href an in-app Link renders at location cur, the address
// a click on it leads to. In hash mode a root-relative path is written as #/path,
// so that a new tab or a copied link stays in the app. The click handler still
// navigates to the plain path.
func (m *Mux) linkHref(cur Location, href string, opts LinkOptions) string {
	href = m.resolveTarget(cur, href, opts.MergeQuery, opts.NoStickyQuery)
	if strings.HasPrefix(href, "/") && m.HashMode() {
		return "#" + href
	}
	return href
}

type rawNavEntry struct {
	_           [0]func() // non-comparable: avoids emitting type_.eq helper in Wasm
	path        string
	totalNs     int64
	dataNs      int64
	renderNs    int64
	prefetchHit bool
	instantHint bool
}

func (c *Context) recordRawNav(path string, totalNs, dataNs, renderNs int64, prefetchHit, instantHint bool) {
	if c == nil {
		return
	}
	c = c.target()
	if c == nil {
		return
	}
	entry := rawNavEntry{
		path:        path,
		totalNs:     totalNs,
		dataNs:      dataNs,
		renderNs:    renderNs,
		prefetchHit: prefetchHit,
		instantHint: instantHint,
	}
	c.mu.Lock()
	if len(c.rawNavs) >= maxNavHistory {
		copy(c.rawNavs, c.rawNavs[1:])
		c.rawNavs[len(c.rawNavs)-1] = entry
	} else {
		c.rawNavs = append(c.rawNavs, entry)
	}
	cb := c.onNavRecord
	c.mu.Unlock()
	if cb != nil {
		cb()
	}
}
