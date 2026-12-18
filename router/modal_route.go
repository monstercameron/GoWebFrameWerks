package router

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// modalRouteOps decouples Mux/Context from modal overlay handling via function
// fields (mirroring keepAliveCacheOps) so apps that never call AsModalFrom
// dead-code-eliminate modal overlay rendering, restore, and signal allocation in Wasm.
type modalRouteOps struct {
	patterns []parsedPattern
	prepare  func(c *Context, cur Location, res *MatchResult) *modalPending
}

type modalPending struct {
	bgLoc            Location
	bgURL            string
	bgOwner          *rx.Owner
	bgLC             *routeLifecycle
	bgNode           h.Node
	bgPattern        string
	bgRoute          *compiledRoute
	wrap             func(path string, bgNode, modalNode h.Node) h.Node
	commitOpenLocked func(c *Context, pageOwner *rx.Owner, lc *routeLifecycle, node h.Node, pushedHist bool) func()
}

type modalState struct {
	activeSig  *rx.Signal[bool]
	bgPathSig  *rx.Signal[string]
	bgURL      string
	bgLoc      Location
	bgOwner    *rx.Owner
	bgLC       *routeLifecycle
	bgNode     h.Node
	bgPattern  string
	bgRoute    *compiledRoute
	modalOwner *rx.Owner
	modalLC    *routeLifecycle
	pushedHist bool

	tryRestore    func(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, hc *historyController) (restoredPath string, ok bool)
	leaveLocked   func(c *Context, pageOwner *rx.Owner, lc *routeLifecycle, prevOwner *rx.Owner, prevLC *routeLifecycle) func()
	disposeLocked func(c *Context, activeOwner *rx.Owner, activeLC *routeLifecycle) func()
}

func ensureModalStateLocked(c *Context) *modalState {
	if c.modal == nil {
		c.modal = &modalState{
			activeSig:     rx.New(false),
			bgPathSig:     rx.New(""),
			tryRestore:    modalTryRestore,
			leaveLocked:   modalLeaveLocked,
			disposeLocked: modalDisposeLocked,
		}
	}
	return c.modal
}

func modalDisposeLocked(c *Context, activeOwner *rx.Owner, activeLC *routeLifecycle) func() {
	ms := c.modal
	if ms == nil {
		return nil
	}
	modalBgOwner, modalBgLC := ms.bgOwner, ms.bgLC
	modalOwn, modalOwnLC := ms.modalOwner, ms.modalLC
	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	return func() {
		if modalOwnLC != nil && modalOwnLC != activeLC {
			modalOwnLC.deactivate()
			modalOwnLC.clear()
		}
		if modalOwn != nil && modalOwn != activeOwner {
			modalOwn.Dispose()
		}
		if modalBgLC != nil && modalBgLC != activeLC && modalBgLC != modalOwnLC {
			modalBgLC.deactivate()
			modalBgLC.clear()
		}
		if modalBgOwner != nil && modalBgOwner != activeOwner && modalBgOwner != modalOwn {
			modalBgOwner.Dispose()
		}
	}
}

func modalLeaveLocked(c *Context, pageOwner *rx.Owner, lc *routeLifecycle, prevOwner *rx.Owner, prevLC *routeLifecycle) func() {
	ms := c.modal
	if ms == nil || !ms.activeSig.Peek() {
		return nil
	}
	prevModalOwn, prevModalLC := ms.modalOwner, ms.modalLC
	prevBgOwn, prevBgLC := ms.bgOwner, ms.bgLC
	activeSig, bgPathSig := ms.activeSig, ms.bgPathSig
	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	ms.bgURL = ""
	ms.bgLoc = Location{}
	ms.bgPattern = ""
	ms.pushedHist = false
	return func() {
		if activeSig != nil {
			activeSig.Set(false)
		}
		if bgPathSig != nil {
			bgPathSig.Set("")
		}
		if prevModalLC != nil && prevModalLC != lc && prevModalLC != prevLC {
			prevModalLC.deactivate()
			prevModalLC.clear()
		}
		if prevModalOwn != nil && prevModalOwn != pageOwner && prevModalOwn != prevOwner {
			prevModalOwn.Dispose()
		}
		if prevBgLC != nil && prevBgLC != lc && prevBgLC != prevLC {
			prevBgLC.deactivate()
			prevBgLC.clear()
		}
		if prevBgOwn != nil && prevBgOwn != pageOwner && prevBgOwn != prevOwner {
			prevBgOwn.Dispose()
		}
	}
}

