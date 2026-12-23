//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func reconcileForWithRowsOwner(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	rowsOwner **rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	prev []*mountedForRow,
	next view.ForCursor,
) []*mountedForRow {
	nextLen := 0
	if next != nil {
		nextLen = next.Len()
	}

	// Fast Path 1: Bulk Clear.
	if nextLen == 0 {
		if len(prev) == 0 {
			return nil
		}
		if fn.BeforeReorder != nil {
			fn.BeforeReorder()
		}
		if soleChild && fn.OnRowExit == nil {
			bulkClearForRows(rt, parent, prev, rowsOwner)
		} else {
			for _, r := range prev {
				removeForRow(fn, r)
			}
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return nil
	}

	// Fast Path 2a: Initial Mount (prev empty).
	if len(prev) == 0 {
		if fn.BeforeReorder != nil {
			fn.BeforeReorder()
		}
		rowParent := ensureRowsOwner(parentOwner, rowsOwner)
		created := createForRows(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, 0, nextLen, nil, nil)
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return created
	}

	// Fast Path 3a: Bulk Append (all prev keys match prefix of next).
	if nextLen > len(prev) {
		isPrefix := true
		for i := range prev {
			if prev[i].key != next.Key(i) {
				isPrefix = false
				break
			}
		}
		if isPrefix {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			oldLen := len(prev)
			var out []*mountedForRow
			if cap(prev) >= nextLen {
				out = prev[:nextLen]
			} else {
				out = make([]*mountedForRow, nextLen)
				copy(out, prev)
			}
			rowParent := ensureRowsOwner(parentOwner, rowsOwner)
			createForRows(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, oldLen, nextLen-oldLen, nil, out[oldLen:])
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return out
		}
	}

	// Fast Path 3b: Prefix Shrink (all next keys match prefix of prev).
	if nextLen < len(prev) {
		isPrefix := true
		for i := 0; i < nextLen; i++ {
			if prev[i].key != next.Key(i) {
				isPrefix = false
				break
			}
		}
		if isPrefix {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			useQueued := fn.OnRowExit == nil && rt.domBridge.enabled
			queuedAny := false
			for i := nextLen; i < len(prev); i++ {
				if useQueued && queueRemoveForRow(rt, prev[i]) {
					queuedAny = true
				} else {
					removeForRow(fn, prev[i])
				}
				prev[i] = nil
			}
			if queuedAny && fn.AfterReorder != nil {
				rt.flushDOMOps()
			}
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev[:nextLen]
		}
	}

	// Fast Path 3c: Same-length no-op or 2-Row Swap (zero map/LIS allocations).
	if nextLen == len(prev) {
		mismatchA, mismatchB := -1, -1
		var keyA, keyB string
		mismatches := 0
		for i := range prev {
			nk := next.Key(i)
			if prev[i].key != nk {
				mismatches++
				if mismatches == 1 {
					mismatchA = i
					keyA = nk
				} else if mismatches == 2 {
					mismatchB = i
					keyB = nk
				} else {
					break
				}
			}
		}
		if mismatches == 0 {
			return prev
		}
		if mismatches == 2 && prev[mismatchA].key == keyB && prev[mismatchB].key == keyA {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			ra := prev[mismatchA]
			rb := prev[mismatchB]
			if rt.domBridge.enabled &&
				len(ra.nodes) == 0 && len(rb.nodes) == 0 &&
				ra.batch != nil && ra.batch.id != 0 &&
				rb.batch != nil && rb.batch.id != 0 {
				rt.domBridge.swapRows.Invoke(ra.batch.id, ra.rootElemIdx, rb.batch.id, rb.rootElemIdx)
			} else if mismatchB == mismatchA+1 {
				if refA := ra.firstNode(); !jsNil(refA) {
					rb.insertBefore(parent, refA)
				}
			} else {
				findRefAfter := func(start int) js.Value {
					for k := start; k < len(prev); k++ {
						if first := prev[k].firstNode(); !jsNil(first) {
							return first
						}
					}
					if !soleChild {
						return endMarker
					}
					return js.Null()
				}
				refA := findRefAfter(mismatchA + 1)
				refB := findRefAfter(mismatchB + 1)
				rb.insertBefore(parent, refA)
				ra.insertBefore(parent, refB)
			}
			prev[mismatchA], prev[mismatchB] = rb, ra
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev
		}
	}

	// Fast Path 3d: Single-Row Remove (zero map/LIS allocations).
	if nextLen == len(prev)-1 {
		idx := 0
		for idx < nextLen && prev[idx].key == next.Key(idx) {
			idx++
		}
		match := true
		for j := idx; j < nextLen; j++ {
			if prev[j+1].key != next.Key(j) {
				match = false
				break
			}
		}
		if match {
			if fn.BeforeReorder != nil {
				fn.BeforeReorder()
			}
			if fn.OnRowExit == nil && rt.domBridge.enabled && queueRemoveForRow(rt, prev[idx]) {
				if fn.AfterReorder != nil {
					rt.flushDOMOps()
				}
			} else {
				removeForRow(fn, prev[idx])
			}
			copy(prev[idx:], prev[idx+1:])
			prev[len(prev)-1] = nil
			if fn.AfterReorder != nil {
				fn.AfterReorder()
			}
			return prev[:nextLen]
		}
	}

	// Map old rows by key for overlap detection & LIS reconciliation.
	oldByKey := make(map[string]int, len(prev))
	for i, r := range prev {
		oldByKey[r.key] = i
	}

	nextKeys := make([]string, nextLen)
	overlap := 0
	for i := 0; i < nextLen; i++ {
		k := next.Key(i)
		nextKeys[i] = k
		if _, ok := oldByKey[k]; ok {
			overlap++
		}
	}

	// Fast Path 2b: Bulk Replace (0 overlapping keys).
	if overlap == 0 && fn.OnRowExit == nil && fn.BeforeReorder == nil {
		oldByKey = nil
		if soleChild {
			bulkClearForRows(rt, parent, prev, rowsOwner)
		} else {
			hadGroup := rowsOwner != nil && *rowsOwner != nil
			if hadGroup {
				(*rowsOwner).Dispose()
				*rowsOwner = nil
			}
			for _, r := range prev {
				if !hadGroup && r.owner != nil {
					r.owner.Dispose()
				}
				r.removeDOM()
				r.releaseBatch(false)
			}
		}
		rowParent := ensureRowsOwner(parentOwner, rowsOwner)
		created := createForRows(ctx, rt, rowParent, parent, endMarker, soleChild, fn, next, 0, nextLen, nextKeys, nil)
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return created
	}

	// Fast Path 4: General Update / Filter / Swap / Remove with LIS minimal moves.
	if fn.BeforeReorder != nil {
		fn.BeforeReorder()
	}

	// Identify which old indices survive and whether they are already in order.
	surviving := make([]bool, len(prev))
	newIndices := make([]int, 0, nextLen-overlap)
	nextRows := make([]*mountedForRow, nextLen)
	oldIdxPerNext := make([]int, nextLen)
	allInOrder := true
	lastOldIdx := -1

	for i := 0; i < nextLen; i++ {
		if oldIdx, ok := oldByKey[nextKeys[i]]; ok && !surviving[oldIdx] {
			surviving[oldIdx] = true
			nextRows[i] = prev[oldIdx]
			oldIdxPerNext[i] = oldIdx
			if oldIdx < lastOldIdx {
				allInOrder = false
			}
			lastOldIdx = oldIdx
		} else {
			oldIdxPerNext[i] = -1
			newIndices = append(newIndices, i)
		}
	}

	// Remove deleted rows before reordering.
	useQueued := fn.OnRowExit == nil && rt.domBridge.enabled
	queuedAny := false
	for i, r := range prev {
		if !surviving[i] {
			if useQueued && queueRemoveForRow(rt, r) {
				queuedAny = true
			} else {
				removeForRow(fn, r)
			}
		}
	}

	// Pure filter fast path: zero new rows and all surviving rows already in DOM order.
	if len(newIndices) == 0 && allInOrder {
		if queuedAny && fn.AfterReorder != nil {
			rt.flushDOMOps()
		}
		if fn.AfterReorder != nil {
			fn.AfterReorder()
		}
		return nextRows
	}

	if queuedAny {
		rt.flushDOMOps()
	}

	placeForRows(ctx, rt, ensureRowsOwner(parentOwner, rowsOwner), parent, endMarker, soleChild, fn, next, nextKeys, nextRows, newIndices, oldIdxPerNext)

	if fn.AfterReorder != nil {
		fn.AfterReorder()
	}
	return nextRows
}

// placeForRows creates the rows at newIndices and moves every row of nextRows
// into place. The new rows are built outside the page and inserted one by one,
// so the attach gate stays closed until the last one is in.
func placeForRows(
	ctx context.Context,
	rt *wasmRuntime,
	rowParent *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	next view.ForCursor,
	nextKeys []string,
	nextRows []*mountedForRow,
	newIndices []int,
	oldIdxPerNext []int,
) {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()

	// Batch-create any newly inserted rows without committing yet.
	var postMount []func()
	if len(newIndices) > 0 {
		sub := forCursorIndexed{base: next, indices: newIndices, keys: nextKeys}
		var created []*mountedForRow
		created, postMount = batchCreateForRowsRange(ctx, rt, rowParent, parent, endMarker, soleChild, fn, sub, 0, len(newIndices), nil, nil, false)
		for k, idx := range newIndices {
			nextRows[idx] = created[k]
		}
	}

	// Compute LIS on surviving old indices.
	inLIS := computeLISFlags(oldIdxPerNext)

	// Walk backwards from end to start, issuing minimal insertBefore calls.
	nextSibling := endMarker
	if soleChild {
		nextSibling = js.Null()
	}
	for i := len(nextRows) - 1; i >= 0; i-- {
		r := nextRows[i]
		if oldIdxPerNext[i] == -1 {
			r.insertBefore(parent, nextSibling)
			if fn.OnRowMount != nil {
				rt.afterAttach(func() { fn.OnRowMount(r.key, r.handle()) })
			}
			if first := r.firstNode(); !jsNil(first) {
				nextSibling = first
			}
			continue
		}
		if !inLIS[i] {
			r.insertBefore(parent, nextSibling)
		}
		if first := r.firstNode(); !jsNil(first) {
			nextSibling = first
		}
	}

	for _, pm := range postMount {
		rt.afterAttach(pm)
	}
	ok = true
}

func queueRemoveForRow(rt *wasmRuntime, r *mountedForRow) bool {
	if r == nil || r.exiting {
		return false
	}
	if len(r.nodes) == 0 && r.batch != nil && r.batch.id != 0 && rt.domBridge.enabled {
		bid := r.batch.id
		if r.owner != nil {
			r.owner.Dispose()
		}
		cnt := r.elemEnd - r.rootElemIdx
		if cnt < 1 {
			cnt = 1
		}
		rt.domBridge.appendOpRecord(opRemoveEl, bid, r.rootElemIdx, cnt, 0)
		r.rootEl = js.Undefined()
		r.batch.refs--
		if r.batch.refs <= 0 {
			rt.domBridge.queueOpRaw(opFreeBatch, bid, 0)
			r.batch.els = js.Undefined()
			r.batch.id = 0
		}
		r.batch = nil
		return true
	}
	return false
}

func removeForRow(fn *view.ForNode, r *mountedForRow) {
	if r == nil || r.exiting {
		return
	}
	if fn.OnRowExit != nil {
		h := r.handle()
		if h != nil {
			r.exiting = true
			handled := fn.OnRowExit(r.key, h, func() {
				if r.owner != nil {
					r.owner.Dispose()
				}
				r.removeDOM()
				r.releaseBatch(true)
			})
			if handled {
				return
			}
			r.exiting = false
		}
	}
	if r.owner != nil {
		r.owner.Dispose()
	}
	r.removeDOM()
	r.releaseBatch(true)
}

// createForRows builds n rows from start and inserts them before endMarker. Rows
// are assembled in a detached tree, so mount hooks wait at the attach gate until
// the rows are in the page, on a live update as on the first mount.
func createForRows(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	specs view.ForCursor,
	start int,
	n int,
	preKeys []string,
	dst []*mountedForRow,
) []*mountedForRow {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	rows, postMount := batchCreateForRowsRange(ctx, rt, parentOwner, parent, endMarker, soleChild, fn, specs, start, n, preKeys, dst, true)
	for _, pm := range postMount {
		rt.afterAttach(pm)
	}
	ok = true
	return rows
}

func batchCreateForRowsRange(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent js.Value,
	endMarker js.Value,
	soleChild bool,
	fn *view.ForNode,
	specs view.ForCursor,
	start int,
	n int,
	preKeys []string,
	dst []*mountedForRow,
	commitToParent bool,
) ([]*mountedForRow, []func()) {
	out := dst
	if out == nil {
		out = make([]*mountedForRow, n)
	}
	if n == 0 || specs == nil {
		return out, nil
	}
	if devhook.Enabled && n >= 20 {
		startMs := devhook.NowMs()
		defer func() {
			devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(n)+" rows")
		}()
	}
	rowSlab := make([]mountedForRow, n)

	if rt.js.canUseTemplateHTML && !rt.inSVG {
		b := rt.getHTMLBuf()
		b.grow(n * 256)
		batch := &domBatch{rt: rt, refs: n}
		st := &serializeState{
			rt:           rt,
			b:            b,
			batch:        batch,
			batchManaged: true,
			slabHint:     n,
			needEls:      fn.OnRowMount != nil,
		}
		allSingleElem := true
		owners := rxinternal.NewChildOwners(parentOwner, n).([]rx.Owner)

		// Stream row-by-row: render and serialize each row immediately so temporary
		// *view.ElementNode trees die right away instead of pinning N trees live in GC.
		for i := 0; i < n; i++ {
			st.captureStatic = i < 8
			ro := &owners[i]
			rCtx := rx.WithOwner(ctx, ro)
			rNode := specs.Render(start+i, rCtx)
			elNode, ok := rNode.(*view.ElementNode)
			if !ok || !canFastMountElement(rt, elNode) {
				allSingleElem = false
				break
			}
			row := &rowSlab[i]
			if preKeys != nil {
				row.key = preKeys[i]
			} else {
				row.key = specs.Key(start + i)
			}
			row.owner = ro
			row.batch = batch
			row.rootElemIdx = int32(st.serializeElement(rCtx, ro, elNode, false))
			row.elemEnd = int32(st.elemCount)
			out[i] = row
		}
		st.captureStatic = false

		if allSingleElem {
			htmlStr := b.unsafeString()
			mountedOK := false
			var frag js.Value
			if rt.domBridge.enabled {
				var targetParent, targetBefore js.Value
				if commitToParent {
					targetParent = parent
					if !soleChild {
						targetBefore = endMarker
					}
				}
				var batchID int
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					batchID = rt.domBridge.mountHTML.Invoke(targetParent, targetBefore, htmlStr, st.needEls, !st.needEls).Int()
				}()
				rt.putHTMLBuf(b)
				if ok {
					batch.id = int32(batchID)
					mountedOK = true
				}
			} else {
				tpl := rt.js.newElement("template")
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					setTemplateHTMLCached(rt.js, tpl, htmlStr)
				}()
				rt.putHTMLBuf(b)
				if ok {
					frag = tpl.Get("content")
					if st.needEls {
						batch.els = rt.js.arrayObj.Call("from", frag.Call("querySelectorAll", "*"))
					} else {
						batch.els = rt.js.arrayObj.Call("from", frag.Get("children"))
					}
					mountedOK = true
				}
			}

			if mountedOK {
				if !st.needEls {
					for i := range rowSlab {
						rowSlab[i].rootElemIdx = int32(i)
						rowSlab[i].elemEnd = int32(i + 1)
					}
				}
				st.applyInitCSSProps()
				st.resolveEager()
				if commitToParent {
					if !jsNil(frag) {
						if soleChild {
							parent.Call("appendChild", frag)
						} else {
							insertBeforeOrAppend(parent, frag, endMarker)
						}
					}
					rt.afterAttach(func() {
						st.runPostMount()
						if fn.OnRowMount != nil {
							for _, r := range out {
								fn.OnRowMount(r.key, r.handle())
							}
						}
					})
					return out, nil
				}
				for _, r := range out {
					r.ensureRootEl()
				}
				pm := st.postMount
				st.postMount = nil
				return out, pm
			}
			batch.aborted = true
			rt.js.canUseTemplateHTML = false
		} else {
			rt.putHTMLBuf(b)
		}

		// Partial owners created before fallback must be cleaned up.
		for i := range owners {
			owners[i].Dispose()
		}
		for i := range rowSlab {
			rowSlab[i] = mountedForRow{}
		}
	}

	// Direct DOM fallback per row.
	for i := 0; i < n; i++ {
		ro := parentOwner.NewChild()
		rCtx := rx.WithOwner(ctx, ro)
		rNode := specs.Render(start+i, rCtx)
		var targetParent js.Value
		var targetBefore js.Value
		if commitToParent {
			targetParent = parent
			if !soleChild {
				targetBefore = endMarker
			}
		} else {
			targetParent = rt.js.createDocFrag.Invoke()
		}
		// A row that is not a single element gets a start mark, so its whole
		// range can be moved and removed (see moveRange).
		var mark js.Value
		if _, single := rNode.(*view.ElementNode); !single {
			mark = rt.js.newComment("$fr")
			insertBeforeOrAppend(targetParent, mark, targetBefore)
		}
		mr, _ := mountNode(rCtx, rt, targetParent, targetBefore, rNode)
		key := ""
		if preKeys != nil {
			key = preKeys[i]
		} else {
			key = specs.Key(start + i)
		}
		rowSlab[i] = mountedForRow{
			key:   key,
			owner: ro,
			nodes: mr.nodes,
			mark:  mark,
		}
		r := &rowSlab[i]
		if commitToParent && fn.OnRowMount != nil {
			rt.afterAttach(func() { fn.OnRowMount(r.key, r.handle()) })
		}
		out[i] = r
	}
	return out, nil
}

// computeLISFlags returns a boolean slice marking indices in oldIdxPerNext that
// belong to the Longest Increasing Subsequence of surviving old indices.
func computeLISFlags(oldIdxPerNext []int) []bool {
	n := len(oldIdxPerNext)
	inLIS := make([]bool, n)
	if n == 0 {
		return inLIS
	}

	tails := make([]int, 0, n)
	tailPos := make([]int, 0, n)
	prevPos := make([]int, n)
	for i := range prevPos {
		prevPos[i] = -1
	}

	for i, val := range oldIdxPerNext {
		if val < 0 {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			mid := (lo + hi) >> 1
			if tails[mid] < val {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if lo > 0 {
			prevPos[i] = tailPos[lo-1]
		}
		if lo == len(tails) {
			tails = append(tails, val)
			tailPos = append(tailPos, i)
		} else {
			tails[lo] = val
			tailPos[lo] = i
		}
	}

	if len(tailPos) > 0 {
		for k := tailPos[len(tailPos)-1]; k >= 0; k = prevPos[k] {
			inLIS[k] = true
		}
	}
	return inLIS
}
