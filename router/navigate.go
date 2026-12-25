package router

import (
	"context"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var closedNavDone = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// navPageContext wraps a page's owner-backed context during res.Render so a
// superseding navigation cancels Err/Done immediately without keeping a
// context.WithCancel propagateCancel goroutine alive after commit.
type navPageContext struct {
	base      context.Context
	mu        sync.Mutex
	aborted   bool
	committed bool
	done      chan struct{}
}

func newNavPageContext(base context.Context) *navPageContext {
	return &navPageContext{base: base}
}

func (p *navPageContext) abort() {
	p.mu.Lock()
	if !p.aborted {
		p.aborted = true
		if p.done != nil {
			close(p.done)
		}
	}
	p.mu.Unlock()
}

func (p *navPageContext) finish(owner *rx.Owner) {
	p.mu.Lock()
	if p.aborted {
		p.mu.Unlock()
		return
	}
	ch := p.done
	p.committed = true
	p.mu.Unlock()
	if ch != nil && owner != nil {
		owner.OnCleanup(p.abort)
	}
}

func (p *navPageContext) Deadline() (time.Time, bool) { return p.base.Deadline() }

func (p *navPageContext) Done() <-chan struct{} {
	p.mu.Lock()
	if p.aborted {
		p.mu.Unlock()
		return closedNavDone
	}
	if p.committed {
		p.mu.Unlock()
		return p.base.Done()
	}
	if p.done == nil {
		p.done = make(chan struct{})
	}
	ch := p.done
	p.mu.Unlock()
	return ch
}

func (p *navPageContext) Err() error {
	p.mu.Lock()
	aborted := p.aborted
	p.mu.Unlock()
	if aborted {
		return context.Canceled
	}
	return p.base.Err()
}

func (p *navPageContext) Value(key any) any { return p.base.Value(key) }

func (c *Context) dispose() {
	c.mu.Lock()
	c.disposed = true
	cancel := c.navCancel
	c.navCancel = nil
	c.navID++
	activeOwner := c.activePageOwner
	activeLC := c.activeLifecycle
	oldLayouts := c.activeLayouts
	c.activePageOwner = nil
	c.activeDOMOwner = nil
	c.activeLifecycle = nil
	c.activeNode = nil
	c.activeRootNode = nil
	c.activeLayouts = nil
	c.pendingHeld = nil
	c.pendingHeldPath = ""
	c.pendingHeldOwner = nil
	var modalCleanup func()
	if c.modal != nil {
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
	disposeLayoutFrames(oldLayouts)
	if hc != nil {
		hc.dispose()
	}
}

// navigateWithConfig navigates to the in-app address to, which must have a path.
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
				baseCtx = jsutil.WithoutEventDispatch(hc.ctx)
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
			c.recordRawNav(targetPath, int64(time.Now().Sub(navStart)), dataNs, 0, false, false)
			return
		}
	}

	if c.mux == nil {
		c.setArrival(cfg.arrival())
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
		baseCtx = jsutil.WithoutEventDispatch(hc.ctx)
	}
	navCtx, cancel := context.WithCancel(baseCtx)
	var navPage *navPageContext
	var navPageMu sync.Mutex
	c.navCancel = func() {
		navPageMu.Lock()
		p := navPage
		navPageMu.Unlock()
		if p != nil {
			p.abort()
		}
		cancel()
	}
	modalCtrl := c.modal
	c.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	defer cancel()

	// Check if navigating back to the preserved background route of an active modal.
	if modalCtrl != nil {
		if restoredPath, ok := modalCtrl.tryRestore(c, targetPath, targetQuery, targetHash, cfg, hc); ok {
			c.recordRawNav(restoredPath, int64(time.Now().Sub(navStart)), 0, 0, true, true)
			return
		}
	}

	// Check KeepAlive cache (same-pattern param change or returning to a cached route) before full remount.
	var kaOps keepAliveHandler
	if c.mux.root != nil {
		kaOps = c.mux.root.keepAliveOps
	}
	if kaOps != nil && kaOps.tryReuse(c, targetPath, targetQuery, targetHash, cfg, myID, activeKeepAlivePattern, navCtx, navStart) {
		return
	}

	c.navigatingSig.Set(true)
	c.inNavigate.Store(true)
	resolveCtx := context.WithValue(WithContext(navCtx, c), arrivalKey{}, cfg.arrival())
	res, err := c.mux.Resolve(resolveCtx, to)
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
		reportNavigationError(baseCtx, err)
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
	var pendingModal modalPendingCommit
	if !res.Denied && !res.NotFound && res.ext != nil {
		pendingModal = res.ext.prepareModal(c, cur, res)
	}

	baseOwner, _ := rx.OwnerFromContext(baseCtx)
	var sharedLayouts int
	if !res.Denied && !res.NotFound && pendingModal == nil {
		c.mu.Lock()
		sharedLayouts = c.sharedLayoutPrefixLocked(res.layoutIDs)
		c.mu.Unlock()
	}
	res.sharedLayoutDepth = sharedLayouts
	// Create pageOwner under baseOwner (never under a layout being reused) so
	// that if rendering falls back (panic, loader error, or TriggerNotFound) and
	// disposes active layouts, the fallback pageOwner remains alive to commit
	// the error/not-found view and history entry.
	pageOwner := baseOwner.NewChild()
	res.SetPageOwner(pageOwner)
	res.inNavigate = true
	// Wrap pageCtx in navPageContext so superseding navigations close
	// pageCtx.Err/Done immediately while defer cancel() still tears down
	// navCtx on return without leaking a propagateCancel goroutine.
	pageCtx := newNavPageContext(rx.WithOwner(baseCtx, pageOwner))
	navPageMu.Lock()
	navPage = pageCtx
	navPageMu.Unlock()

	renderStart := time.Now()
	stopAbort := context.AfterFunc(navCtx, func() {
		pageCtx.abort()
		pageOwner.Dispose()
	})
	node, renderErr := res.Render(pageCtx)
	if renderErr != nil && !res.Denied {
		reportNavigationError(baseCtx, renderErr)
	}
	stopAbort()
	renderElapsed := time.Now().Sub(renderStart)
	lc := res.lifecycle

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
		node = pendingModal.wrapNode(res.Location.Path, node)
		res.node = node
	}

	c.mu.Lock()
	stale = c.disposed || c.navID != myID || navCtx.Err() != nil
	if !stale && c.navID == myID {
		c.navCancel = nil
	}
	c.mu.Unlock()
	if stale {
		pageCtx.abort()
		disposeLayoutFrames(res.newLayoutFrames)
		if lc != nil {
			lc.clear()
		}
		pageOwner.Dispose()
		return
	}
	// LIFO: registered after res.Render so OnDeactivate runs before page-level
	// OnCleanup hooks if the root owner disposes before rc.dispose().
	pageCtx.finish(pageOwner)
	if lc != nil {
		pageOwner.OnCleanup(func() {
			lc.deactivate()
			lc.clear()
		})
	}
	c.navigatingSig.Set(false)

	commitFn := func() {
		activeLC := lc
		c.mu.Lock()
		stillValid := !c.disposed && c.navID == myID && !pageOwner.Disposed()
		var (
			prevOwner        *rx.Owner
			prevDOMOwner     *rx.Owner
			prevLC           lifecycleController
			prevKeepAlive    bool
			commitHC         *historyController
			modalCleanup     func()
			modalSignals     func()
			kaEvictCleanup   func()
			divergingLayouts []layoutFrame
		)
		if stillValid {
			prevOwner = c.activePageOwner
			prevLC = c.activeLifecycle
			if pendingModal != nil {
				modalCleanup, modalSignals = pendingModal.commitOpenLocked(c, pageOwner, activeLC, node, res.newLayoutFrames, !cfg.replace && !cfg.fromHistory)
			} else {
				if c.modal != nil {
					modalCleanup, modalSignals = c.modal.leaveLocked(c, pageOwner, activeLC, prevOwner, prevLC)
				}
				prevDOMOwner = c.activeDOMOwner
				c.activePageOwner = pageOwner
				c.activeLifecycle = activeLC
				c.activeNode = node
				if res.sharedLayoutDepth == 0 {
					c.activeRootNode = node
				}
				divergingLayouts = res.preparePersistentLayoutCommitLocked(c)
				if c.persistLayouts && res.sharedLayoutDepth == 0 && len(res.newLayoutFrames) == 0 && pageOwner != nil {
					res.mountOwner = pageOwner.NewChild()
					c.activeDOMOwner = res.mountOwner
				} else {
					c.activeDOMOwner = nil
				}
				if activeLC != nil {
					c.revalidator = activeLC.getRevalidator()
				} else {
					c.revalidator = nil
				}
				if kaOps != nil {
					prevKeepAlive, kaEvictCleanup = kaOps.commitNavLocked(c, res, pageOwner, activeLC, node, renderErr, prevOwner, prevLC, len(divergingLayouts) > 0)
					activeLC = res.lifecycle
				}
			}
			commitHC = c.history
		}
		c.mu.Unlock()
		if !stillValid {
			disposeLayoutFrames(res.newLayoutFrames)
			if activeLC != nil {
				activeLC.clear()
			}
			pageOwner.Dispose()
			return
		}
		c.setArrival(cfg.arrival())
		scope := res.Context
		if scope != nil {
			res.Context = c
		}
		if modalCleanup != nil {
			modalCleanup()
		}
		if pendingModal == nil {
			if prevDOMOwner != nil && prevDOMOwner != res.mountOwner {
				prevDOMOwner.Dispose()
			}
			if prevLC != nil && prevLC != activeLC {
				prevLC.deactivate()
				if !prevKeepAlive {
					prevLC.clear()
				}
			}
			if prevOwner != nil && prevOwner != pageOwner && !prevKeepAlive {
				prevOwner.Dispose()
			}
			disposeLayoutFrames(divergingLayouts)
		}
		if kaEvictCleanup != nil {
			kaEvictCleanup()
		}
		heldOwner := c.arrive(scope, res.Location, modalSignals, pageOwner)
		if c.supersededAfterCommit(myID, res.Location.Path, pageOwner) {
			return
		}
		if commitHC != nil {
			commitHC.commit(res.Location, res, node, cfg)
		}
		if c.supersededAfterCommit(myID, res.Location.Path, pageOwner) {
			return
		}
		if activeLC != nil {
			activeLC.activate()
		}
		c.recordRawNav(res.Location.Path, int64(time.Now().Sub(navStart)), dataNs, renderNs, prefetchHit, false)
		if !c.supersededAfterCommit(myID, res.Location.Path, pageOwner) {
			c.releaseNavigations(pageOwner, heldOwner)
		}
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

// reportNavigationError sends a failed client navigation to the root owner's
// error handler (app.WithOnError), the same place render errors go. The URL and
// the current page are left as they were. The dev print is a constant-false
// branch in production builds.
func reportNavigationError(ctx context.Context, err error) {
	if owner, _ := rx.OwnerFromContext(ctx); owner != nil && owner.ReportError(err) {
		return
	}
	if devhook.Enabled {
		println("[fw] unhandled navigation error: " + err.Error())
	}
}
