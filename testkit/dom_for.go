//go:build !js || !wasm

package testkit

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type forRowState struct {
	key    string
	owner  *rx.Owner
	anchor *domNode
}

// forReconciler keeps the keyed row state shared by mountFor and hydrateFor so
// both reconcile reactive list updates identically to the real client: rows
// whose key is unchanged keep their owner and DOM nodes.
type forReconciler struct {
	d           *TestDOM
	ctx         context.Context
	parentOwner *rx.Owner
	n           *view.ForNode
	active      []*forRowState
}

func newForReconciler(d *TestDOM, ctx context.Context, n *view.ForNode) *forReconciler {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	return &forReconciler{d: d, ctx: ctx, parentOwner: parentOwner, n: n}
}

// reconcile diffs rows against the active rows, disposing rows that left,
// mounting rows that are new, and handing the ordered row anchors to commit.
// A key that appears more than once (duplicate keys, or distinct keys whose
// KeyString collides) is matched positionally; every previously active row
// that is not reused is disposed so no row owner is leaked.
func (fr *forReconciler) reconcile(rows []view.ForRow, commit func(children []*domNode)) {
	d, n := fr.d, fr.n

	oldByKey := make(map[string][]*forRowState, len(fr.active))
	for _, r := range fr.active {
		oldByKey[r.key] = append(oldByKey[r.key], r)
	}
	reused := make([]*forRowState, len(rows))
	kept := make(map[*forRowState]struct{}, len(rows))
	for i, row := range rows {
		queue := oldByKey[row.Key]
		if len(queue) == 0 {
			continue
		}
		reused[i] = queue[0]
		oldByKey[row.Key] = queue[1:]
		kept[reused[i]] = struct{}{}
	}

	// Dispose removed rows.
	for _, oldRow := range fr.active {
		if _, keep := kept[oldRow]; keep {
			continue
		}
		removeRow := func(row *forRowState) func() {
			return func() {
				row.owner.Dispose()
			}
		}(oldRow)
		if n.OnRowExit != nil {
			var firstEl *headlessHandle
			d.mu.RLock()
			for _, c := range oldRow.anchor.children {
				if c.kind == kindElement {
					firstEl = c.handle
					break
				}
			}
			d.mu.RUnlock()
			if !n.OnRowExit(oldRow.key, firstEl, removeRow) {
				removeRow()
			}
		} else {
			removeRow()
		}
	}

	if n.BeforeReorder != nil {
		n.BeforeReorder()
	}

	nextActive := make([]*forRowState, 0, len(rows))
	nextChildren := make([]*domNode, 0, len(rows))
	type mountedNew struct {
		key    string
		handle *headlessHandle
	}
	var newlyMounted []mountedNew

	for i, row := range rows {
		if existing := reused[i]; existing != nil {
			nextActive = append(nextActive, existing)
			nextChildren = append(nextChildren, existing.anchor)
			continue
		}

		var rowOwner *rx.Owner
		var rowCtx context.Context
		if fr.parentOwner != nil {
			rowOwner = fr.parentOwner.NewChild()
			rowCtx = rx.WithOwner(fr.ctx, rowOwner)
		} else {
			rowCtx, rowOwner = rx.NewRootContext(fr.ctx)
		}
		rowAnchor := newAnchorNode()
		if row.Render != nil {
			d.mountNode(rowCtx, rowAnchor, row.Render(rowCtx))
		}
		rs := &forRowState{
			key:    row.Key,
			owner:  rowOwner,
			anchor: rowAnchor,
		}
		nextActive = append(nextActive, rs)
		nextChildren = append(nextChildren, rowAnchor)

		if n.OnRowMount != nil {
			d.mu.RLock()
			for _, c := range rowAnchor.children {
				if c.kind == kindElement {
					newlyMounted = append(newlyMounted, mountedNew{key: row.Key, handle: c.handle})
					break
				}
			}
			d.mu.RUnlock()
		}
	}

	fr.active = nextActive
	commit(nextChildren)

	if n.AfterReorder != nil {
		n.AfterReorder()
	}
	for _, m := range newlyMounted {
		n.OnRowMount(m.key, m.handle)
	}
}

func (d *TestDOM) mountFor(ctx context.Context, parent *domNode, n *view.ForNode) {
	container := newAnchorNode()
	d.appendChild(parent, container)
	rec := newForReconciler(d, ctx, n)

	rx.WatchSync(ctx, func(t *rx.Track) {
		var rows []view.ForRow
		if n.Rows != nil {
			rows = n.Rows(t)
		}
		rec.reconcile(rows, func(children []*domNode) {
			d.moveChildren(container, children)
		})
	})
}
