//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (sc *scopeCursor) hydrateCond(ctx context.Context, n *view.CondNode, isLast bool) error {
	scope := sc.nextScope()
	openC, closeC, ok := sc.findMarkerPair(scope, scope, isLast)
	if !ok {
		return newHydrateMismatch(scope, "cond-markers", "missing", "missing CondNode markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hydrated    bool
		lastCond    bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			removeBetweenMarkers(openC, closeC)
		})
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		next := false
		if n.When != nil {
			next = n.When(t)
		}
		var renderFn func(context.Context) view.Node
		if next {
			renderFn = n.Then
		} else {
			renderFn = n.Otherwise
		}
		if !hydrated {
			hydrated = true
			lastCond = next
			if renderFn == nil {
				return
			}
			branchOwner = parentOwner.NewChild()
			branchCtx := rx.WithOwner(ctx, branchOwner)
			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			if err := sub.hydrateNode(branchCtx, renderFn(branchCtx), true); err != nil {
				branchOwner, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, branchOwner, openC, closeC, scope, err, renderFn)
			}
			return
		}

		if next == lastCond {
			return
		}
		lastCond = next
		if branchOwner != nil {
			branchOwner.Dispose()
			branchOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		if renderFn == nil {
			return
		}
		branchOwner = parentOwner.NewChild()
		branchCtx := rx.WithOwner(ctx, branchOwner)
		_, _ = mountNodeInParent(branchCtx, sc.rt, closeC.Get("parentNode"), closeC, renderFn(branchCtx))
	})

	return nil
}

func (sc *scopeCursor) findOutletMarkerPair() (openC, closeC js.Value, ok bool) {
	start := sc.cur
	if !sc.cursorValid || jsNil(start) {
		if !jsNil(sc.parentEl) {
			start = sc.parentEl.Get("firstChild")
		}
	}
	depth := 0
	for cur := start; !jsNil(cur); cur = cur.Get("nextSibling") {
		if jsInt(cur.Get("nodeType")) != 8 {
			continue
		}
		txt := cur.Get("nodeValue").String()
		if txt == "$o" {
			if depth == 0 {
				openC = cur
			}
			depth++
			continue
		}
		if txt == "/$o" && depth > 0 {
			depth--
			if depth == 0 {
				sc.cur = cur.Get("nextSibling")
				sc.cursorValid = !jsNil(sc.cur)
				return openC, cur, true
			}
		}
	}
	return js.Undefined(), js.Undefined(), false
}

func (sc *scopeCursor) hydrateSwitch(ctx context.Context, n *view.SwitchNode, isLast bool) error {
	if n.Eval == nil {
		return nil
	}
	var (
		scope         string
		openC, closeC js.Value
		ok            bool
	)
	if n.Outlet {
		openC, closeC, ok = sc.findOutletMarkerPair()
		if !ok {
			return newHydrateMismatch("o", "switch-markers", "missing", "missing layout outlet markers")
		}
	} else {
		scope = sc.nextScope()
		openC, closeC, ok = sc.findMarkerPair(scope, scope, isLast)
		if !ok {
			return newHydrateMismatch(scope, "switch-markers", "missing", "missing SwitchNode markers at scope "+scope)
		}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hydrated    bool
		lastIdx     = -2
	)

	if parentOwner != nil {
		if n.Outlet && n.OnOutletMount != nil {
			if cleanup := n.OnOutletMount(); cleanup != nil {
				parentOwner.OnCleanup(cleanup)
			}
		}
		parentOwner.OnCleanup(func() {
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			removeBetweenMarkers(openC, closeC)
		})
	} else if n.Outlet && n.OnOutletMount != nil {
		_ = n.OnOutletMount()
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		idx, renderFn := n.Eval(t)
		if !hydrated {
			hydrated = true
			lastIdx = idx
			if renderFn == nil {
				return
			}
			branchOwner = parentOwner.NewChild()
			branchCtx := rx.WithOwner(ctx, branchOwner)
			if n.Outlet && n.OutletBranchContext != nil {
				branchCtx = n.OutletBranchContext(branchCtx)
			}
			var sub *scopeCursor
			if n.Outlet {
				sub = sc.forkWithCursor(sc.scopePrefix, sc.parentEl, openC.Get("nextSibling"))
				sub.nextChildIdx = sc.nextChildIdx
				sub.nextPortalID = sc.nextPortalID
				sub.nextAwaitIdx = sc.nextAwaitIdx
			} else {
				sub = sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			}
			if err := sub.hydrateNode(branchCtx, renderFn(branchCtx), true); err != nil {
				branchOwner, _ = hydrateFallbackRemount(branchCtx, sc.rt, parentOwner, branchOwner, openC, closeC, scope, err, renderFn)
			}
			if n.Outlet {
				sc.nextChildIdx = sub.nextChildIdx
				sc.nextPortalID = sub.nextPortalID
				sc.nextAwaitIdx = sub.nextAwaitIdx
			}
			return
		}

		if idx == lastIdx {
			return
		}
		lastIdx = idx
		if branchOwner != nil {
			branchOwner.Dispose()
			branchOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		if renderFn == nil {
			return
		}
		branchOwner = parentOwner.NewChild()
		branchCtx := rx.WithOwner(ctx, branchOwner)
		if n.Outlet && n.OutletBranchContext != nil {
			branchCtx = n.OutletBranchContext(branchCtx)
		}
		_, _ = mountNodeInParent(branchCtx, sc.rt, closeC.Get("parentNode"), closeC, renderFn(branchCtx))
	})

	return nil
}

