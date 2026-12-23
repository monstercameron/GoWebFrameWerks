//go:build !js || !wasm

package testkit

import (
	"context"

	"net/url"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (h *hydrator) hydrateCond(ctx context.Context, scope string, openM, closeM *domNode, n *view.CondNode) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hasBranch   bool
		lastCond    bool
	)

	// Initial hydration pass.
	initCond := false
	if n.When != nil {
		initCond = n.When(rx.Untracked())
	}
	if parentOwner != nil {
		branchOwner = parentOwner.NewChild()
	} else {
		_, branchOwner = rx.NewRootContext(ctx)
	}
	branchCtx := rx.WithOwner(ctx, branchOwner)
	lastCond = initCond
	hasBranch = true

	var initNode view.Node
	if initCond && n.Then != nil {
		initNode = n.Then(branchCtx)
	} else if !initCond && n.Otherwise != nil {
		initNode = n.Otherwise(branchCtx)
	}
	sub := h.fork(scope)
	sub.hydrateNode(branchCtx, openM.parent, newCursorBetween(openM, closeM), initNode)
	h.mergeWarns(sub)

	rx.WatchSync(ctx, func(t *rx.Track) {
		cond := false
		if n.When != nil {
			cond = n.When(t)
		}
		if hasBranch && cond == lastCond {
			return
		}
		if branchOwner != nil {
			branchOwner.Dispose()
		}
		lastCond = cond
		hasBranch = true

		if parentOwner != nil {
			branchOwner = parentOwner.NewChild()
			branchCtx = rx.WithOwner(ctx, branchOwner)
		} else {
			branchCtx, branchOwner = rx.NewRootContext(ctx)
		}
		anchor := newAnchorNode()
		if cond && n.Then != nil {
			h.dom.mountNode(branchCtx, anchor, n.Then(branchCtx))
		} else if !cond && n.Otherwise != nil {
			h.dom.mountNode(branchCtx, anchor, n.Otherwise(branchCtx))
		}
		h.replaceRange(openM, closeM, anchor)
	})
}

func findOutletMarkerPair(cur *childCursor) (openM, closeM *domNode) {
	if cur == nil || cur.parent == nil {
		return nil, nil
	}
	depth := 0
	for i := cur.pos; i < len(cur.parent.children); i++ {
		c := cur.parent.children[i]
		if c == nil || c.kind != kindComment {
			continue
		}
		if c.text == "$o" {
			if depth == 0 {
				openM = c
			}
			depth++
			continue
		}
		if c.text == "/$o" && depth > 0 {
			depth--
			if depth == 0 {
				return openM, c
			}
		}
	}
	return nil, nil
}

func (h *hydrator) hydrateOutlet(ctx context.Context, openM, closeM *domNode, n *view.SwitchNode) {
	h.hydrateSwitchWithScope(ctx, h.scopePrefix, openM, closeM, n, true)
}

func (h *hydrator) hydrateSwitch(ctx context.Context, scope string, openM, closeM *domNode, n *view.SwitchNode) {
	h.hydrateSwitchWithScope(ctx, scope, openM, closeM, n, false)
}

