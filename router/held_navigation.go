package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// holdNavigation keeps nav, a navigation to target, until the page that c is the
// request scope of is on screen, and reports whether it did. Only a navigation
// that stays on that page is held. Run at once it would be measured against the
// page before this one, or against no page on the first load, and so would build
// the page again and throw away the build that asked for it.
//
// nav is a call to make again rather than an address, so that several held
// changes of the query add up.
func (c *Context) holdNavigation(target string, nav func()) bool {
	if c == nil || c.live == nil {
		return false
	}
	loc := c.locSig.Peek()
	path, _, _ := parseRawURL(target)
	c.mu.Lock()
	defer c.mu.Unlock()
	// Once something is held, later calls wait behind it: the last one must win.
	if c.scopeOwner == nil || loc.Pattern == "" || path != loc.Path ||
		c.committed.Load() && len(c.held) == 0 {
		return false
	}
	c.held = append(c.held, nav)
	return true
}

// releaseNavigations runs the navigations that scope held, once the mount in
// progress is over. They are dropped if the page is gone by then. owner owns the
// page.
func (c *Context) releaseNavigations(scope *Context, owner *rx.Owner) {
	if scope == nil || scope == c {
		return
	}
	scope.mu.Lock()
	waiting := len(scope.held) > 0
	if owner == nil {
		owner = scope.scopeOwner
	}
	scope.mu.Unlock()
	if !waiting {
		return
	}
	rx.AfterCommit(rx.WithOwner(context.Background(), owner), func() {
		scope.mu.Lock()
		held := scope.held
		scope.held = nil
		scope.mu.Unlock()
		for _, nav := range held {
			if c.locSig.Peek().Path != scope.locSig.Peek().Path {
				return
			}
			nav()
		}
	})
}
