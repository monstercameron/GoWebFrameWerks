package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// holdNavigation keeps nav, a navigation to target, until the page that c is the
// request scope of (or the live Context while that page's held navigations are
// still waiting for the mount to end) is on screen, and reports whether it did.
// Only a navigation that stays on that page is held. Run at once it would be
// measured against the page before this one, or against no page on the first load,
// and so would build the page again and throw away the build that asked for it.
//
// nav is a call to make again rather than an address, so that several held
// changes of the query add up.
func (c *Context) holdNavigation(target string, nav func()) bool {
	if c == nil {
		return false
	}
	path, _, _ := parseRawURL(target)
	if c.live != nil {
		loc := c.locSig.Peek()
		c.mu.Lock()
		if !c.committed.Load() {
			if c.scopeOwner == nil || loc.Pattern == "" {
				c.mu.Unlock()
				return false
			}
			if path != loc.Path {
				// Leaving this page discards what it held for itself.
				c.held = nil
				c.mu.Unlock()
				return false
			}
			c.held = append(c.held, nav)
			c.mu.Unlock()
			return true
		}
		c.mu.Unlock()
		c = c.live
	}
	// Once held navigations have been transferred to live, later same-page calls
	// (such as from h.OnMount or OnActivate via router.From(ctx)) wait behind them
	// so that the last call wins; a call to another page discards them.
	c.mu.Lock()
	if len(c.pendingHeld) == 0 {
		c.mu.Unlock()
		return false
	}
	if path != c.pendingHeldPath {
		c.pendingHeld = nil
		c.pendingHeldPath = ""
		c.pendingHeldOwner = nil
		c.mu.Unlock()
		return false
	}
	c.pendingHeld = append(c.pendingHeld, nav)
	c.mu.Unlock()
	return true
}

func (c *Context) clearHeld() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.held = nil
	c.mu.Unlock()
}

// commitScope marks request scope c as committed, attaches it as a follower of
// live, and moves any held navigations onto live so later same-page calls before
// AfterCommit queue behind them in order. It returns the owner that scopes the
// page's AfterCommit release (po, or c.scopeOwner when po is nil).
func (c *Context) commitScope(pagePath string, po *rx.Owner) *rx.Owner {
	if c == nil || c.live == nil {
		return po
	}
	live := c.live
	c.mu.Lock()
	if c.committed.Load() {
		owner := c.scopeOwner
		c.mu.Unlock()
		if po != nil {
			return po
		}
		return owner
	}
	c.committed.Store(true)
	owner := c.scopeOwner
	held := c.held
	c.held = nil
	c.mu.Unlock()

	heldOwner := po
	if heldOwner == nil {
		heldOwner = owner
	}

	live.mu.Lock()
	live.followers = append(live.followers, c)
	if len(held) > 0 {
		live.pendingHeld = held
		live.pendingHeldPath = pagePath
		live.pendingHeldOwner = heldOwner
	} else {
		live.pendingHeld = nil
		live.pendingHeldPath = ""
		live.pendingHeldOwner = nil
	}
	live.mu.Unlock()

	if owner != nil {
		owner.OnCleanup(func() {
			live.removeFollower(c)
			c.released.Set(true)
		})
	}
	return heldOwner
}

// releaseNavigations runs the navigations held for the page that just committed,
// once the mount in progress is over. They are dropped if the page is gone by
// then. po is MatchResult.PageOwner (nil when kept under the root owner); owner
// scopes the AfterCommit callback.
func (c *Context) releaseNavigations(po, owner *rx.Owner) {
	c.mu.Lock()
	waiting := len(c.pendingHeld) > 0
	heldOwner := c.pendingHeldOwner
	c.mu.Unlock()
	if !waiting {
		return
	}
	if owner == nil {
		owner = heldOwner
	}
	if owner == nil {
		c.drainPendingHeld(po, heldOwner)
		return
	}
	rx.AfterCommit(rx.WithOwner(context.Background(), owner), func() {
		c.drainPendingHeld(po, heldOwner)
	})
}

func (c *Context) drainPendingHeld(po, heldOwner *rx.Owner) {
	c.mu.Lock()
	if len(c.pendingHeld) == 0 || c.pendingHeldOwner != heldOwner || c.disposed {
		c.mu.Unlock()
		return
	}
	if po != nil && c.activePageOwner != po {
		c.pendingHeld = nil
		c.pendingHeldPath = ""
		c.pendingHeldOwner = nil
		c.mu.Unlock()
		return
	}
	held := c.pendingHeld
	pagePath := c.pendingHeldPath
	c.pendingHeld = nil
	c.pendingHeldPath = ""
	c.pendingHeldOwner = nil
	c.mu.Unlock()

	for _, nav := range held {
		if c.locSig.Peek().Path != pagePath {
			return
		}
		if po != nil {
			c.mu.Lock()
			stillActive := !c.disposed && c.activePageOwner == po
			c.mu.Unlock()
			if !stillActive || po.Disposed() {
				return
			}
		}
		nav()
	}
}

// supersededAfterCommit reports whether a navigation or disposal replaced the
// page that committed at commitNavID (with pagePath and optional page owner po).
func (c *Context) supersededAfterCommit(commitNavID uint64, pagePath string, po *rx.Owner) bool {
	c.mu.Lock()
	disposed := c.disposed
	navChanged := c.navID != commitNavID
	activeOwner := c.activePageOwner
	c.mu.Unlock()
	if disposed {
		return true
	}
	if po != nil && (activeOwner != po || po.Disposed()) {
		return true
	}
	if navChanged && c.locSig.Peek().Path != pagePath {
		return true
	}
	return false
}