func modalTryRestore(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, _ *historyController) (string, bool) {
	c.mu.Lock()
	ms := c.modal
	if ms == nil || !ms.activeSig.Peek() || ms.bgLoc.Path != targetPath || ms.bgOwner == nil || ms.bgOwner.Disposed() {
		c.mu.Unlock()
		return "", false
	}
	bgLoc := cloneLocation(ms.bgLoc)
	bgOwner := ms.bgOwner
	bgLC := ms.bgLC
	bgNode := ms.bgNode
	bgPattern := ms.bgPattern
	bgRoute := ms.bgRoute
	modalOwner := ms.modalOwner
	modalLC := ms.modalLC
	activeSig := ms.activeSig
	bgPathSig := ms.bgPathSig

	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	ms.bgURL = ""
	ms.bgLoc = Location{}
	ms.bgPattern = ""
	ms.pushedHist = false

	c.activePageOwner = bgOwner
	c.activeLifecycle = bgLC
	c.activeNode = bgNode
	c.keepAlivePattern = bgPattern
	if bgLC != nil {
		c.revalidator = bgLC.getRevalidator()
	}
	c.navCancel = nil
	hc := c.history
	c.mu.Unlock()

	c.navigatingSig.Set(false)
	if modalLC != nil && modalLC != bgLC {
		modalLC.deactivate()
		modalLC.clear()
	}
	if modalOwner != nil && modalOwner != bgOwner {
		modalOwner.Dispose()
	}
	activeSig.Set(false)
	bgPathSig.Set("")
	bgLoc.RawQuery = targetQuery
	bgLoc.Hash = targetHash
	c.setLocation(bgLoc)
	if hc != nil {
		var bgPage PageFunc
		var bgLayouts []LayoutFunc
		if bgRoute != nil {
			bgPage = bgRoute.page
			bgLayouts = bgRoute.layouts
		}
		hc.commit(bgLoc, &MatchResult{
			Location:  bgLoc,
			Page:      bgPage,
			Layouts:   bgLayouts,
			Status:    200,
			Context:   c,
			pageOwner: bgOwner,
			lifecycle: bgLC,
			node:      bgNode,
		}, bgNode, cfg)
	}
	return bgLoc.Path, true
}

func modalPrepare(patterns []parsedPattern) func(c *Context, cur Location, res *MatchResult) *modalPending {
	return func(c *Context, cur Location, res *MatchResult) *modalPending {
		if res.Denied || res.NotFound || c.mux == nil || c.mux.root == nil {
			return nil
		}
		c.mu.Lock()
		fromLoc := cur
		bgOwn := c.activePageOwner
		bgLC := c.activeLifecycle
		bgNode := c.activeNode
		bgPat := c.keepAlivePattern
		if c.modal != nil && c.modal.activeSig.Peek() && c.modal.bgLoc.Path != "" {
			fromLoc = c.modal.bgLoc
			bgOwn = c.modal.bgOwner
			bgLC = c.modal.bgLC
			bgNode = c.modal.bgNode
			bgPat = c.modal.bgPattern
		}
		c.mu.Unlock()

		if !matchModalFrom(patterns, fromLoc.Path) {
			return nil
		}
		bgRt, _ := c.mux.root.match(fromLoc.Path)
		res.IsModal = true
		if res.Context != nil {
			res.Context.reqModalActive = true
			res.Context.reqModalBgPath = fromLoc.Path
		}
		pending := &modalPending{
			bgLoc:     cloneLocation(fromLoc),
			bgURL:     formatURL(fromLoc.Path, fromLoc.RawQuery, fromLoc.Hash),
			bgOwner:   bgOwn,
			bgLC:      bgLC,
			bgNode:    bgNode,
			bgPattern: bgPat,
			bgRoute:   bgRt,
			wrap:      wrapModalOverlay,
		}
		pending.commitOpenLocked = func(c *Context, pageOwner *rx.Owner, lc *routeLifecycle, node h.Node, pushedHist bool) func() {
			ms := ensureModalStateLocked(c)
			var prevModalOwn *rx.Owner
			var prevModalLC *routeLifecycle
			if ms.activeSig.Peek() {
				prevModalOwn = ms.modalOwner
				prevModalLC = ms.modalLC
			}
			ms.bgLoc = cloneLocation(pending.bgLoc)
			ms.bgURL = pending.bgURL
			ms.bgOwner = pending.bgOwner
			ms.bgLC = pending.bgLC
			ms.bgNode = pending.bgNode
			ms.bgPattern = pending.bgPattern
			ms.bgRoute = pending.bgRoute
			ms.modalOwner = pageOwner
			ms.modalLC = lc
			ms.pushedHist = pushedHist
			c.activePageOwner = pageOwner
			c.activeLifecycle = lc
			c.activeNode = node
			c.revalidator = lc.getRevalidator()
			c.keepAlivePattern = ""
			activeSig, bgPathSig := ms.activeSig, ms.bgPathSig
			return func() {
				// Dispose only a replaced previous modal, NEVER the preserved background route!
				if prevModalLC != nil && prevModalLC != lc && prevModalLC != pending.bgLC {
					prevModalLC.deactivate()
					prevModalLC.clear()
				}
				if prevModalOwn != nil && prevModalOwn != pageOwner && prevModalOwn != pending.bgOwner {
					prevModalOwn.Dispose()
				}
				if activeSig != nil {
					activeSig.Set(true)
				}
				if bgPathSig != nil {
					bgPathSig.Set(pending.bgLoc.Path)
				}
			}
		}
		return pending
	}
}