func (sc *scopeCursor) hydrateFor(ctx context.Context, n *view.ForNode, isLast bool) error {
	if n.Rows == nil && n.RowsFast == nil {
		return nil
	}
	scope := sc.nextScope()
	openC, closeC, ok := sc.findMarkerPair(scope, scope, isLast)
	if !ok {
		return newHydrateMismatch(scope, "for-markers", "missing", "missing ForNode markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	parentEl := sc.parentEl
	var (
		rows                []*mountedForRow
		hydrated            bool
		needTrimRowComments bool
		pendingChunks       *forChunkState
		svgKnown, inSVG     bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if pendingChunks != nil {
				pendingChunks.cancel()
				pendingChunks = nil
			}
			for _, r := range rows {
				if r == nil {
					continue
				}
				if r.owner != nil {
					r.owner.Dispose()
				}
				r.releaseBatch(false)
			}
			rows = nil
		})
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		p := parentEl
		if jsNil(p) {
			p = closeC.Get("parentNode")
		}
		if !hydrated {
			hydrated = true
			if batched, ok := tryHydrateForBatch(ctx, sc, parentOwner, p, openC, closeC, scope, n, next); ok {
				rows = batched
				needTrimRowComments = len(rows) > 0
				return
			}
			var chunkState *forChunkState
			rows, chunkState = hydrateForInitialRowsChunked(ctx, sc, parentOwner, p, openC, closeC, scope, n, next)
			pendingChunks = chunkState
			return
		}
		if pendingChunks != nil {
			// A reactive update arrived before chunked tail hydration finished.
			// Cancel timer and bind any remaining rows synchronously so reconcileFor
			// sees a complete, consistent rows slice.
			cs := pendingChunks
			pendingChunks = nil
			if rebuilt, replaced := cs.flush(); replaced {
				rows = rebuilt
			}
		}
		if needTrimRowComments {
			needTrimRowComments = false
			trimForRowComments(p, openC, closeC)
		}
		if !svgKnown {
			svgKnown = true
			inSVG = isSVGParent(p)
		}
		defer sc.rt.enterSVG(inSVG)()
		rows = reconcileFor(ctx, sc.rt, parentOwner, p, closeC, false, n, rows, next)
	})

	return nil
}

