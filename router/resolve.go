package router

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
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
	extra             *routeExtra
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
	if r.extra != nil && r.extra.notFoundOps != nil && r.extra.notFoundOps.render != nil {
		return r.extra.notFoundOps.render(r, ctx, rc)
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
	if r.extra != nil && r.extra.notFoundOps != nil && r.extra.notFoundOps.isNotFoundErr != nil {
		return r.extra.notFoundOps.isNotFoundErr(err)
	}
	if err == nil {
		return false
	}
	fc, ok := err.(interface{ FWCode() string })
	return ok && fc.FWCode() == notFoundWarnCode
}

func (r *MatchResult) handleRenderErr(ctx context.Context, rc *Context, err error) (h.Node, error) {
	if r.isScopedNotFoundErr(err) {
		r.NotFound = true
		r.Status = 404
		nfNode := r.renderFallbackNotFound(ctx, rc)
		r.node = nfNode
		return nfNode, nil
	}
	errNode := r.renderError(ctx, rc, err)
	r.node = errNode
	return errNode, err
}

func (r *MatchResult) renderError(ctx context.Context, rc *Context, err error) h.Node {
	var appShell LayoutFunc
	if r.extra != nil {
		appShell = r.extra.appShell
	}
	for i := len(r.layoutErrors) - 1; i >= 0; i-- {
		if r.layoutErrors[i] != nil {
			node := r.layoutErrors[i](ctx, err)
			if node == nil {
				node = h.None()
			}
			if appShell != nil && i == len(r.Layouts)-1 {
				node = appShell(ctx, rc, node)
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
	if r.extra != nil && r.extra.safeRender != nil {
		node, panicErr = r.extra.safeRender(ctx, rc, r.Page)
	} else {
		node = r.Page(ctx, rc)
	}
	if panicErr != nil {
		return r.handleRenderErr(ctx, rc, panicErr)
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
			return r.handleRenderErr(ctx, rc, loadErr)
		}
	}
	if node == nil {
		node = h.None()
	}

	if r.extra != nil && r.extra.wrapRender != nil {
		node = r.extra.wrapRender(ctx, rc, node)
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
			if !timingManaged {
				rc.recordRawNav(loc.Path, int64(time.Since(resolveStart)), 0, 0, false, true)
			}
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

		var layoutErrs []LayoutErrorFunc
		if extra != nil {
			layoutErrs = extra.layoutErrors
		}
		if !timingManaged {
			rc.recordRawNav(loc.Path, int64(time.Since(resolveStart)), 0, 0, false, true)
		}
		var keepAlive bool
		if kaOps := m.root.keepAliveOps; kaOps != nil {
			keepAlive = kaOps.shouldKeepAlive(m, route)
		}
		return &MatchResult{
			Location:          loc,
			Page:              route.page,
			Layouts:           route.layouts,
			layoutErrors:      layoutErrs,
			extra:             extra,
			notFoundPage:      m.root.notFound,
			KeepAlive:         keepAlive,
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
	var modalCleanup func()
	if c.modal != nil && c.modal.disposeLocked != nil {
		modalCleanup = c.modal.disposeLocked(c, activeOwner, activeLC)
	}
	var kaCleanup func()
	if c.mux != nil && c.mux.root != nil && c.mux.root.keepAliveOps != nil {
		kaCleanup = c.mux.root.keepAliveOps.disposeLocked(c, activeOwner, activeLC)
	}
	hc := c.history
	c.history = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if modalCleanup != nil {
		modalCleanup()
	}
	if activeLC != nil {
		activeLC.deactivate()
		activeLC.clear()
	}
	if kaCleanup != nil {
		kaCleanup()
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
	checkLeave := c.checkLeave
	c.mu.Unlock()

	targetPath, targetQuery, targetHash := parseRawURL(to)
	cur := c.locSig.Peek()

	targetLoc := Location{
		Path:     targetPath,
		RawQuery: targetQuery,
		Hash:     targetHash,
	}
	if checkLeave != nil && !checkLeave(c, targetLoc) {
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

			var shouldReval bool
			if check := c.mux.root.queryRevalCheck; check != nil && len(route.revalidateOnQuery) > 0 {
				shouldReval = check(cur.RawQuery, targetQuery, route.revalidateOnQuery)
			}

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
			dataNs := c.dataLoadNanos.Swap(0)
			c.recordRawNav(targetPath, int64(time.Since(navStart)), dataNs, 0, false, false)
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
	var tryRestoreFn func(c *Context, targetPath, targetQuery, targetHash string, cfg navConfig, hc *historyController) (string, bool)
	if c.modal != nil {
		tryRestoreFn = c.modal.tryRestore
	}
	c.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	defer cancel()

	// Check if navigating back to the preserved background route of an active modal.
	if tryRestoreFn != nil {
		if restoredPath, ok := tryRestoreFn(c, targetPath, targetQuery, targetHash, cfg, hc); ok {
			c.recordRawNav(restoredPath, int64(time.Since(navStart)), 0, 0, true, true)
			return
		}
	}

	// Check KeepAlive cache (same-pattern param change or returning to a cached route) before full remount.
	var kaOps *keepAliveRuntimeOps
	if c.mux.root != nil {
		kaOps = c.mux.root.keepAliveOps
	}
	if kaOps != nil && kaOps.tryReuse(c, targetPath, targetQuery, targetHash, cfg, myID, activeKeepAlivePattern, navCtx, navStart) {
		return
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
	if !res.Denied && !res.NotFound && res.extra != nil && res.extra.modalOps != nil && res.extra.modalOps.prepare != nil {
		pendingModal = res.extra.modalOps.prepare(c, cur, res)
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

	var dataNs int64
	var prefetchHit bool
	if res.Context != nil {
		dataNs = res.Context.dataLoadNanos.Swap(0)
		prefetchHit = res.Context.prefetchHit.Swap(false)
	}
	renderNs := int64(renderElapsed) - dataNs
	if renderNs < 0 {
		renderNs = 0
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
			prevOwner       *rx.Owner
			prevLC          *routeLifecycle
			prevKeepAlive   bool
			commitHC        *historyController
			modalPostCommit func()
			kaEvictCleanup  func()
		)
		if stillValid {
			prevOwner = c.activePageOwner
			prevLC = c.activeLifecycle
			if pendingModal != nil {
				modalPostCommit = pendingModal.commitOpenLocked(c, pageOwner, lc, node, !cfg.replace && !cfg.fromHistory)
			} else {
				if c.modal != nil && c.modal.leaveLocked != nil {
					modalPostCommit = c.modal.leaveLocked(c, pageOwner, lc, prevOwner, prevLC)
				}
				c.activePageOwner = pageOwner
				c.activeLifecycle = lc
				c.activeNode = node
				c.revalidator = lc.getRevalidator()
				if kaOps != nil {
					prevKeepAlive, kaEvictCleanup = kaOps.commitNavLocked(c, res, pageOwner, lc, node, renderErr, prevOwner, prevLC)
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
		if modalPostCommit != nil {
			modalPostCommit()
		}
		if pendingModal == nil {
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
		if kaEvictCleanup != nil {
			kaEvictCleanup()
		}
		c.setLocation(res.Location)
		if commitHC != nil {
			commitHC.commit(res.Location, res, node, cfg)
		}
		lc.activate()
		c.recordRawNav(res.Location.Path, int64(time.Since(navStart)), dataNs, renderNs, prefetchHit, false)
	}

	if vt := c.mux.root.cfg.startViewTransition; vt != nil {
		vt(pageCtx, commitFn)
	} else {
		commitFn()
	}
}

func shouldRevalidateQuery(oldRaw, newRaw string, watch []string) bool {
	return hasAnyKey(diffQueryKeys(oldRaw, newRaw), watch)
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
