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
//
// Statically initialized as a composite literal so package router has zero
// init-time overhead in minimal Wasm apps.
var ErrRouteNotFound = &errcode.Error{
	Code:    errcode.RouterNotFound,
	Message: "route not found",
	Hint:    "Register mux.NotFound(...) to customize the 404 response.",
}

// routeWrapSpec decouples Mux and routeConfig from WithLoadingSlot,
// WithErrorSlot, and WithAppShell so unused slot wrappers and their closure
// type metadata are dead-code eliminated in minimal Wasm builds.
type routeWrapSpec interface {
	inherit() routeWrapSpec
	mergeChild(child routeWrapSpec) routeWrapSpec
	buildWrap(layoutErrors []LayoutErrorFunc) func(context.Context, *Context, h.Node) h.Node
	shell() LayoutFunc
}

type routeWrapConfig struct {
	loadingWrap func(ctx context.Context, inner h.Node) h.Node
	errorWrap   func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node
	appShell    LayoutFunc
}

func mergeWrapSpecs(base, child routeWrapSpec) routeWrapSpec {
	if child == nil {
		return base
	}
	if base == nil {
		return child
	}
	return base.mergeChild(child)
}

func (w *routeWrapConfig) inherit() routeWrapSpec {
	if w == nil || (w.loadingWrap == nil && w.appShell == nil) {
		return nil
	}
	return &routeWrapConfig{
		loadingWrap: w.loadingWrap,
		appShell:    w.appShell,
	}
}

func (w *routeWrapConfig) mergeChild(child routeWrapSpec) routeWrapSpec {
	cw, ok := child.(*routeWrapConfig)
	if !ok || cw == nil {
		return w
	}
	out := &routeWrapConfig{
		loadingWrap: w.loadingWrap,
		errorWrap:   w.errorWrap,
		appShell:    w.appShell,
	}
	if cw.loadingWrap != nil {
		out.loadingWrap = cw.loadingWrap
	}
	if cw.errorWrap != nil {
		out.errorWrap = cw.errorWrap
	}
	if cw.appShell != nil {
		out.appShell = cw.appShell
	}
	return out
}

func (w *routeWrapConfig) shell() LayoutFunc {
	if w == nil {
		return nil
	}
	return w.appShell
}

func (w *routeWrapConfig) buildWrap(layoutErrors []LayoutErrorFunc) func(context.Context, *Context, h.Node) h.Node {
	if w == nil || (w.loadingWrap == nil && w.errorWrap == nil && w.appShell == nil) {
		return nil
	}
	loadingWrap := w.loadingWrap
	errorWrap := w.errorWrap
	appShell := w.appShell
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

// WithLoadingSlot attaches a per-route loading fallback rendered while async
// descendants (such as h.Await nodes) are pending, wrapping the route output
// automatically in h.Suspense without requiring callers to hand-wire it.
// Apps that never call WithLoadingSlot dead-code-eliminate h.Suspense in Wasm.
func WithLoadingSlot(fallback func(ctx context.Context) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if fallback == nil {
			return
		}
		ec := ensureRouteExtCfg(c)
		ec.wrapSpec = mergeWrapSpecs(ec.wrapSpec, &routeWrapConfig{
			loadingWrap: func(ctx context.Context, inner h.Node) h.Node {
				fb := fallback(ctx)
				if fb == nil {
					fb = h.None()
				}
				return h.Suspense(fb, func(_ context.Context) h.Node {
					return inner
				})
			},
		})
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
		ec := ensureRouteExtCfg(c)
		ec.errorSlot = errView
		ec.safeRender = renderPageSafe
		ec.wrapSpec = mergeWrapSpecs(ec.wrapSpec, &routeWrapConfig{
			errorWrap: func(ctx context.Context, inner h.Node, errFn LayoutErrorFunc) h.Node {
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
			},
		})
	})
}

// notFoundHandler decouples MatchResult.Render from errors.Is and slot
// traversal so apps that never call WithNotFoundSlot dead-code-eliminate both
// in Wasm builds.
type notFoundHandler interface {
	isNotFoundErr(err error) bool
	render(r *MatchResult, ctx context.Context, rc *Context) h.Node
}

type notFoundSlotImpl struct{}

func (notFoundSlotImpl) isNotFoundErr(err error) bool {
	return isRouteNotFoundErr(err)
}

func (notFoundSlotImpl) render(r *MatchResult, ctx context.Context, rc *Context) h.Node {
	return renderNotFoundSlot(r, ctx, rc)
}

// WithNotFoundSlot attaches a per-route (or layout-group) scoped 404 view
// rendered when a route loader returns ErrRouteNotFound or a component calls
// TriggerNotFound(ctx). Falls back to Mux.NotFound or the default 404 page
// when no matching slot is registered.
func WithNotFoundSlot(nf func(ctx context.Context) h.Node) RouteOption {
	return routeOptionFn(func(c *routeConfig) {
		if nf != nil {
			ec := ensureRouteExtCfg(c)
			ec.notFoundSlot = nf
			ec.notFoundOps = notFoundSlotImpl{}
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
	if c != nil {
		c.notFoundTriggered.Store(true)
	}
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
	if extra, ok := r.ext.(*routeExtra); ok && extra != nil {
		notFoundSlots = extra.notFoundSlots
		appShell = extra.appShell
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