func tryHydrateForBatch(
	ctx context.Context,
	sc *scopeCursor,
	parentOwner *rx.Owner,
	parent js.Value,
	openC js.Value,
	closeC js.Value,
	scope string,
	fn *view.ForNode,
	specs view.ForCursor,
) ([]*mountedForRow, bool) {
	if sc.inRawText || specs == nil {
		return nil, false
	}
	rowCount := specs.Len()
	if rowCount == 0 {
		return nil, false
	}
	if jsNil(parent) {
		return nil, false
	}
	// Require sole-child ForNode inside parent so parent.children maps 1:1 to rows.
	if !openC.Equal(parent.Get("firstChild")) || !closeC.Equal(parent.Get("lastChild")) {
		return nil, false
	}

	els := sc.rt.js.arrayObj.Call("from", parent.Get("children"))
	if jsInt(els.Get("length")) != rowCount {
		return nil, false
	}

	html := jsString(parent.Get("innerHTML"))
	openMarker := "<!--$" + scope + "-->"
	closeMarker := "<!--/" + scope + "-->"
	if !strings.HasPrefix(html, openMarker) || !strings.HasSuffix(html, closeMarker) {
		return nil, false
	}
	pos := len(openMarker)
	endPos := len(html) - len(closeMarker)
	rowCloseMarker := "<!--/" + scope + ":K-->"
	rowOpenPrefix := "<!--$" + scope + ":K:"

	batch := &domBatch{
		rt:  sc.rt,
		els: els,
	}
	meta := &forHydrateMeta{
		rt:       sc.rt,
		batch:    batch,
		forScope: scope,
		keys:     make([]string, rowCount),
	}
	owners := rxinternal.NewChildOwners(parentOwner, rowCount).([]rx.Owner)
	rowSlab := make([]mountedForRow, rowCount)
	out := make([]*mountedForRow, rowCount)
	var postOps []func()
	if fn.OnRowMount != nil {
		postOps = make([]func(), 0, rowCount)
	}

	slabSize := rowCount
	if slabSize < 32 {
		slabSize = 32
	} else if slabSize > 512 {
		slabSize = 512
	}

	scanner := htmlRowScanner{
		sess:         sc.sess,
		meta:         meta,
		batch:        batch,
		html:         html,
		endPos:       endPos,
		rowPrefixBuf: make([]byte, 0, len(scope)+32),
		postOps:      &postOps,
		pathScratch:  make([]int32, 0, 4),
		slabSize:     slabSize,
	}

	rollback := func() ([]*mountedForRow, bool) {
		for j := 0; j < rowCount; j++ {
			(&owners[j]).Dispose()
		}
		batch.els = js.Undefined()
		return nil, false
	}

	for i := 0; i < rowCount; i++ {
		key := specs.Key(i)
		meta.keys[i] = key
		escKey := escapeQueryKey(key)
		needOpenLen := len(rowOpenPrefix) + len(escKey) + 3
		if pos+needOpenLen > endPos ||
			html[pos:pos+len(rowOpenPrefix)] != rowOpenPrefix ||
			html[pos+len(rowOpenPrefix):pos+len(rowOpenPrefix)+len(escKey)] != escKey ||
			html[pos+len(rowOpenPrefix)+len(escKey):pos+needOpenLen] != "-->" {
			return rollback()
		}
		pos += needOpenLen

		ro := &owners[i]
		rCtx := rx.WithOwner(ctx, ro)
		rNode := specs.Render(i, rCtx)
		elNode, ok := rNode.(*view.ElementNode)
		if !ok || elNode == nil || (!elNode.SafeTag && !isValidTagASCII(elNode.Tag)) {
			return rollback()
		}

		scanner.rowOwner = ro
		scanner.rowIdx = int32(i)
		scanner.pos = pos
		scanner.rowPrefixBuf = appendScopePrefix(scanner.rowPrefixBuf, scope, escKey)
		scanner.rowPrefix = unsafe.String(unsafe.SliceData(scanner.rowPrefixBuf), len(scanner.rowPrefixBuf))
		scanner.nextChildIdx = 0
		scanner.pathScratch = scanner.pathScratch[:0]

		if !scanner.scanElement(rCtx, elNode) {
			return rollback()
		}
		pos = scanner.pos
		if devhook.Enabled {
			retagOwnerDOM(elNode, els.Index(i))
		}

		if pos+len(rowCloseMarker) > endPos || html[pos:pos+len(rowCloseMarker)] != rowCloseMarker {
			return rollback()
		}
		pos += len(rowCloseMarker)

		rowSlab[i] = mountedForRow{
			key:         key,
			owner:       ro,
			batch:       batch,
			rootElemIdx: int32(i),
			elemEnd:     int32(i + 1),
		}
		out[i] = &rowSlab[i]

		if fn.OnRowMount != nil {
			k := key
			rowPtr := out[i]
			postOps = append(postOps, func() {
				fn.OnRowMount(k, rowPtr.handle())
			})
		}
	}

	if pos != endPos {
		return rollback()
	}

	batch.refs = rowCount
	for _, op := range postOps {
		op()
	}
	return out, true
}

//go:noinline
func trimForRowComments(parent, openC, closeC js.Value) {
	if jsNil(parent) {
		return
	}
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); {
		next := cur.Get("nextSibling")
		if jsInt(cur.Get("nodeType")) == 8 {
			parent.Call("removeChild", cur)
		}
		cur = next
	}
}

//go:noinline
func fallbackRebuildForRows(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent, openC, closeC js.Value,
	fn *view.ForNode,
	specs view.ForCursor,
	out []*mountedForRow,
	built int,
	rowScope, expected, actual, reason string,
) []*mountedForRow {
	for j := 0; j < built; j++ {
		if out[j] != nil && out[j].owner != nil {
			out[j].owner.Dispose()
		}
	}
	err := newHydrateMismatch(rowScope, expected, actual, reason)
	rt.reportError(ctx, err)
	reportWasmHydrationFallback(ctx, rt, rowScope, expected, actual, err)
	removeBetweenMarkers(openC, closeC)
	n := 0
	if specs != nil {
		n = specs.Len()
	}
	defer rt.enterParent(parent)()
	return createForRows(ctx, rt, parentOwner, parent, closeC, false, fn, specs, 0, n, nil, nil)
}