func (h *hydrator) hydrateSwitchWithScope(ctx context.Context, scope string, openM, closeM *domNode, n *view.SwitchNode, reuseSub bool) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	if n.Outlet && n.OnOutletMount != nil {
		if cleanup := n.OnOutletMount(); cleanup != nil && parentOwner != nil {
			parentOwner.OnCleanup(cleanup)
		}
	}
	var (
		branchOwner *rx.Owner
		hasBranch   bool
		lastIdx     int
	)
	if n.Eval == nil {
		return
	}
	initIdx, initFn := n.Eval(rx.Untracked())
	if parentOwner != nil {
		branchOwner = parentOwner.NewChild()
	} else {
		_, branchOwner = rx.NewRootContext(ctx)
	}
	branchCtx := rx.WithOwner(ctx, branchOwner)
	if n.Outlet && n.OutletBranchContext != nil {
		branchCtx = n.OutletBranchContext(branchCtx)
	}
	lastIdx = initIdx
	hasBranch = true
	if initFn != nil {
		if reuseSub {
			h.hydrateNode(branchCtx, openM.parent, newCursorBetween(openM, closeM), initFn(branchCtx))
		} else {
			sub := h.fork(scope)
			sub.hydrateNode(branchCtx, openM.parent, newCursorBetween(openM, closeM), initFn(branchCtx))
			h.mergeWarns(sub)
		}
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		idx, fn := n.Eval(t)
		if hasBranch && idx == lastIdx {
			return
		}
		if branchOwner != nil {
			branchOwner.Dispose()
		}
		lastIdx = idx
		hasBranch = true
		if parentOwner != nil {
			branchOwner = parentOwner.NewChild()
			branchCtx = rx.WithOwner(ctx, branchOwner)
		} else {
			branchCtx, branchOwner = rx.NewRootContext(ctx)
		}
		if n.Outlet && n.OutletBranchContext != nil {
			branchCtx = n.OutletBranchContext(branchCtx)
		}
		anchor := newAnchorNode()
		if fn != nil {
			h.dom.mountNode(branchCtx, anchor, fn(branchCtx))
		}
		h.replaceRange(openM, closeM, anchor)
	})
}
func (h *hydrator) hydrateFor(ctx context.Context, scope string, openM, closeM *domNode, n *view.ForNode) {
	if n.Rows == nil {
		return
	}
	parentOwner, _ := rx.OwnerFromContext(ctx)
	rows := n.Rows(rx.Untracked())
	rec := newForReconciler(h.dom, ctx, n)
	rowOpens := make([]*domNode, 0, len(rows))

	for _, row := range rows {
		escKey := url.QueryEscape(row.Key)
		rowScope := scope + ":K:" + escKey
		rOpen := h.idx.openMarkers[rowScope]
		if rOpen == nil {
			h.mismatch("missing ForRow marker " + rowScope)
			if h.recoverMismatch {
				anchor := newAnchorNode()
				h.dom.mountNode(ctx, anchor, n)
				h.replaceRange(openM, closeM, anchor)
			}
			return
		}
		var rowOwner *rx.Owner
		var rowCtx context.Context
		if parentOwner != nil {
			rowOwner = parentOwner.NewChild()
			rowCtx = rx.WithOwner(ctx, rowOwner)
		} else {
			rowCtx, rowOwner = rx.NewRootContext(ctx)
		}
		sub := h.fork(rowScope)
		if row.Render != nil {
			sub.hydrateNode(rowCtx, rOpen.parent, newCursorAfter(rOpen), row.Render(rowCtx))
		}
		h.mergeWarns(sub)
		rec.active = append(rec.active, &forRowState{key: row.Key, owner: rowOwner, anchor: newAnchorNode()})
		rowOpens = append(rowOpens, rOpen)
	}

	// Watch for subsequent reactive list updates. The server-rendered row
	// nodes are adopted into per-row anchors on the first update so unchanged
	// keys keep both their owner and their DOM nodes, like the real client.
	var (
		initialized bool
		container   *domNode
	)
	rowEnd := "/" + scope + ":K"
	rx.WatchSync(ctx, func(t *rx.Track) {
		curRows := n.Rows(t)
		if !initialized {
			initialized = true
			return
		}
		if container == nil {
			container = h.adoptForRows(openM, closeM, rowEnd, rowOpens, rec.active)
		}
		rec.reconcile(curRows, func(children []*domNode) {
			h.dom.moveChildren(container, children)
		})
	})
}

// adoptForRows moves the server-rendered nodes of each hydrated row into its
// row anchor and replaces the region between openM and closeM (row markers
// included) with one container anchor holding those row anchors in order.
func (h *hydrator) adoptForRows(openM, closeM *domNode, rowEnd string, rowOpens []*domNode, active []*forRowState) *domNode {
	container := newAnchorNode()
	p := openM.parent
	if p == nil {
		return container
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	for i, rOpen := range rowOpens {
		start := -1
		for j, c := range p.children {
			if c == rOpen {
				start = j + 1
				break
			}
		}
		if start < 0 {
			continue
		}
		anchor := active[i].anchor
		for j := start; j < len(p.children); j++ {
			c := p.children[j]
			if c.kind == kindComment && c.text == rowEnd {
				break
			}
			c.parent = anchor
			anchor.children = append(anchor.children, c)
		}
		anchor.parent = container
		container.children = append(container.children, anchor)
	}
	oi, ci := -1, -1
	for i, c := range p.children {
		if c == openM {
			oi = i
		} else if c == closeM {
			ci = i
			break
		}
	}
	if oi < 0 || ci <= oi {
		return container
	}
	for i := oi + 1; i < ci; i++ {
		if p.children[i].parent == p {
			p.children[i].parent = nil
		}
	}
	container.parent = p
	next := make([]*domNode, 0, len(p.children)-(ci-oi-1)+1)
	next = append(next, p.children[:oi+1]...)
	next = append(next, container)
	next = append(next, p.children[ci:]...)
	p.children = next
	return container
}
