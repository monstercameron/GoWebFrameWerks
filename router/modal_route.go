package router

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// modalRouteHandler decouples Mux/Context from modal overlay handling via
// unexported interfaces so apps that never call AsModalFrom dead-code-eliminate
// all modal structs, signals, and type metadata in Wasm builds.
type modalRouteHandler interface {
	prepare(c *Context, cur Location, res *MatchResult) modalPendingCommit
}

type modalPendingCommit interface {
	wrapNode(path string, modalNode h.Node) h.Node
	// commitOpenLocked opens the modal. The caller then runs cleanup, which
	// disposes a modal that this one replaces, and signals, which sets the modal
	// signals, in the batch that sets the location.
	commitOpenLocked(c *Context, pageOwner *rx.Owner, lc lifecycleController, node h.Node, modalLayouts []layoutFrame, pushedHist bool) (cleanup, signals func())
}

type modalController interface {
	tryRestore(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, hc *historyController) (restoredPath string, ok bool)
	// leaveLocked closes the modal for a page that replaces it and its background.
	// Its results are used as those of commitOpenLocked, and are nil when no modal
	// is open.
	leaveLocked(c *Context, pageOwner *rx.Owner, lc lifecycleController, prevOwner *rx.Owner, prevLC lifecycleController) (cleanup, signals func())
	disposeLocked(c *Context, activeOwner *rx.Owner, activeLC lifecycleController) func()
	// follow copies live's modal signals into this request scope's.
	follow(live *Context)
}

type modalRouteOps struct {
	patterns []parsedPattern
}

type modalPending struct {
	bgLoc     Location
	bgURL     string
	bgOwner   *rx.Owner
	bgLC      lifecycleController
	bgNode    h.Node
	bgPattern string
	bgRoute   *compiledRoute
}

func (p *modalPending) wrapNode(path string, modalNode h.Node) h.Node {
	return wrapModalOverlay(path, p.bgNode, modalNode)
}

func (p *modalPending) commitOpenLocked(c *Context, pageOwner *rx.Owner, lc lifecycleController, node h.Node, modalLayouts []layoutFrame, pushedHist bool) (cleanup, signals func()) {
	ms := ensureModalStateLocked(c)
	var prevModalOwn *rx.Owner
	var prevModalLC lifecycleController
	var prevModalLayouts []layoutFrame
	var prevBgLayoutDomOwner *rx.Owner
	var prevBgPageDomOwner *rx.Owner
	wasOpen := ms.activeSig.Peek()
	if wasOpen {
		prevModalOwn = ms.modalOwner
		prevModalLC = ms.modalLC
		prevModalLayouts = ms.modalLayouts
	} else {
		ms.bgLayouts = c.activeLayouts
		c.activeLayouts = nil
		if len(ms.bgLayouts) > 0 && ms.bgLayouts[0].domOwner != nil {
			prevBgLayoutDomOwner = ms.bgLayouts[0].domOwner
			ms.bgLayouts[0].domOwner = nil
		}
		if c.activeDOMOwner != nil {
			prevBgPageDomOwner = c.activeDOMOwner
			c.activeDOMOwner = nil
		}
		if c.keepAlivePattern != "" {
			if entries := c.kaEntriesLocked(); entries != nil {
				if e := entries[c.keepAlivePattern]; e != nil && e.owner == p.bgOwner && e.domOwner != nil {
					if prevBgPageDomOwner == nil {
						prevBgPageDomOwner = e.domOwner
					}
					e.domOwner = nil
				}
			}
		}
	}
	ms.bgLoc = cloneLocation(p.bgLoc)
	ms.bgURL = p.bgURL
	ms.bgOwner = p.bgOwner
	ms.bgLC = p.bgLC
	ms.bgNode = p.bgNode
	ms.bgPattern = p.bgPattern
	ms.bgRoute = p.bgRoute
	ms.modalOwner = pageOwner
	ms.modalLC = lc
	ms.modalLayouts = modalLayouts
	ms.pushedHist = pushedHist
	c.activePageOwner = pageOwner
	c.activeLifecycle = lc
	c.activeNode = node
	c.activeRootNode = node
	if lc != nil {
		c.revalidator = lc.getRevalidator()
	} else {
		c.revalidator = nil
	}
	c.keepAlivePattern = ""
	activeSig, bgPathSig := ms.activeSig, ms.bgPathSig
	cleanup = func() {
		// Dispose only a replaced previous modal and the cleared DOM mount owner
		// of the background layout; NEVER dispose the preserved background route
		// or its persistent layout owner!
		if prevModalLC != nil && prevModalLC != lc && prevModalLC != p.bgLC {
			prevModalLC.deactivate()
			prevModalLC.clear()
		}
		if prevModalOwn != nil && prevModalOwn != pageOwner && prevModalOwn != p.bgOwner {
			prevModalOwn.Dispose()
		}
		disposeLayoutFrames(prevModalLayouts)
		if prevBgLayoutDomOwner != nil {
			prevBgLayoutDomOwner.Dispose()
		}
		if prevBgPageDomOwner != nil && prevBgPageDomOwner != prevBgLayoutDomOwner {
			prevBgPageDomOwner.Dispose()
		}
	}
	return cleanup, func() {
		activeSig.Set(true)
		bgPathSig.Set(p.bgLoc.Path)
	}
}

