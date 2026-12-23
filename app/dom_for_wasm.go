//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type mountedForRow struct {
	owner *rx.Owner
	batch *domBatch
	// nodes holds the last top-level node of a multi-node row, plus the nodes
	// of the row built by the direct fallback (or hydration).
	nodes []js.Value
	// mark is a comment that starts the DOM range of a multi-node row built by
	// the direct fallback. The range runs from mark to the last node in nodes,
	// and it moves as one unit. It is undefined for single-element rows.
	mark        js.Value
	key         string
	rootEl      js.Value
	rootElemIdx int32
	elemEnd     int32
	exiting     bool
}

func (r *mountedForRow) ensureRootEl() js.Value {
	if !jsNil(r.rootEl) {
		return r.rootEl
	}
	if r.batch != nil && r.rootElemIdx >= 0 {
		el := r.batch.getEl(int(r.rootElemIdx))
		if !jsNil(el) {
			r.rootEl = el
			return r.rootEl
		}
	}
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return js.Undefined()
}

// firstNode returns the first DOM node of the row, which is where a move
// places the row. For a multi-node row that is its start mark.
func (r *mountedForRow) firstNode() js.Value {
	if !jsNil(r.mark) {
		return r.mark
	}
	return r.contentFirst()
}

// contentFirst returns the row's first top-level node, excluding any mark.
func (r *mountedForRow) contentFirst() js.Value {
	if len(r.nodes) > 0 {
		return r.nodes[0]
	}
	return r.ensureRootEl()
}

// moveRange moves the DOM range of a multi-node row before refNode, or removes
// it when remove is set. The range runs from the mark to the last top-level
// node, which is stable while the branch content before it changes. Each next
// sibling is read before its node moves, so no slice is needed.
func (r *mountedForRow) moveRange(parent, refNode js.Value, remove bool) {
	last := r.mark
	if len(r.nodes) > 0 {
		last = r.nodes[len(r.nodes)-1]
	}
	for n := r.mark; !jsNil(n); {
		next := n.Get("nextSibling")
		if remove {
			if p := n.Get("parentNode"); !jsNil(p) {
				p.Call("removeChild", n)
			}
		} else {
			insertBeforeOrAppend(parent, n, refNode)
		}
		if n.Equal(last) {
			return
		}
		n = next
	}
}

func (r *mountedForRow) removeDOM() {
	if !jsNil(r.mark) {
		r.moveRange(js.Undefined(), js.Undefined(), true)
		r.mark = js.Undefined()
		r.nodes = nil
		r.rootEl = js.Undefined()
		return
	}
	if len(r.nodes) > 0 {
		for i := len(r.nodes) - 1; i >= 0; i-- {
			n := r.nodes[i]
			if !jsNil(n) {
				p := n.Get("parentNode")
				if !jsNil(p) {
					p.Call("removeChild", n)
				}
			}
		}
		r.nodes = nil
		r.rootEl = js.Undefined()
		return
	}
	if r.batch != nil && r.batch.id != 0 && r.batch.rt != nil && r.batch.rt.domBridge.enabled {
		count := r.elemEnd - r.rootElemIdx
		if count < 1 {
			count = 1
		}
		r.batch.rt.domBridge.removeRow.Invoke(r.batch.id, r.rootElemIdx, count)
		r.rootEl = js.Undefined()
		return
	}
	el := r.ensureRootEl()
	if !jsNil(el) {
		p := el.Get("parentNode")
		if !jsNil(p) {
			p.Call("removeChild", el)
		}
	}
	r.rootEl = js.Undefined()
}

func (r *mountedForRow) insertBefore(parent, refNode js.Value) {
	if !jsNil(r.mark) {
		r.moveRange(parent, refNode, false)
		return
	}
	if len(r.nodes) > 0 {
		for i := 0; i < len(r.nodes); i++ {
			insertBeforeOrAppend(parent, r.nodes[i], refNode)
		}
		return
	}
	el := r.ensureRootEl()
	if !jsNil(el) {
		insertBeforeOrAppend(parent, el, refNode)
	}
}

func (r *mountedForRow) handle() view.ElementHandle {
	el := r.contentFirst()
	if jsNil(el) {
		return nil
	}
	return wasmel.New(el)
}

