package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
	if r.ext != nil {
		if node, ok := r.ext.renderNotFound(r, ctx, rc); ok {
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

func (r *MatchResult) handleRenderErr(ctx context.Context, rc *Context, err error) (h.Node, error) {
	rc.clearHeld()
	r.sharedLayoutDepth = 0
	isNF := r.ext != nil && r.ext.isNotFoundErr(err)
	if !isNF {
		if fc, ok := err.(interface{ FWCode() string }); ok && fc.FWCode() == notFoundWarnCode {
			isNF = true
		}
	}
	if isNF {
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

func defaultErrorNode(path string, err error) h.Node {
	if path == "" {
		path = "/"
	}
	if devhook.Enabled {
		detail := ""
		if err != nil {
			detail = ": " + err.Error()
		}
		msg := "[router.ErrorPage] render error on " + path + detail + "; register mux.ErrorPage(...) to customize"
		devhook.TraceMarker("Router", "router.ErrorPage", "warning", msg)
		devhook.RecordCausal(devhook.CausalEvent{
			Kind:   "warning",
			Target: "router.ErrorPage",
			Detail: msg,
		})
		println(msg)
	}
	return h.Main(
		h.Data("fw-default-error", "true"),
		h.H1(h.T("Something went wrong")),
		h.P(h.T("Unable to load "+path+".")),
	)
}

func (r *MatchResult) renderError(ctx context.Context, rc *Context, err error) h.Node {
	if r.ext != nil {
		if node, ok := r.ext.renderLayoutError(r, ctx, rc, err); ok {
			return node
		}
	}
	if r.errPage != nil {
		return r.errPage(ctx, rc, err)
	}
	return defaultErrorNode(r.Location.Path, err)
}

func renderPageSafe(ctx context.Context, rc *Context, page PageFunc) (node h.Node, err error) {
	defer func() {
		if rv := recover(); rv != nil {
			if e, ok := rv.(error); ok {
				err = e
			} else {
				msg, _ := rv.(string)
				err = errcode.New(errcode.ConcPanic, msg, nil)
			}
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
	r.newLayoutFrames = nil
	r.outerLayoutOwner = nil
	r.innerNode = nil
	r.slotNode = nil
	r.slotIsLayout = false
	if ctx == nil {
		ctx = context.Background()
	}
	rc := r.Context
	if rc != nil {
		ctx = WithContext(ctx, rc)
	}
	po := r.pageOwner
	if po == nil {
		po, _ = rx.OwnerFromContext(ctx)
	}
	isKA := r.KeepAlive && !r.Denied && !r.NotFound
	if rc != nil {
		rc.mu.Lock()
		rc.rendering = true
		rc.renderOwner = po
		rc.scopeOwner = po
		rc.renderKeepAlive = isKA
		rc.renderLC = nil
		if rc.live == nil && rc.pendingHeldOwner != nil && rc.pendingHeldOwner != po {
			rc.pendingHeld = nil
			rc.pendingHeldPath = ""
			rc.pendingHeldOwner = nil
		}
		rc.mu.Unlock()
	}

	node, err := r.renderBody(ctx, rc)
	if rc != nil {
		rc.mu.Lock()
		lc := rc.renderLC
		rc.rendering = false
		rc.renderOwner = nil
		rc.renderLC = nil
		rc.mu.Unlock()
		if lc != nil {
			r.lifecycle = lc
			if !isKA && !r.inNavigate && po != nil {
				po.OnCleanup(func() {
					lc.deactivate()
					lc.clear()
				})
			}
		}
	}
	return node, err
}

func (r *MatchResult) renderBody(ctx context.Context, rc *Context) (h.Node, error) {
	if r.Denied {
		r.sharedLayoutDepth = 0
		return r.renderError(ctx, rc, r.DenyErr), r.DenyErr
	}

	if r.NotFound {
		r.sharedLayoutDepth = 0
		nfNode := r.renderFallbackNotFound(ctx, rc)
		r.node = nfNode
		return nfNode, nil
	}

	if r.Page == nil {
		return h.None(), nil
	}

	var node h.Node
	var renderErr error
	if r.ext != nil {
		node, renderErr = r.ext.renderPage(ctx, rc, r.Page)
	} else {
		node, renderErr = renderPageSafe(ctx, rc, r.Page)
	}
	if renderErr == nil && rc != nil {
		if rc.notFoundTriggered.Swap(false) {
			rc.clearHeld()
			r.NotFound = true
			r.Status = 404
			r.sharedLayoutDepth = 0
			nfNode := r.renderFallbackNotFound(ctx, rc)
			r.node = nfNode
			return nfNode, nil
		}
		renderErr = rc.takeLoadError()
	}
	if renderErr != nil {
		return r.handleRenderErr(ctx, rc, renderErr)
	}
	if node == nil {
		node = h.None()
	}

	if r.ext != nil {
		node = r.ext.wrapNode(ctx, rc, node)
	}

	r.innerNode = node
	node = r.buildLayoutChain(ctx, rc, node)
	r.node = node
	return node, nil
}