type modalState struct {
	activeSig    *rx.Signal[bool]
	bgPathSig    *rx.Signal[string]
	bgURL        string
	bgLoc        Location
	bgOwner      *rx.Owner
	bgLC         lifecycleController
	bgNode       h.Node
	bgPattern    string
	bgRoute      *compiledRoute
	bgLayouts    []layoutFrame
	modalOwner   *rx.Owner
	modalLC      lifecycleController
	modalLayouts []layoutFrame
	pushedHist   bool
}

func ensureModalStateLocked(c *Context) *modalState {
	if ms, ok := c.modal.(*modalState); ok && ms != nil {
		return ms
	}
	ms := &modalState{
		// Both are zero except in a request scope that renders a modal.
		activeSig: rx.New(c.reqModalActive),
		bgPathSig: rx.New(c.reqModalBgPath),
	}
	c.modal = ms
	return ms
}

func (ms *modalState) follow(live *Context) {
	live.mu.Lock()
	src := ensureModalStateLocked(live)
	live.mu.Unlock()
	ms.activeSig.Set(src.activeSig.Peek())
	ms.bgPathSig.Set(src.bgPathSig.Peek())
}

func (ms *modalState) disposeLocked(_ *Context, activeOwner *rx.Owner, activeLC lifecycleController) func() {
	if ms == nil {
		return nil
	}
	modalBgOwner, modalBgLC := ms.bgOwner, ms.bgLC
	modalOwn, modalOwnLC := ms.modalOwner, ms.modalLC
	modalLayouts, bgLayouts := ms.modalLayouts, ms.bgLayouts
	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.bgLayouts = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	ms.modalLayouts = nil
	return func() {
		if modalOwnLC != nil && modalOwnLC != activeLC {
			modalOwnLC.deactivate()
			modalOwnLC.clear()
		}
		if modalOwn != nil && modalOwn != activeOwner {
			modalOwn.Dispose()
		}
		disposeLayoutFrames(modalLayouts)
		if modalBgLC != nil && modalBgLC != activeLC && modalBgLC != modalOwnLC {
			modalBgLC.deactivate()
			modalBgLC.clear()
		}
		if modalBgOwner != nil && modalBgOwner != activeOwner && modalBgOwner != modalOwn {
			modalBgOwner.Dispose()
		}
		disposeLayoutFrames(bgLayouts)
	}
}

func (ms *modalState) leaveLocked(_ *Context, pageOwner *rx.Owner, lc lifecycleController, prevOwner *rx.Owner, prevLC lifecycleController) (cleanup, signals func()) {
	if ms == nil || !ms.activeSig.Peek() {
		return nil, nil
	}
	prevModalOwn, prevModalLC := ms.modalOwner, ms.modalLC
	prevBgOwn, prevBgLC := ms.bgOwner, ms.bgLC
	prevModalLayouts, prevBgLayouts := ms.modalLayouts, ms.bgLayouts
	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.bgLayouts = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	ms.modalLayouts = nil
	ms.bgURL = ""
	ms.bgLoc = Location{}
	ms.bgPattern = ""
	ms.pushedHist = false
	cleanup = func() {
		if prevModalLC != nil && prevModalLC != lc && prevModalLC != prevLC {
			prevModalLC.deactivate()
			prevModalLC.clear()
		}
		if prevModalOwn != nil && prevModalOwn != pageOwner && prevModalOwn != prevOwner {
			prevModalOwn.Dispose()
		}
		disposeLayoutFrames(prevModalLayouts)
		if prevBgLC != nil && prevBgLC != lc && prevBgLC != prevLC {
			prevBgLC.deactivate()
			prevBgLC.clear()
		}
		if prevBgOwn != nil && prevBgOwn != pageOwner && prevBgOwn != prevOwner {
			prevBgOwn.Dispose()
		}
		disposeLayoutFrames(prevBgLayouts)
	}
	return cleanup, ms.setClosed
}

// setClosed sets the modal signals to "no modal is open".
func (ms *modalState) setClosed() {
	ms.activeSig.Set(false)
	ms.bgPathSig.Set("")
}

