package router

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

const maxRedirectDepth = 8

// RedirectResult describes an external redirect returned by a GuardFunc.
type RedirectResult struct {
	Target   string
	Status   int
	External bool
}

// MatchResult is the outcome of Mux.Resolve for a URL.
type MatchResult struct {
	Location          Location
	Page              PageFunc
	Layouts           []LayoutFunc
	KeepAlive         bool
	RevalidateOnQuery []string
	Redirect          *RedirectResult
	Redirected        bool
	Denied            bool
	DenyStatus        int
	DenyErr           error
	NotFound          bool
	IsModal           bool
	Status            int
	Context           *Context
	pageOwner         *rx.Owner
	lifecycle         *routeLifecycle
	node              h.Node
	errPage           func(ctx context.Context, rc *Context, err error) h.Node
	notFoundPage      PageFunc
	layoutErrors      []LayoutErrorFunc
	notFoundSlots     []func(ctx context.Context) h.Node
	notFoundOps       *notFoundSlotOps
	errorWrap         func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node
	loadingWrap       func(ctx context.Context, inner h.Node) h.Node
	appShell          LayoutFunc
}

// PageOwner returns the *rx.Owner created for this MatchResult's page render, if any.
func (r *MatchResult) PageOwner() *rx.Owner {
	if r == nil {
		return nil
	}
	return r.pageOwner
}

// SetPageOwner associates an *rx.Owner with this MatchResult's rendered page.
func (r *MatchResult) SetPageOwner(o *rx.Owner) {
	if r != nil {
		r.pageOwner = o
	}
}

const notFoundWarnCode = string(errcode.RouterNotFound)

func defaultNotFoundNode(path string) h.Node {
	if path == "" {
		path = "/"
	}
	if devhook.Enabled {
		msg := "[" + notFoundWarnCode + "] no route matched " + path + "; register mux.NotFound(...) to customize"
		devhook.TraceMarker("Router", notFoundWarnCode, "warning", msg)
		devhook.RecordCausal(devhook.CausalEvent{
			Kind:   "warning",
			Target: notFoundWarnCode,
			Detail: msg,
		})
		println(msg)
	}
	return h.Main(
		h.Data("fw-default-404", "true"),
		h.H1(h.T("404 Not Found")),
		h.P(h.T("No route matched "+path)),
	)
}

func (r *MatchResult) renderFallbackNotFound(ctx context.Context, rc *Context) h.Node {
	if r.notFoundOps != nil && r.notFoundOps.render != nil {
		return r.notFoundOps.render(r, ctx, rc)
	}
	if r.notFoundPage != nil {
		return r.notFoundPage(ctx, rc)
	}
	if r.NotFound && r.Page != nil {
		return r.Page(ctx, rc)
	}
	return defaultNotFoundNode(r.Location.Path)
}

func (r *MatchResult) isScopedNotFoundErr(err error) bool {
	if r.notFoundOps != nil && r.notFoundOps.isNotFoundErr != nil {
		return r.notFoundOps.isNotFoundErr(err)
	}
	if err == nil {
		return false
	}
	fc, ok := err.(interface{ FWCode() string })
	return ok && fc.FWCode() == notFoundWarnCode
}

func (r *MatchResult) hasLayoutErrorBoundary() bool {
	if r == nil {
		return false
	}
	for _, fn := range r.layoutErrors {
		if fn != nil {
			return true
		}
	}
	return false
}

func (r *MatchResult) renderError(ctx context.Context, rc *Context, err error) h.Node {
	for i := len(r.layoutErrors) - 1; i >= 0; i-- {
		if r.layoutErrors[i] != nil {
			node := r.layoutErrors[i](ctx, err)
			if node == nil {
				node = h.None()
			}
			if r.appShell != nil && i == len(r.Layouts)-1 {
				node = r.appShell(ctx, rc, node)
				if node == nil {
					node = h.None()
				}
			}
			for j := i; j >= 0; j-- {
				if j < len(r.Layouts) && r.Layouts[j] != nil {
					node = r.Layouts[j](ctx, rc, node)
					if node == nil {
						node = h.None()
					}
				}
			}
			return node
		}
	}
	if r.errPage != nil {
		return r.errPage(ctx, rc, err)
	}
	return h.None()
}

