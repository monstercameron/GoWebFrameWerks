package router

import (
	"context"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// ErrRouteNotFound is the canonical sentinel error that a route loader or
// component may return (or panic with) to signal a scoped 404 handled by the
// nearest WithNotFoundSlot (falling back to Mux.NotFound or the default 404).
var ErrRouteNotFound = errcode.New(errcode.RouterNotFound, "route not found", nil)

// WithLoadingSlot attaches a per-route loading fallback rendered while async
// descendants (such as h.Await nodes) are pending, wrapping the route output
// automatically in h.Suspense without requiring callers to hand-wire it.
// Apps that never call WithLoadingSlot dead-code-eliminate h.Suspense in Wasm.
func WithLoadingSlot(fallback func(ctx context.Context) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fallback == nil {
			return
		}
		c.loadingWrap = func(ctx context.Context, inner h.Node) h.Node {
			fb := fallback(ctx)
			if fb == nil {
				fb = h.None()
			}
			return h.Suspense(fb, func(_ context.Context) h.Node {
				return inner
			})
		}
		c.buildWrapRender = makeRouteWrapRender
	})
}

// WithErrorSlot attaches a per-route error boundary view that catches loader
// errors, render panics, and subtree errors in the route without replacing
// enclosing layouts or requiring callers to hand-wire h.ErrorBoundary.
// Apps that never call WithErrorSlot dead-code-eliminate h.ErrorBoundary in Wasm.
func WithErrorSlot(errView func(ctx context.Context, err error) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if errView == nil {
			return
		}
		c.errorSlot = errView
		c.safeRender = renderPageSafe
		c.errorWrap = func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node {
			return h.ErrorBoundary(func(err error, _ func()) h.Node {
				if errFn != nil {
					if out := errFn(ctx, err); out != nil {
						return out
					}
				}
				return h.None()
			}, func(_ context.Context) h.Node {
				return inner
			})
		}
		c.buildWrapRender = makeRouteWrapRender
	})
}

func makeRouteWrapRender(
	loadingWrap func(ctx context.Context, inner h.Node) h.Node,
	errorWrap func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node,
	appShell LayoutFunc,
	layoutErrors []LayoutErrorFunc,
) func(ctx context.Context, rc *Context, node h.Node) h.Node {
	if loadingWrap == nil && errorWrap == nil && appShell == nil {
		return nil
	}
	var errFn LayoutErrorFunc
	if errorWrap != nil {
		for i := len(layoutErrors) - 1; i >= 0; i-- {
			if layoutErrors[i] != nil {
				errFn = layoutErrors[i]
				break
			}
		}
	}
	return func(ctx context.Context, rc *Context, node h.Node) h.Node {
		if loadingWrap != nil {
			node = loadingWrap(ctx, node)
			if node == nil {
				node = h.None()
			}
		}
		if errorWrap != nil {
			node = errorWrap(ctx, node, errFn)
			if node == nil {
				node = h.None()
			}
		}
		if appShell != nil {
			node = appShell(ctx, rc, node)
			if node == nil {
				node = h.None()
			}
		}
		return node
	}
}

// notFoundSlotOps decouples MatchResult.Render from errors.Is and slot
// traversal so apps that never call WithNotFoundSlot dead-code-eliminate both
// in Wasm builds.
type notFoundSlotOps struct {
	isNotFoundErr func(err error) bool
	render        func(r *MatchResult, ctx context.Context, rc *Context) h.Node
}

// WithNotFoundSlot attaches a per-route (or layout-group) scoped 404 view
// rendered when a route loader returns ErrRouteNotFound or a component calls
// TriggerNotFound(ctx). Falls back to Mux.NotFound or the default 404 page
// when no matching slot is registered.
func WithNotFoundSlot(nf func(ctx context.Context) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if nf != nil {
			c.notFoundSlot = nf
			c.notFoundOps = &notFoundSlotOps{
				isNotFoundErr: isRouteNotFoundErr,
				render:        renderNotFoundSlot,
			}
		}
	})
}

// TriggerNotFound marks the active route render context as a scoped 404 so
// MatchResult.Render renders the nearest WithNotFoundSlot (or falls back to
// Mux.NotFound / default 404) with status 404.
func TriggerNotFound(ctx context.Context) {
	rc := From(ctx)
	if rc == nil {
		return
	}
	rc.setNotFound()
}

func (c *Context) setNotFound() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.notFoundTriggered = true
	c.mu.Unlock()
}

func (c *Context) takeNotFound() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	v := c.notFoundTriggered
	c.notFoundTriggered = false
	c.mu.Unlock()
	return v
}

func isRouteNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if fc, ok := err.(interface{ FWCode() string }); ok && fc.FWCode() == notFoundWarnCode {
		return true
	}
	return errors.Is(err, ErrRouteNotFound)
}

func renderNotFoundSlot(r *MatchResult, ctx context.Context, rc *Context) h.Node {
	var notFoundSlots []func(ctx context.Context) h.Node
	var appShell LayoutFunc
	if r.extra != nil {
		notFoundSlots = r.extra.notFoundSlots
		appShell = r.extra.appShell
	}
	for i := len(notFoundSlots) - 1; i >= 0; i-- {
		if notFoundSlots[i] != nil {
			node := notFoundSlots[i](ctx)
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
	if r.notFoundPage != nil {
		return r.notFoundPage(ctx, rc)
	}
	if r.NotFound && r.Page != nil {
		return r.Page(ctx, rc)
	}
	return defaultNotFoundNode(r.Location.Path)
}
