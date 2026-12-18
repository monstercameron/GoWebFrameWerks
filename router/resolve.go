package router

import (
	"context"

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
	Status            int
	Context           *Context
	pageOwner         *rx.Owner
	errPage           func(ctx context.Context, rc *Context, err error) h.Node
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

// Render executes the matched page (including any blocking Loaded/LoadedPage
// loaders) and wraps the result in its compiled Layouts chain from innermost
// to outermost. If NotFound, Denied, or a loader error occurs, it renders
// NotFound or ErrorPage when configured.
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

	if r.Denied {
		if r.errPage != nil {
			return r.errPage(ctx, rc, r.DenyErr), r.DenyErr
		}
		return h.None(), r.DenyErr
	}

	if r.NotFound {
		if r.Page != nil {
			return r.Page(ctx, rc), nil
		}
		return h.None(), nil
	}

	if r.Page == nil {
		return h.None(), nil
	}

	node := r.Page(ctx, rc)
	if rc != nil {
		if loadErr := rc.takeLoadError(); loadErr != nil {
			if r.errPage != nil {
				return r.errPage(ctx, rc, loadErr), loadErr
			}
			return h.None(), loadErr
		}
	}
	if node == nil {
		node = h.None()
	}

	for i := len(r.Layouts) - 1; i >= 0; i-- {
		if r.Layouts[i] != nil {
			node = r.Layouts[i](ctx, rc, node)
			if node == nil {
				node = h.None()
			}
		}
	}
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
			return &MatchResult{
				Location:   loc,
				Page:       m.root.notFound,
				NotFound:   true,
				Redirected: redirected,
				Status:     404,
				Context:    rc,
				errPage:    m.root.errPage,
			}, nil
		}

		var nextTarget string
		var stopResult *MatchResult
		guardCtx := WithContext(ctx, rc)
		for _, g := range route.guards {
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
				stopResult = &MatchResult{
					Location:   loc,
					Denied:     true,
					DenyStatus: status,
					DenyErr:    res.Err,
					Redirected: redirected,
					Status:     status,
					Context:    rc,
					errPage:    m.root.errPage,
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

		return &MatchResult{
			Location:          loc,
			Page:              route.page,
			Layouts:           route.layouts,
			KeepAlive:         route.keepAlive,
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
	c.activePageOwner = nil
	c.keepAlivePattern = ""
	hc := c.history
	c.history = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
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

	// Check KeepAlive on same pattern with changed params before full remount.
	route, params := c.mux.root.match(targetPath)
	if route != nil && route.keepAlive && cur.Pattern == route.pattern.raw && cur.Pattern != "" && activeKeepAlivePattern == route.pattern.raw {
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
		if keepAliveAllowed {
			c.mu.Lock()
			stale := c.disposed || c.navID != myID || navCtx.Err() != nil
			reval := c.revalidator
			hc = c.history
			c.mu.Unlock()
			if stale {
				return
			}
			c.navigatingSig.Set(false)
			c.setLocation(nextLoc)
			if hc != nil {
				hc.commit(nextLoc, &MatchResult{
					Location:  nextLoc,
					Page:      route.page,
					Layouts:   route.layouts,
					KeepAlive: true,
					Status:    200,
					Context:   c,
				}, nil, cfg)
			}
			if reval != nil {
				_ = reval(WithContext(navCtx, c))
			}
			c.mu.Lock()
			if c.navID == myID {
				c.navCancel = nil
			}
			c.mu.Unlock()
			return
		}
	}

	c.navigatingSig.Set(true)
	res, err := c.mux.Resolve(WithContext(navCtx, c), to)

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

	baseOwner, _ := rx.OwnerFromContext(baseCtx)
	pageOwner := baseOwner.NewChild()
	pageCtx := rx.WithOwner(baseCtx, pageOwner)

	stopAbort := context.AfterFunc(navCtx, pageOwner.Dispose)
	node, renderErr := res.Render(pageCtx)
	stopAbort()

	c.mu.Lock()
	stale = c.disposed || c.navID != myID || navCtx.Err() != nil
	if !stale && c.navID == myID {
		c.navCancel = nil
	}
	c.mu.Unlock()
	if stale {
		pageOwner.Dispose()
		return
	}
	res.SetPageOwner(pageOwner)
	c.navigatingSig.Set(false)

	commitFn := func() {
		c.mu.Lock()
		stillValid := !c.disposed && c.navID == myID && !pageOwner.Disposed()
		var prevOwner *rx.Owner
		var commitHC *historyController
		if stillValid {
			prevOwner = c.activePageOwner
			c.activePageOwner = pageOwner
			if res.KeepAlive && !res.Denied && !res.NotFound && renderErr == nil {
				c.keepAlivePattern = res.Location.Pattern
			} else {
				c.keepAlivePattern = ""
			}
			commitHC = c.history
		}
		c.mu.Unlock()
		if !stillValid {
			pageOwner.Dispose()
			return
		}
		if res.Context != nil && res.Context != c {
			res.Context.markCommitted()
			res.Context = c
		}
		if prevOwner != nil && prevOwner != pageOwner {
			prevOwner.Dispose()
		}
		c.setLocation(res.Location)
		if commitHC != nil {
			commitHC.commit(res.Location, res, node, cfg)
		}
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
