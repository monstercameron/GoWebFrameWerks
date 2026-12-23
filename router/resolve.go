package router

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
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
	layoutIDs         []uint64
	sharedLayoutDepth int
	wrapLayoutOutlets bool
	newLayoutFrames   []layoutFrame
	outerLayoutOwner  *rx.Owner
	mountOwner        *rx.Owner
	slotFrame         *layoutFrame
	slotNode          h.Node
	slotIsLayout      bool
	innerNode         h.Node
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
	lifecycle         lifecycleController
	inNavigate        bool
	resolveNavID      uint64
	hasResolveNavID   bool
	node              h.Node
	errPage           func(ctx context.Context, rc *Context, err error) h.Node
	notFoundPage      PageFunc
	ext               routeMatchExt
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
	var resolveNavID uint64
	var hasResolveNavID bool
	if parentRC == nil {
		rc = NewContext(m, Location{Path: "/"})
	} else {
		live := parentRC.target()
		live.mu.Lock()
		resolveNavID = live.navID
		live.mu.Unlock()
		hasResolveNavID = true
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
			if a, ok := ctx.Value(arrivalKey{}).(Arrival); ok {
				rc.setArrival(a)
			}
		} else {
			rc.setLocation(loc)
		}

		if route == nil {
			if !timingManaged {
				rc.recordRawNav(loc.Path, int64(time.Now().Sub(resolveStart)), 0, 0, false, true)
			}
			return &MatchResult{
				Location:        loc,
				Page:            m.root.notFound,
				notFoundPage:    m.root.notFound,
				NotFound:        true,
				Redirected:      redirected,
				Status:          404,
				Context:         rc,
				resolveNavID:    resolveNavID,
				hasResolveNavID: hasResolveNavID,
				errPage:         m.root.errPage,
			}, nil
		}

		var extra routeMatchExt
		if m.root.extraFor != nil {
			extra = m.root.extraFor(route)
		}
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
				if nextTarget = res.Target; nextTarget != "" {
					nextTarget = m.resolveTarget(loc, nextTarget, false, false)
				}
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
				var deniedExt routeMatchExt
				if extra != nil {
					depth = extra.guardDepth(gi, depth)
					deniedExt = extra.forDeniedDepth(depth)
				}
				var deniedLayouts []LayoutFunc
				var deniedLayoutIDs []uint64
				if depth > 0 {
					deniedLayouts = route.layouts[:depth]
					idCount := 0
					for _, fn := range deniedLayouts {
						if fn != nil {
							idCount++
						}
					}
					if idCount > 0 && idCount <= len(route.layoutIDs) {
						deniedLayoutIDs = route.layoutIDs[:idCount]
					}
				}
				stopResult = &MatchResult{
					Location:        loc,
					Layouts:         deniedLayouts,
					layoutIDs:       deniedLayoutIDs,
					ext:             deniedExt,
					Denied:          true,
					DenyStatus:      status,
					DenyErr:         res.Err,
					Redirected:      redirected,
					Status:          status,
					Context:         rc,
					resolveNavID:    resolveNavID,
					hasResolveNavID: hasResolveNavID,
					errPage:         m.root.errPage,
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

		if !timingManaged {
			rc.recordRawNav(loc.Path, int64(time.Now().Sub(resolveStart)), 0, 0, false, true)
		}
		var keepAlive bool
		if kaOps := m.root.keepAliveOps; kaOps != nil {
			keepAlive = kaOps.shouldKeepAlive(m, route)
		}
		return &MatchResult{
			Location:          loc,
			Page:              route.page,
			Layouts:           route.layouts,
			layoutIDs:         route.layoutIDs,
			ext:               extra,
			notFoundPage:      m.root.notFound,
			KeepAlive:         keepAlive,
			RevalidateOnQuery: route.revalidateOnQuery,
			Redirected:        redirected,
			Status:            200,
			Context:           rc,
			resolveNavID:      resolveNavID,
			hasResolveNavID:   hasResolveNavID,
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
	rc.mu.Lock()
	rc.persistLayouts = true
	rc.mu.Unlock()
	rx.OnCleanup(ctx, func() {
		rc.dispose()
	})
	return rc
}

// ReplaceRedirect makes the current history entry show res.Location when guards
// redirected res locally. It does nothing for any other result. A redirect
// during a navigation does this itself, so only code that resolves the first
// URL on its own, as app.Mount does, needs to call it. It renders nothing, runs
// no leave guards and does not scroll.
func (c *Context) ReplaceRedirect(res *MatchResult) {
	c = c.target()
	if c == nil || res == nil || !res.Redirected || res.Redirect != nil {
		return
	}
	c.mu.Lock()
	hc := c.history
	c.mu.Unlock()
	if hc != nil {
		hc.recordQueryOnly(res.Location, navConfig{replace: true, hasScroll: true})
	}
}
