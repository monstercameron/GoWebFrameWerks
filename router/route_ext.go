package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// routeExtOpt decouples Mux.register from optional route features
// (WithLayoutError, WithErrorSlot, WithNotFoundSlot, WithLoadingSlot,
// WithAppShell, AsModalFrom, WithPrefetch*) so apps registering plain routes
// dead-code-eliminate routeExtra and its handler types in Wasm.
type routeExtOpt interface {
	attach(m *Mux, layouts []LayoutFunc, newGuards int, compiled *compiledRoute) []LayoutFunc
}

type muxExtState interface {
	applyRoute(m *Mux, cfgExt routeExtOpt, layouts []LayoutFunc, newGuards int, compiled *compiledRoute) []LayoutFunc
}

// routeMatchExt decouples MatchResult and Mux.Resolve from *routeExtra so
// minimal apps without layout errors, slots, modals, or prefetch hooks pay
// zero code or reflection metadata for them.
type routeMatchExt interface {
	renderPage(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	wrapNode(ctx context.Context, rc *Context, node h.Node) h.Node
	renderNotFound(r *MatchResult, ctx context.Context, rc *Context) (h.Node, bool)
	isNotFoundErr(err error) bool
	renderLayoutError(r *MatchResult, ctx context.Context, rc *Context, err error) (h.Node, bool)
	guardDepth(gi, maxDepth int) int
	forDeniedDepth(depth int) routeMatchExt
	prepareModal(c *Context, cur Location, res *MatchResult) modalPendingCommit
}

type routeExtraConfig struct {
	layoutError    LayoutErrorFunc
	errorSlot      LayoutErrorFunc
	safeRender     func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	notFoundSlot   func(ctx context.Context) h.Node
	notFoundOps    notFoundHandler
	wrapSpec       routeWrapSpec
	modalOps       modalRouteHandler
	prefetchBinary string
	prefetchLoader func(context.Context, *Context) (any, error)
	prefetchHooks  []func(context.Context, *Context) error
}

func ensureRouteExtCfg(c *routeConfig) *routeExtraConfig {
	if ec, ok := c.ext.(*routeExtraConfig); ok && ec != nil {
		return ec
	}
	ec := &routeExtraConfig{}
	c.ext = ec
	return ec
}

type muxExt struct {
	layoutErrors  []LayoutErrorFunc
	safeRender    func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	notFoundSlots []func(ctx context.Context) h.Node
	notFoundOps   notFoundHandler
	wrapSpec      routeWrapSpec
	guardDepths   []int
}

type routeExtra struct {
	layoutErrors   []LayoutErrorFunc
	safeRender     func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
	notFoundSlots  []func(ctx context.Context) h.Node
	notFoundOps    notFoundHandler
	wrapRender     func(ctx context.Context, rc *Context, node h.Node) h.Node
	appShell       LayoutFunc
	modalOps       modalRouteHandler
	guardDepths    []int
	prefetchBinary string
	prefetchLoader func(context.Context, *Context) (any, error)
	prefetchHooks  []func(context.Context, *Context) error
}

func (r *muxRoot) lookupRouteExtra(route *compiledRoute) routeMatchExt {
	if r == nil || route == nil {
		return nil
	}
	store, _ := r.extraStore.(map[*compiledRoute]*routeExtra)
	if store == nil {
		return nil
	}
	ext := store[route]
	if ext == nil {
		return nil
	}
	return ext
}

func (r *muxRoot) rawRouteExtra(route *compiledRoute) *routeExtra {
	if r == nil || route == nil {
		return nil
	}
	store, _ := r.extraStore.(map[*compiledRoute]*routeExtra)
	if store == nil {
		return nil
	}
	return store[route]
}

func (ce *routeExtraConfig) attach(m *Mux, layouts []LayoutFunc, newGuards int, compiled *compiledRoute) []LayoutFunc {
	return applyRouteExtra(m, nil, ce, layouts, newGuards, compiled)
}

func (me *muxExt) applyRoute(m *Mux, cfgExt routeExtOpt, layouts []LayoutFunc, newGuards int, compiled *compiledRoute) []LayoutFunc {
	ce, _ := cfgExt.(*routeExtraConfig)
	return applyRouteExtra(m, me, ce, layouts, newGuards, compiled)
}

func applyRouteExtra(m *Mux, me *muxExt, ce *routeExtraConfig, layouts []LayoutFunc, newGuards int, compiled *compiledRoute) []LayoutFunc {
	var (
		baseLayoutErrors  []LayoutErrorFunc
		baseNotFoundSlots []func(ctx context.Context) h.Node
		baseGuardDepths   []int
		notFoundOps       notFoundHandler
		safeRender        func(ctx context.Context, rc *Context, page PageFunc) (h.Node, error)
		baseWrapSpec      routeWrapSpec
	)
	if me != nil {
		baseLayoutErrors = me.layoutErrors
		baseNotFoundSlots = me.notFoundSlots
		baseGuardDepths = me.guardDepths
		notFoundOps = me.notFoundOps
		safeRender = me.safeRender
		baseWrapSpec = me.wrapSpec
	}

	var guardDepths []int
	totalGuards := len(m.guards) + newGuards
	if len(baseGuardDepths) > 0 || newGuards > 0 {
		guardDepths = make([]int, totalGuards)
		copy(guardDepths, baseGuardDepths)
		routeDepth := len(m.layouts)
		for i := len(baseGuardDepths); i < len(guardDepths); i++ {
			guardDepths[i] = routeDepth
		}
	}

	var (
		errFn          LayoutErrorFunc
		notFoundSlot   func(ctx context.Context) h.Node
		cfgWrapSpec    routeWrapSpec
		modalOps       modalRouteHandler
		prefetchBinary string
		prefetchLoader func(context.Context, *Context) (any, error)
		prefetchHooks  []func(context.Context, *Context) error
	)
	if ce != nil {
		errFn = ce.layoutError
		if ce.errorSlot != nil {
			errFn = ce.errorSlot
		}
		notFoundSlot = ce.notFoundSlot
		if ce.notFoundOps != nil {
			notFoundOps = ce.notFoundOps
		}
		if ce.safeRender != nil {
			safeRender = ce.safeRender
		}
		cfgWrapSpec = ce.wrapSpec
		modalOps = ce.modalOps
		prefetchBinary = ce.prefetchBinary
		prefetchLoader = ce.prefetchLoader
		prefetchHooks = ce.prefetchHooks
	}

	baseLen := len(m.layouts)
	if len(baseLayoutErrors) > baseLen {
		baseLen = len(baseLayoutErrors)
	}
	if len(baseNotFoundSlots) > baseLen {
		baseLen = len(baseNotFoundSlots)
	}

	var layoutErrors []LayoutErrorFunc
	if len(baseLayoutErrors) > 0 || errFn != nil {
		layoutErrors = make([]LayoutErrorFunc, baseLen, baseLen+1)
		copy(layoutErrors, baseLayoutErrors)
	}
	var notFoundSlots []func(ctx context.Context) h.Node
	if len(baseNotFoundSlots) > 0 || notFoundSlot != nil {
		notFoundSlots = make([]func(ctx context.Context) h.Node, baseLen, baseLen+1)
		copy(notFoundSlots, baseNotFoundSlots)
	}
	if errFn != nil || notFoundSlot != nil {
		layouts = append(layouts, nil)
		if layoutErrors == nil {
			layoutErrors = make([]LayoutErrorFunc, baseLen, baseLen+1)
		}
		layoutErrors = append(layoutErrors, errFn)
		if notFoundSlots == nil {
			notFoundSlots = make([]func(ctx context.Context) h.Node, baseLen, baseLen+1)
		}
		notFoundSlots = append(notFoundSlots, notFoundSlot)
	}

	var wrapRender func(ctx context.Context, rc *Context, node h.Node) h.Node
	var appShell LayoutFunc
	if baseWrapSpec != nil || cfgWrapSpec != nil {
		spec := mergeWrapSpecs(baseWrapSpec, cfgWrapSpec)
		if spec != nil {
			wrapRender = spec.buildWrap(layoutErrors)
			appShell = spec.shell()
		}
	}

	hasExtra := len(layoutErrors) > 0 || safeRender != nil || len(notFoundSlots) > 0 || notFoundOps != nil || wrapRender != nil || appShell != nil || modalOps != nil || len(guardDepths) > 0 || prefetchBinary != "" || prefetchLoader != nil || len(prefetchHooks) > 0
	if hasExtra {
		store, _ := m.root.extraStore.(map[*compiledRoute]*routeExtra)
		if store == nil {
			store = make(map[*compiledRoute]*routeExtra)
			m.root.extraStore = store
			m.root.extraFor = m.root.lookupRouteExtra
		}
		var hooks []func(context.Context, *Context) error
		if len(prefetchHooks) > 0 {
			hooks = make([]func(context.Context, *Context) error, len(prefetchHooks))
			copy(hooks, prefetchHooks)
		}
		store[compiled] = &routeExtra{
			layoutErrors:   layoutErrors,
			safeRender:     safeRender,
			notFoundSlots:  notFoundSlots,
			notFoundOps:    notFoundOps,
			wrapRender:     wrapRender,
			appShell:       appShell,
			modalOps:       modalOps,
			guardDepths:    guardDepths,
			prefetchBinary: prefetchBinary,
			prefetchLoader: prefetchLoader,
			prefetchHooks:  hooks,
		}
	}
	return layouts
}

func (e *routeExtra) renderPage(ctx context.Context, rc *Context, page PageFunc) (h.Node, error) {
	if e != nil && e.safeRender != nil {
		return e.safeRender(ctx, rc, page)
	}
	return renderPageSafe(ctx, rc, page)
}

func (e *routeExtra) wrapNode(ctx context.Context, rc *Context, node h.Node) h.Node {
	if e != nil && e.wrapRender != nil {
		return e.wrapRender(ctx, rc, node)
	}
	return node
}

func (e *routeExtra) renderNotFound(r *MatchResult, ctx context.Context, rc *Context) (h.Node, bool) {
	if e != nil && e.notFoundOps != nil {
		return e.notFoundOps.render(r, ctx, rc), true
	}
	return nil, false
}

func (e *routeExtra) isNotFoundErr(err error) bool {
	if e != nil && e.notFoundOps != nil {
		return e.notFoundOps.isNotFoundErr(err)
	}
	return false
}

func (e *routeExtra) renderLayoutError(r *MatchResult, ctx context.Context, rc *Context, err error) (h.Node, bool) {
	if e == nil || len(e.layoutErrors) == 0 {
		return nil, false
	}
	for i := len(e.layoutErrors) - 1; i >= 0; i-- {
		if e.layoutErrors[i] != nil {
			node := e.layoutErrors[i](ctx, err)
			if node == nil {
				node = h.None()
			}
			if e.appShell != nil && i == len(r.Layouts)-1 {
				node = e.appShell(ctx, rc, node)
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
			return node, true
		}
	}
	return nil, false
}

func (e *routeExtra) guardDepth(gi, maxDepth int) int {
	if e != nil && gi < len(e.guardDepths) && e.guardDepths[gi] < maxDepth {
		return e.guardDepths[gi]
	}
	return maxDepth
}

func (e *routeExtra) forDeniedDepth(depth int) routeMatchExt {
	if e == nil || depth <= 0 || len(e.layoutErrors) < depth {
		return nil
	}
	return &routeExtra{
		layoutErrors: e.layoutErrors[:depth],
		appShell:     e.appShell,
	}
}

func (e *routeExtra) prepareModal(c *Context, cur Location, res *MatchResult) modalPendingCommit {
	if e != nil && e.modalOps != nil {
		return e.modalOps.prepare(c, cur, res)
	}
	return nil
}