func (r *mountedForRow) releaseBatch(clearSlots bool) {
	if r.batch != nil {
		r.batch.refs--
		if r.batch.refs <= 0 {
			r.batch.free()
		} else if clearSlots && !jsNil(r.batch.els) && r.rootElemIdx >= 0 {
			end := r.elemEnd
			if end <= r.rootElemIdx {
				end = r.rootElemIdx + 1
			}
			for k := int(r.rootElemIdx); k < int(end); k++ {
				r.batch.els.SetIndex(k, js.Null())
			}
		}
		r.batch = nil
	}
	r.rootEl = js.Undefined()
}

type forRowSlice []view.ForRow

func (s forRowSlice) Len() int { return len(s) }
func (s forRowSlice) Key(i int) string {
	return s[i].Key
}
func (s forRowSlice) Render(i int, rowCtx context.Context) view.Node {
	if s[i].Render == nil {
		return nil
	}
	return s[i].Render(rowCtx)
}

type forCursorIndexed struct {
	base    view.ForCursor
	indices []int
	keys    []string
}

func (s forCursorIndexed) Len() int { return len(s.indices) }
func (s forCursorIndexed) Key(i int) string {
	return s.keys[s.indices[i]]
}
func (s forCursorIndexed) Render(i int, rowCtx context.Context) view.Node {
	return s.base.Render(s.indices[i], rowCtx)
}

func mountFor(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ForNode, soleChild bool) mountedRange {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	r := mountForBuild(ctx, rt, parent, beforeNode, n, soleChild)
	ok = true
	return r
}

func mountForBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ForNode, soleChild bool) mountedRange {
	if n == nil || (n.Rows == nil && n.RowsFast == nil) {
		return mountedRange{}
	}
	inSVG := rt.inSVG
	var endMarker js.Value
	if !soleChild {
		endMarker = rt.js.newComment("/$f")
		insertBeforeOrAppend(parent, endMarker, beforeNode)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var rowsOwner *rx.Owner
	var rows []*mountedForRow

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			for _, r := range rows {
				if rowsOwner == nil && r.owner != nil {
					r.owner.Dispose()
				}
				if !soleChild {
					r.removeDOM()
				}
				r.releaseBatch(false)
			}
			rows = nil
			rowsOwner = nil
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		curParent := parent
		if !soleChild {
			if p := endMarker.Get("parentNode"); !jsNil(p) {
				curParent = p
			}
		}
		defer rt.enterSVG(inSVG)()
		rows = reconcileForWithRowsOwner(ctx, rt, parentOwner, &rowsOwner, curParent, endMarker, soleChild, n, rows, next)
	})

	if soleChild {
		return mountedRange{}
	}
	return mountedRange{nodes: []js.Value{endMarker}}
}

func ensureRowsOwner(parentOwner *rx.Owner, rowsOwner **rx.Owner) *rx.Owner {
	if rowsOwner == nil {
		return parentOwner
	}
	if *rowsOwner == nil && parentOwner != nil {
		*rowsOwner = parentOwner.NewChild()
	}
	if *rowsOwner != nil {
		return *rowsOwner
	}
	return parentOwner
}

func bulkClearForRows(rt *wasmRuntime, parent js.Value, prev []*mountedForRow, rowsOwner **rx.Owner) {
	hasGroupOwner := rowsOwner != nil && *rowsOwner != nil
	if hasGroupOwner {
		(*rowsOwner).Dispose()
		*rowsOwner = nil
	}
	if rt.domBridge.enabled {
		var firstBatchID int32
		var firstBatchFreed bool
		if len(prev) > 0 && prev[0].batch != nil && prev[0].batch.id != 0 {
			firstBatchID = prev[0].batch.id
		}
		for _, r := range prev {
			if !hasGroupOwner && r.owner != nil {
				r.owner.Dispose()
			}
			if r.batch != nil {
				r.batch.refs--
				if r.batch.refs <= 0 {
					if r.batch.id != 0 && r.batch.id == firstBatchID {
						r.batch.id = 0
						firstBatchFreed = true
					} else {
						r.batch.free()
					}
				}
				r.batch = nil
			}
			r.rootEl = js.Undefined()
		}
		if !firstBatchFreed {
			firstBatchID = 0
		}
		rt.domBridge.clearParent.Invoke(parent, firstBatchID)
		return
	}
	for _, r := range prev {
		if !hasGroupOwner && r.owner != nil {
			r.owner.Dispose()
		}
		r.releaseBatch(false)
	}
	parent.Set("textContent", "")
}

func reconcileFor(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	prev []*mountedForRow,
	next view.ForCursor,
) []*mountedForRow {
	return reconcileForWithRowsOwner(ctx, rt, parentOwner, nil, parent, endMarker, soleChild, fn, prev, next)
}