// AsModalFrom configures a route to open as a modal overlay when reached via
// in-app navigation from a route matching any pattern in fromPatterns.
// On a direct visit (initial load/refresh) or when navigating from a
// non-matching route, the route renders as a normal full page.
func AsModalFrom(fromPatterns ...string) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		var parsed []parsedPattern
		for _, p := range fromPatterns {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			// parsePattern("/") compiles to a catch-all subtree match, whereas
			// AsModalFrom("/") should match only the exact root path "/".
			if p == "/" {
				p = "/{$}"
			}
			parsed = append(parsed, parsePattern(p))
		}
		if len(parsed) == 0 {
			return
		}
		if c.modalOps == nil {
			c.modalOps = &modalRouteOps{}
		}
		c.modalOps.patterns = append(c.modalOps.patterns, parsed...)
		c.modalOps.prepare = modalPrepare(c.modalOps.patterns)
	})
}

func matchModalFrom(patterns []parsedPattern, fromPath string) bool {
	if len(patterns) == 0 || fromPath == "" {
		return false
	}
	norm := normalizePath(fromPath)
	segs := splitPathSegments(norm)
	for _, pat := range patterns {
		if _, ok := pat.match(segs); ok {
			return true
		}
	}
	return false
}

func wrapModalOverlay(path string, bgNode, modalNode h.Node) h.Node {
	if modalNode == nil {
		modalNode = h.None()
	}
	overlay := h.Div(
		h.Role("dialog"),
		h.Attr("aria-modal", "true"),
		h.Data("fw-modal-route", path),
		modalNode,
	)
	if bgNode != nil {
		return h.Fragment(bgNode, overlay)
	}
	return overlay
}

// IsModal reports whether the current route is open as an intercepting modal
// overlay, tracking reactive dependencies when t != nil.
func (c *Context) IsModal(t *rx.Track) bool {
	if c == nil {
		return false
	}
	if c.live != nil {
		if c.committed.Load() {
			return c.live.IsModal(t)
		}
		return c.reqModalActive
	}
	c.mu.Lock()
	ms := ensureModalStateLocked(c)
	sig := ms.activeSig
	c.mu.Unlock()
	return sig.Get(t)
}

// ModalBackgroundPath returns the path of the preserved background route when
// a modal route is open, or "" otherwise. Tracks reactive dependencies when t != nil.
func (c *Context) ModalBackgroundPath(t *rx.Track) string {
	if c == nil {
		return ""
	}
	if c.live != nil {
		if c.committed.Load() {
			return c.live.ModalBackgroundPath(t)
		}
		return c.reqModalBgPath
	}
	c.mu.Lock()
	ms := ensureModalStateLocked(c)
	sig := ms.bgPathSig
	c.mu.Unlock()
	return sig.Get(t)
}

// DismissModal closes the active modal route overlay and returns cleanly to
// the preserved background route without disposing its state. It is a no-op
// when no modal route is active.
func (c *Context) DismissModal() {
	c = c.target()
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.disposed || c.modal == nil || !c.modal.activeSig.Peek() {
		c.mu.Unlock()
		return
	}
	bgURL := c.modal.bgURL
	bgPath := c.modal.bgLoc.Path
	pushedHist := c.modal.pushedHist
	hc := c.history
	c.mu.Unlock()

	if bgURL == "" {
		bgURL = bgPath
	}
	if bgURL == "" {
		bgURL = "/"
	}
	if pushedHist && hc != nil {
		// Navigate back through history when the modal pushed an entry so
		// session history stays aligned. navigateWithConfig restores the
		// retained background owner/node directly.
		c.Back()
		return
	}
	c.Navigate(bgURL, WithReplace())
}