func (ms *modalState) tryRestore(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, _ *historyController) (string, bool) {
	c.mu.Lock()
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
	bgLayouts := ms.bgLayouts
	modalOwner := ms.modalOwner
	modalLC := ms.modalLC
	modalLayouts := ms.modalLayouts

	ms.bgOwner = nil
	ms.bgLC = nil
	ms.bgNode = nil
	ms.bgRoute = nil
	ms.bgLayouts = nil
	ms.modalOwner = nil
	ms.modalLC = nil
	ms.modalLayouts = nil
	ms.bgURL = ""
	ms.bgLoc = Location{}
	ms.bgPattern = ""
	ms.pushedHist = false

	var outerBgOwner *rx.Owner
	var bgDOMOwner *rx.Owner
	if len(bgLayouts) > 0 {
		if bgLayouts[0].owner != nil && !bgLayouts[0].owner.Disposed() {
			bgLayouts[0].domOwner = bgLayouts[0].owner.NewChild()
			outerBgOwner = bgLayouts[0].domOwner
		}
	} else if bgOwner != nil && !bgOwner.Disposed() {
		bgDOMOwner = bgOwner.NewChild()
		if bgPattern != "" {
			if e := c.kaEntriesLocked()[bgPattern]; e != nil && e.owner == bgOwner {
				e.domOwner = bgDOMOwner
			}
		}
	}
	c.activePageOwner = bgOwner
	c.activeDOMOwner = bgDOMOwner
	c.activeLifecycle = bgLC
	c.activeNode = bgNode
	c.activeRootNode = bgNode
	c.activeLayouts = bgLayouts
	c.keepAlivePattern = bgPattern
	c.pendingHeld = nil
	c.pendingHeldPath = ""
	c.pendingHeldOwner = nil
	if bgLC != nil {
		c.revalidator = bgLC.getRevalidator()
	} else {
		c.revalidator = nil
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
	disposeLayoutFrames(modalLayouts)
	bgLoc.RawQuery = targetQuery
	bgLoc.Hash = targetHash
	c.setArrival(cfg.arrival())
	c.arrive(nil, bgLoc, ms.setClosed, bgOwner)
	if hc != nil {
		var bgPage PageFunc
		var bgLayoutsFn []LayoutFunc
		var bgLayoutIDs []uint64
		if bgRoute != nil {
			bgPage = bgRoute.page
			bgLayoutsFn = bgRoute.layouts
			bgLayoutIDs = bgRoute.layoutIDs
		}
		hc.commit(bgLoc, &MatchResult{
			Location:          bgLoc,
			Page:              bgPage,
			Layouts:           bgLayoutsFn,
			layoutIDs:         bgLayoutIDs,
			sharedLayoutDepth: 0,
			outerLayoutOwner:  outerBgOwner,
			mountOwner:        bgDOMOwner,
			Status:            200,
			Context:           c,
			pageOwner:         bgOwner,
			lifecycle:         bgLC,
			node:              bgNode,
		}, bgNode, cfg)
	}
	return bgLoc.Path, true
}

func (m *modalRouteOps) prepare(c *Context, cur Location, res *MatchResult) modalPendingCommit {
	if res.Denied || res.NotFound || c.mux == nil || c.mux.root == nil {
		return nil
	}
	c.mu.Lock()
	fromLoc := cur
	bgOwn := c.activePageOwner
	bgLC := c.activeLifecycle
	bgNode := c.activeRootNode
	if bgNode == nil {
		bgNode = c.activeNode
	}
	bgPat := c.keepAlivePattern
	if ms, ok := c.modal.(*modalState); ok && ms != nil && ms.activeSig.Peek() && ms.bgLoc.Path != "" {
		fromLoc = ms.bgLoc
		bgOwn = ms.bgOwner
		bgLC = ms.bgLC
		bgNode = ms.bgNode
		bgPat = ms.bgPattern
	}
	c.mu.Unlock()

	if !matchModalFrom(m.patterns, fromLoc.Path) {
		return nil
	}
	bgRt, _ := c.mux.root.match(fromLoc.Path)
	res.IsModal = true
	if res.Context != nil {
		res.Context.reqModalActive = true
		res.Context.reqModalBgPath = fromLoc.Path
	}
	return &modalPending{
		bgLoc:     cloneLocation(fromLoc),
		bgURL:     formatURL(fromLoc.Path, fromLoc.RawQuery, fromLoc.Hash),
		bgOwner:   bgOwn,
		bgLC:      bgLC,
		bgNode:    bgNode,
		bgPattern: bgPat,
		bgRoute:   bgRt,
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
		ec := ensureRouteExtCfg(c)
		ops, _ := ec.modalOps.(*modalRouteOps)
		if ops == nil {
			ops = &modalRouteOps{}
			ec.modalOps = ops
		}
		ops.patterns = append(ops.patterns, parsed...)
	})
}

func matchModalFrom(patterns []parsedPattern, fromPath string) bool {
	if len(patterns) == 0 || fromPath == "" {
		return false
	}
	norm := normalizePath(fromPath)
	segs := splitPathSegments(norm)
	if strings.IndexByte(norm, '%') >= 0 {
		decoded := make([]string, len(segs))
		for i, s := range segs {
			decoded[i] = unescapePathSegment(s)
		}
		segs = decoded
	}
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
	c = c.reader(t)
	if c == nil {
		return false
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
	c = c.reader(t)
	if c == nil {
		return ""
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
	ms, _ := c.modal.(*modalState)
	// Without a modalOwner the modal is being closed right now, and the caller is one
	// of its own cleanups: the signals change only after those.
	if c.disposed || ms == nil || !ms.activeSig.Peek() || ms.modalOwner == nil {
		c.mu.Unlock()
		return
	}
	bgURL := ms.bgURL
	bgPath := ms.bgLoc.Path
	pushedHist := ms.pushedHist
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