func renderPageSafe(ctx context.Context, rc *Context, page PageFunc) (node h.Node, err error) {
	defer func() {
		if rv := recover(); rv != nil {
			if e, ok := rv.(error); ok {
				err = e
			} else if s, ok := rv.(string); ok {
				err = errcode.New(errcode.ConcPanic, s, nil)
			} else {
				err = errcode.New(errcode.ConcPanic, "route render panic", nil)
			}
			node = nil
		}
	}()
	return page(ctx, rc), nil
}

// Render executes the matched page (including any blocking Loaded/LoadedPage
// loaders) and wraps the result in its compiled Layouts chain from innermost
// to outermost. If NotFound, Denied, or a loader/render error occurs, it renders
// NotFound (or a default 404 view), the nearest enclosing layout error boundary,
// or the global ErrorPage when configured.
func (r *MatchResult) Render(ctx context.Context) (h.Node, error) {
	if r == nil {
		return h.None(), nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rc := r.Context
	if rc != nil {
		ctx = WithContext(ctx, rc)
	}
	lc := routeLifecycleFrom(ctx)
	if lc == nil {
		po := r.pageOwner
		if po == nil {
			po, _ = rx.OwnerFromContext(ctx)
		}
		isKA := r.KeepAlive && !r.Denied && !r.NotFound
		lc = newRouteLifecycle(po, isKA)
		ctx = withRouteLifecycle(ctx, lc)
		if !isKA && po != nil {
			po.OnCleanup(func() {
				lc.deactivate()
				lc.clear()
			})
		}
	}
	r.lifecycle = lc

	if r.Denied {
		return r.renderError(ctx, rc, r.DenyErr), r.DenyErr
	}

	if r.NotFound {
		nfNode := r.renderFallbackNotFound(ctx, rc)
		r.node = nfNode
		return nfNode, nil
	}

	if r.Page == nil {
		return h.None(), nil
	}

	var node h.Node
	var panicErr error
	if r.hasLayoutErrorBoundary() || r.errorWrap != nil {
		node, panicErr = renderPageSafe(ctx, rc, r.Page)
	} else {
		node = r.Page(ctx, rc)
	}
	if panicErr != nil {
		if r.isScopedNotFoundErr(panicErr) {
			r.NotFound = true
			r.Status = 404
			nfNode := r.renderFallbackNotFound(ctx, rc)
			r.node = nfNode
			return nfNode, nil
		}
		errNode := r.renderError(ctx, rc, panicErr)
		r.node = errNode
		return errNode, panicErr
	}
	if rc != nil {
		if rc.takeNotFound() {
			r.NotFound = true
			r.Status = 404
			nfNode := r.renderFallbackNotFound(ctx, rc)
			r.node = nfNode
			return nfNode, nil
		}
		if loadErr := rc.takeLoadError(); loadErr != nil {
			if r.isScopedNotFoundErr(loadErr) {
				r.NotFound = true
				r.Status = 404
				nfNode := r.renderFallbackNotFound(ctx, rc)
				r.node = nfNode
				return nfNode, nil
			}
			errNode := r.renderError(ctx, rc, loadErr)
			r.node = errNode
			return errNode, loadErr
		}
	}
	if node == nil {
		node = h.None()
	}

	if r.loadingWrap != nil {
		node = r.loadingWrap(ctx, node)
		if node == nil {
			node = h.None()
		}
	}
	if r.errorWrap != nil {
		var errFn LayoutErrorFunc
		for i := len(r.layoutErrors) - 1; i >= 0; i-- {
			if r.layoutErrors[i] != nil {
				errFn = r.layoutErrors[i]
				break
			}
		}
		node = r.errorWrap(ctx, node, errFn)
		if node == nil {
			node = h.None()
		}
	}
	if r.appShell != nil {
		node = r.appShell(ctx, rc, node)
		if node == nil {
			node = h.None()
		}
	}

	for i := len(r.Layouts) - 1; i >= 0; i-- {
		if r.Layouts[i] != nil {
			node = r.Layouts[i](ctx, rc, node)
			if node == nil {
				node = h.None()
			}
		}
	}
	r.node = node
	return node, nil
}

// Resolve matches rawURL against m's global ServeMux-precedence table,
// runs route/layout guards (following SafeLocalRedirect up to depth 8),
// and returns a MatchResult ready for SSR or CSR rendering.
func (m *Mux) Resolve(ctx context.Context, rawURL string) (*MatchResult, error) {
	if m == nil || m.root == nil {
		return &MatchResult{
			Location: Location{Path: "/"},
			NotFound: true,
			Status:   404,
		}, nil
	}

	parentRC := From(ctx)
	resolveStart := time.Now()
	timingManaged := parentRC != nil && parentRC.target().inNavigate.Load()
	recordResolveTiming := func(resRC *Context, p string) {
		if timingManaged || resRC == nil {
			return
		}
		elapsed := float64(time.Since(resolveStart)) / float64(time.Millisecond)
		RecordNavTiming(resRC, NavTiming{
			Path:       p,
			TotalMs:    elapsed,
			Bottleneck: "instant",
		})
	}
	var rc *Context
	if parentRC == nil {
		rc = NewContext(m, Location{Path: "/"})
	}
	curURL := rawURL
	redirected := false

	for depth := 0; depth <= maxRedirectDepth; depth++ {
		path, rawQuery, hash := parseRawURL(curURL)
		route, params := m.root.match(path)

		loc := Location{
			Path:     path,
			RawQuery: rawQuery,
			Hash:     hash,
			Params:   params,
		}
		if route != nil {
			loc.Pattern = route.pattern.raw
		}

		if parentRC != nil {
			rc = parentRC.newRequestScope(loc)
		} else {
			rc.setLocation(loc)
		}

		if route == nil {
			recordResolveTiming(rc, loc.Path)
			return &MatchResult{
				Location:     loc,
				Page:         m.root.notFound,
				notFoundPage: m.root.notFound,
				NotFound:     true,
				Redirected:   redirected,
				Status:       404,
				Context:      rc,
				errPage:      m.root.errPage,
			}, nil
		}

		extra := m.root.extraFor(route)
		var nextTarget string
		var stopResult *MatchResult
		guardCtx := WithContext(ctx, rc)
		for gi, g := range route.guards {
			if g == nil {
				continue
			}
			res := g(guardCtx, rc)
			switch res.Action {
			case GuardAllow:
				continue
			case GuardRedirectLocal:
				nextTarget = res.Target
			case GuardRedirectExternal:
				stopResult = &MatchResult{
					Location: loc,
					Redirect: &RedirectResult{
						Target:   res.Target,
						Status:   res.Status,
						External: true,
					},
					Redirected: redirected,
					Status:     res.Status,
					Context:    rc,
					errPage:    m.root.errPage,
				}
			case GuardDeny:
				status := res.Status
				if status == 0 {
					status = 403
				}
				depth := len(route.layouts)
				if extra != nil && gi < len(extra.guardDepths) && extra.guardDepths[gi] < depth {
					depth = extra.guardDepths[gi]
				}
				var deniedLayouts []LayoutFunc
				var deniedLayoutErrs []LayoutErrorFunc
				if depth > 0 {
					deniedLayouts = route.layouts[:depth]
					if extra != nil && len(extra.layoutErrors) >= depth {
						deniedLayoutErrs = extra.layoutErrors[:depth]
					}
				}
				stopResult = &MatchResult{
					Location:     loc,
					Layouts:      deniedLayouts,
					layoutErrors: deniedLayoutErrs,
					Denied:       true,
					DenyStatus:   status,
					DenyErr:      res.Err,
					Redirected:   redirected,
					Status:       status,
					Context:      rc,
					errPage:      m.root.errPage,
				}
			}
			if nextTarget != "" || stopResult != nil {
				break
			}
		}

		if stopResult != nil {
			return stopResult, nil
		}
		if nextTarget != "" {
			if depth == maxRedirectDepth {
				return nil, errcode.New(errcode.RouterRedirectLoop, "", nil)
			}
			curURL = nextTarget
			redirected = true
			continue
		}

		var (
			layoutErrs    []LayoutErrorFunc
			notFoundSlots []func(ctx context.Context) h.Node
			notFoundOps   *notFoundSlotOps
			errorWrap     func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node
			loadingWrap   func(ctx context.Context, inner h.Node) h.Node
			appShell      LayoutFunc
		)
		if extra != nil {
			layoutErrs = extra.layoutErrors
			notFoundSlots = extra.notFoundSlots
			notFoundOps = extra.notFoundOps
			errorWrap = extra.errorWrap
			loadingWrap = extra.loadingWrap
			appShell = extra.appShell
		}
		recordResolveTiming(rc, loc.Path)
		return &MatchResult{
			Location:          loc,
			Page:              route.page,
			Layouts:           route.layouts,
			layoutErrors:      layoutErrs,
			notFoundSlots:     notFoundSlots,
			notFoundOps:       notFoundOps,
			errorWrap:         errorWrap,
			loadingWrap:       loadingWrap,
			appShell:          appShell,
			notFoundPage:      m.root.notFound,
			KeepAlive:         m.shouldKeepAlive(route),
			RevalidateOnQuery: route.revalidateOnQuery,
			Redirected:        redirected,
			Status:            200,
			Context:           rc,
			errPage:           m.root.errPage,
		}, nil
	}

	return nil, errcode.New(errcode.RouterRedirectLoop, "", nil)
}

// Bind attaches client-side navigation and history handling to ctx's Owner.
// When ctx's Owner is disposed, all history/scroll listeners and pending
// navigations are cleaned up deterministically.
func (m *Mux) Bind(ctx context.Context, initialURL string, onCommit func(res *MatchResult, node h.Node)) *Context {
	if ctx == nil {
		ctx = context.Background()
	}
	path, rawQuery, hash := parseRawURL(initialURL)
	rc := NewContext(m, Location{
		Path:     path,
		RawQuery: rawQuery,
		Hash:     hash,
	})
	rc.history = newHistoryController(m, rc, ctx, onCommit)
	rx.OnCleanup(ctx, func() {
		rc.dispose()
	})
	return rc
}

func (c *Context) dispose() {
	c.mu.Lock()
	c.disposed = true
	cancel := c.navCancel
	c.navCancel = nil
	c.navID++
	activeOwner := c.activePageOwner
	activeLC := c.activeLifecycle
	c.activePageOwner = nil
	c.activeLifecycle = nil
	c.activeNode = nil
	var modalBgOwner, modalOwn *rx.Owner
	var modalBgLC, modalOwnLC *routeLifecycle
	if c.modal != nil && c.modal.takeAll != nil {
		modalBgOwner, modalBgLC, modalOwn, modalOwnLC = c.modal.takeAll(c)
	}
	c.keepAlivePattern = ""
	cache := c.keepAliveCache
	c.keepAliveCache = nil
	kaCache := c.mux.keepAliveCache()
	hc := c.history
	c.history = nil
	c.mu.Unlock()

	if kaCache != nil {
		kaCache.clearCtx(c)
	}

	if cancel != nil {
		cancel()
	}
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
	if activeLC != nil {
		activeLC.deactivate()
		activeLC.clear()
	}
	for _, entry := range cache {
		if entry == nil {
			continue
		}
		if entry.lc != nil && entry.lc != activeLC {
			entry.lc.deactivate()
			entry.lc.clear()
		}
		if entry.owner != nil && entry.owner != activeOwner {
			entry.owner.Dispose()
		}
	}
	if activeOwner != nil {
		activeOwner.Dispose()
	}
	if hc != nil {
		hc.dispose()
	}
}

func (c *Context) navigateWithConfig(to string, cfg navConfig) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.disposed {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	targetPath, targetQuery, targetHash := parseRawURL(to)
	cur := c.locSig.Peek()

	targetLoc := Location{
		Path:     targetPath,
		RawQuery: targetQuery,
		Hash:     targetHash,
	}
	if !c.allowLeave(targetLoc) {
		if cfg.fromHistory {
			c.mu.Lock()
			hc := c.history
			c.mu.Unlock()
			if hc != nil {
				hc.revertTo(cur)
			}
		}
		return
	}

	navStart := time.Now()
	if devhook.Enabled {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("Router", "router.Navigate", "tertiary", startMs, targetPath)
		}()
	}

	// Query-only change on the same path: preserve mounted DOM/inputs and
	// revalidate Loaded data in place if any RevalidateOnQuery key changed.
	if targetPath == cur.Path && c.mux != nil {
		route, _ := c.mux.root.match(targetPath)
		if route != nil && route.pattern.raw == cur.Pattern {
			c.mu.Lock()
			if c.disposed {
				c.mu.Unlock()
				return
			}
			prevCancel := c.navCancel
			c.navCancel = nil
			c.navID++
			hc := c.history
			baseCtx := context.Background()
			if hc != nil && hc.ctx != nil {
				baseCtx = hc.ctx
			}
			c.mu.Unlock()
			if prevCancel != nil {
				prevCancel()
			}
			c.navigatingSig.Set(false)

			changedKeys := diffQueryKeys(cur.RawQuery, targetQuery)
			shouldReval := hasAnyKey(changedKeys, route.revalidateOnQuery)

			nextLoc := cloneLocation(cur)
			nextLoc.RawQuery = targetQuery
			nextLoc.Hash = targetHash

			c.setLocation(nextLoc)
			if hc != nil {
				hc.recordQueryOnly(nextLoc, cfg)
			}
			if shouldReval {
				c.mu.Lock()
				reval := c.revalidator
				c.mu.Unlock()
				if reval != nil {
					_ = reval(WithContext(baseCtx, c))
				}
			}
			dataMs := c.takeDataLoadMs()
			totalMs := float64(time.Since(navStart)) / float64(time.Millisecond)
			RecordNavTiming(c, NavTiming{
				Path:       targetPath,
				TotalMs:    totalMs,
				DataLoadMs: dataMs,
			})
			return
		}
	}

	if c.mux == nil {
		c.setLocation(targetLoc)
		c.mu.Lock()
		hc := c.history
		c.mu.Unlock()
		if hc != nil {
			hc.commit(targetLoc, nil, h.None(), cfg)
		}
		return
	}

	c.mu.Lock()
	if c.disposed {
		c.mu.Unlock()
		return
	}
	prevCancel := c.navCancel
	c.navID++
	myID := c.navID
	hc := c.history
	activeKeepAlivePattern := c.keepAlivePattern
	baseCtx := context.Background()
	if hc != nil && hc.ctx != nil {
		baseCtx = hc.ctx
	}
	navCtx, cancel := context.WithCancel(baseCtx)
	c.navCancel = cancel
	c.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	defer cancel()

	// Check if navigating back to the preserved background route of an active modal.
	c.mu.Lock()
	var tryRestoreFn func(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, hc *historyController) (string, bool)
	if c.modal != nil {
		tryRestoreFn = c.modal.tryRestore
	}
	c.mu.Unlock()
	if tryRestoreFn != nil {
		if restoredPath, ok := tryRestoreFn(c, targetPath, targetQuery, targetHash, cfg, hc); ok {
			RecordNavTiming(c, NavTiming{
				Path:        restoredPath,
				TotalMs:     float64(time.Since(navStart)) / float64(time.Millisecond),
				PrefetchHit: true,
				Bottleneck:  "instant",
			})
			return
		}
	}

	// Check KeepAlive cache (same-pattern param change or returning to a cached route) before full remount.
	kaCache := c.mux.keepAliveCache()
	route, params := c.mux.root.match(targetPath)
	var cachedEntry *keepAliveEntry
	if route != nil && c.mux.shouldKeepAlive(route) && route.pattern.raw != "" {
		c.mu.Lock()
		if e := c.keepAliveCache[route.pattern.raw]; e != nil && e.owner != nil && !e.owner.Disposed() {
			cachedEntry = e
		}
		c.mu.Unlock()
	}
	if cachedEntry != nil {
		nextLoc := Location{
			Path:     targetPath,
			RawQuery: targetQuery,
			Hash:     targetHash,
			Pattern:  route.pattern.raw,
			Params:   params,
		}
		keepAliveAllowed := true
		if len(route.guards) > 0 {
			guardRC := c.newRequestScope(nextLoc)
			guardCtx := WithContext(navCtx, guardRC)
			for _, g := range route.guards {
				if g == nil {
					continue
				}
				if g(guardCtx, guardRC).Action != GuardAllow {
					keepAliveAllowed = false
					break
				}
			}
		}
		if !keepAliveAllowed {
			var evictNow bool
			c.mu.Lock()
			if curCached := c.keepAliveCache[route.pattern.raw]; curCached == cachedEntry {
				delete(c.keepAliveCache, route.pattern.raw)
			}
			evictNow = c.activePageOwner != cachedEntry.owner
			c.mu.Unlock()
			if kaCache != nil {
				kaCache.remove(c, route.pattern.raw)
			}
			if evictNow {
				if cachedEntry.lc != nil {
					cachedEntry.lc.deactivate()
					cachedEntry.lc.clear()
				}
				cachedEntry.owner.Dispose()
			}
		} else {
			c.mu.Lock()
			stale := c.disposed || c.navID != myID || navCtx.Err() != nil
			if stale {
				c.mu.Unlock()
				return
			}
			prevOwner := c.activePageOwner
			prevLC := c.activeLifecycle
			prevPattern := c.keepAlivePattern
			isSamePattern := (prevLC == cachedEntry.lc) || (activeKeepAlivePattern == route.pattern.raw && prevOwner == cachedEntry.owner)
			var prevKeepAlive bool
			if !isSamePattern && prevLC != nil && prevLC.isKeepAlive() && prevPattern != "" && prevOwner != nil && !prevOwner.Disposed() {
				if e := c.keepAliveCache[prevPattern]; e != nil && e.owner == prevOwner {
					prevKeepAlive = true
				}
			}
			c.activePageOwner = cachedEntry.owner
			c.activeLifecycle = cachedEntry.lc
			c.activeNode = cachedEntry.node
			c.keepAlivePattern = cachedEntry.pattern
			reval := c.revalidator
			if cachedEntry.lc != nil && !isSamePattern {
				reval = cachedEntry.lc.getRevalidator()
				c.revalidator = reval
			}
			var evictedEntries []*keepAliveEntry
			if kaCache != nil {
				if !isSamePattern {
					kaCache.remove(c, cachedEntry.pattern)
					if prevKeepAlive && prevPattern != cachedEntry.pattern {
						for _, ep := range kaCache.pushInactive(c, prevPattern) {
							if ee := c.keepAliveCache[ep]; ee != nil && ee.owner != cachedEntry.owner && ee.owner != prevOwner {
								evictedEntries = append(evictedEntries, ee)
								delete(c.keepAliveCache, ep)
							}
						}
					}
				}
			}
			hc = c.history
			c.mu.Unlock()

			c.navigatingSig.Set(false)
			if !isSamePattern {
				if prevLC != nil && prevLC != cachedEntry.lc {
					prevLC.deactivate()
					if !prevKeepAlive {
						prevLC.clear()
					}
				}
				if !prevKeepAlive && prevOwner != nil && prevOwner != cachedEntry.owner {
					prevOwner.Dispose()
				}
			}
			for _, ee := range evictedEntries {
				if ee.lc != nil {
					ee.lc.deactivate()
					ee.lc.clear()
				}
				if ee.owner != nil {
					ee.owner.Dispose()
				}
			}
			c.setLocation(nextLoc)
			if hc != nil {
				var commitNode h.Node
				if !isSamePattern {
					commitNode = cachedEntry.node
				}
				hc.commit(nextLoc, &MatchResult{
					Location:  nextLoc,
					Page:      route.page,
					Layouts:   route.layouts,
					KeepAlive: true,
					Status:    200,
					Context:   c,
					pageOwner: cachedEntry.owner,
					lifecycle: cachedEntry.lc,
				}, commitNode, cfg)
			}
			if !isSamePattern && cachedEntry.lc != nil {
				cachedEntry.lc.activate()
			}
			if reval != nil {
				_ = reval(WithContext(navCtx, c))
			}
			c.mu.Lock()
			if c.navID == myID {
				c.navCancel = nil
			}
			c.mu.Unlock()
			totalMs := float64(time.Since(navStart)) / float64(time.Millisecond)
			RecordNavTiming(c, NavTiming{
				Path:        targetPath,
				TotalMs:     totalMs,
				PrefetchHit: true,
				Bottleneck:  "instant",
			})
			return
		}
	}

	c.navigatingSig.Set(true)
	c.inNavigate.Store(true)
	res, err := c.mux.Resolve(WithContext(navCtx, c), to)
	c.inNavigate.Store(false)

	c.mu.Lock()
	stale := c.disposed || c.navID != myID || navCtx.Err() != nil
	hc = c.history
	c.mu.Unlock()
	if stale {
		return
	}

	if err != nil {
		c.navigatingSig.Set(false)
		return
	}
	if res.Redirect != nil && res.Redirect.External {
		c.navigatingSig.Set(false)
		if hc != nil {
			hc.replaceExternal(res.Redirect.Target)
		}
		return
	}
	if res.Redirected {
		cfg.replace = true
	}

	// Determine if this in-app navigation opens the target route as a modal overlay.
	var pendingModal *modalPending
	if !res.Denied && !res.NotFound && c.mux != nil && c.mux.root != nil {
		targetRoute, _ := c.mux.root.match(res.Location.Path)
		if targetExtra := c.mux.root.extraFor(targetRoute); targetExtra != nil && targetExtra.modalOps != nil && targetExtra.modalOps.prepare != nil {
			pendingModal = targetExtra.modalOps.prepare(c, cur, res)
		}
	}

	baseOwner, _ := rx.OwnerFromContext(baseCtx)
	pageOwner := baseOwner.NewChild()
	isKeepAlive := res.KeepAlive && !res.Denied && !res.NotFound && pendingModal == nil
	lc := newRouteLifecycle(pageOwner, isKeepAlive)
	pageCtx := withRouteLifecycle(rx.WithOwner(baseCtx, pageOwner), lc)

	renderStart := time.Now()
	stopAbort := context.AfterFunc(navCtx, pageOwner.Dispose)
	node, renderErr := res.Render(pageCtx)
	stopAbort()
	renderElapsed := time.Since(renderStart)

	var dataMs float64
	var prefetchHit bool
	if res.Context != nil {
		dataMs = res.Context.takeDataLoadMs()
		prefetchHit = res.Context.takePrefetchHit()
	}
	renderMs := float64(renderElapsed)/float64(time.Millisecond) - dataMs
	if renderMs < 0 {
		renderMs = 0
	}

	if pendingModal != nil {
		node = pendingModal.wrap(res.Location.Path, pendingModal.bgNode, node)
		res.node = node
	}

	c.mu.Lock()
	stale = c.disposed || c.navID != myID || navCtx.Err() != nil
	if !stale && c.navID == myID {
		c.navCancel = nil
	}
	c.mu.Unlock()
	if stale {
		lc.clear()
		pageOwner.Dispose()
		return
	}
	// LIFO: registered after res.Render so OnDeactivate runs before page-level
	// OnCleanup hooks if the root owner disposes before rc.dispose().
	pageOwner.OnCleanup(func() {
		lc.deactivate()
		lc.clear()
	})
	res.SetPageOwner(pageOwner)
	res.lifecycle = lc
	c.navigatingSig.Set(false)

	commitFn := func() {
		c.mu.Lock()
		stillValid := !c.disposed && c.navID == myID && !pageOwner.Disposed()
		var (
			prevOwner      *rx.Owner
			prevLC         *routeLifecycle
			prevModalOwn   *rx.Owner
			prevModalLC    *routeLifecycle
			prevBgOwn      *rx.Owner
			prevBgLC       *routeLifecycle
			prevKeepAlive  bool
			evictedEntries []*keepAliveEntry
			commitHC       *historyController
			modalActiveSig *rx.Signal[bool]
			modalBgPathSig *rx.Signal[string]
		)
		if stillValid {
			prevOwner = c.activePageOwner
			prevLC = c.activeLifecycle
			prevPattern := c.keepAlivePattern
			if pendingModal != nil {
				prevModalOwn, prevModalLC, modalActiveSig, modalBgPathSig = pendingModal.commitOpen(c, pageOwner, lc, node, !cfg.replace && !cfg.fromHistory)
			} else {
				if c.modal != nil && c.modal.takeLeave != nil {
					prevModalOwn, prevModalLC, prevBgOwn, prevBgLC, modalActiveSig, modalBgPathSig = c.modal.takeLeave(c)
				}
				if prevLC != nil && prevLC.isKeepAlive() && prevPattern != "" && prevOwner != nil && !prevOwner.Disposed() {
					if e := c.keepAliveCache[prevPattern]; e != nil && e.owner == prevOwner {
						prevKeepAlive = true
					}
				}
				c.activePageOwner = pageOwner
				c.activeLifecycle = lc
				c.activeNode = node
				c.revalidator = lc.getRevalidator()
				if res.KeepAlive && !res.Denied && !res.NotFound && renderErr == nil && res.Location.Pattern != "" {
					lc.setKeepAlive(true)
					c.keepAlivePattern = res.Location.Pattern
					if c.keepAliveCache == nil {
						c.keepAliveCache = make(map[string]*keepAliveEntry)
					}
					c.keepAliveCache[res.Location.Pattern] = &keepAliveEntry{
						pattern: res.Location.Pattern,
						owner:   pageOwner,
						node:    node,
						lc:      lc,
					}
					if kaCache != nil {
						kaCache.remove(c, res.Location.Pattern)
					}
				} else {
					lc.setKeepAlive(false)
					c.keepAlivePattern = ""
				}
				if kaCache != nil && prevKeepAlive && prevPattern != c.keepAlivePattern {
					for _, ep := range kaCache.pushInactive(c, prevPattern) {
						if ee := c.keepAliveCache[ep]; ee != nil && ee.owner != pageOwner && ee.owner != prevOwner {
							evictedEntries = append(evictedEntries, ee)
							delete(c.keepAliveCache, ep)
						}
					}
				}
			}
			commitHC = c.history
		}
		c.mu.Unlock()
		if !stillValid {
			lc.clear()
			pageOwner.Dispose()
			return
		}
		if res.Context != nil && res.Context != c {
			res.Context.markCommitted()
			res.Context = c
		}
		if pendingModal != nil {
			// Dispose only a replaced previous modal, NEVER the preserved background route!
			if prevModalLC != nil && prevModalLC != lc && prevModalLC != pendingModal.bgLC {
				prevModalLC.deactivate()
				prevModalLC.clear()
			}
			if prevModalOwn != nil && prevModalOwn != pageOwner && prevModalOwn != pendingModal.bgOwner {
				prevModalOwn.Dispose()
			}
			if modalActiveSig != nil {
				modalActiveSig.Set(true)
			}
			if modalBgPathSig != nil {
				modalBgPathSig.Set(pendingModal.bgLoc.Path)
			}
		} else {
			if modalActiveSig != nil {
				modalActiveSig.Set(false)
			}
			if modalBgPathSig != nil {
				modalBgPathSig.Set("")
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
			if prevLC != nil && prevLC != lc {
				prevLC.deactivate()
				if !prevKeepAlive {
					prevLC.clear()
				}
			}
			if prevOwner != nil && prevOwner != pageOwner && !prevKeepAlive {
				prevOwner.Dispose()
			}
		}
		for _, ee := range evictedEntries {
			if ee.lc != nil {
				ee.lc.deactivate()
				ee.lc.clear()
			}
			if ee.owner != nil {
				ee.owner.Dispose()
			}
		}
		c.setLocation(res.Location)
		if commitHC != nil {
			commitHC.commit(res.Location, res, node, cfg)
		}
		lc.activate()
		totalMs := float64(time.Since(navStart)) / float64(time.Millisecond)
		RecordNavTiming(c, NavTiming{
			Path:        res.Location.Path,
			TotalMs:     totalMs,
			DataLoadMs:  dataMs,
			RenderMs:    renderMs,
			PrefetchHit: prefetchHit,
		})
	}

	if c.mux.ViewTransition() {
		graphics.StartViewTransition(pageCtx, commitFn)
	} else {
		commitFn()
	}
}

func diffQueryKeys(oldRaw, newRaw string) map[string]struct{} {
	if oldRaw == newRaw {
		return nil
	}
	oldQ := parseQuery(oldRaw)
	newQ := parseQuery(newRaw)
	diff := make(map[string]struct{})
	for k, ov := range oldQ {
		if nv, ok := newQ[k]; !ok || !stringsEqual(ov, nv) {
			diff[k] = struct{}{}
		}
	}
	for k := range newQ {
		if _, ok := oldQ[k]; !ok {
			diff[k] = struct{}{}
		}
	}
	return diff
}

func hasAnyKey(changed map[string]struct{}, watch []string) bool {
	if len(changed) == 0 || len(watch) == 0 {
		return false
	}
	for _, k := range watch {
		if _, ok := changed[k]; ok {
			return true
		}
	}
	return false
}
