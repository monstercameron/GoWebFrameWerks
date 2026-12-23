//go:build js && wasm

package app

import (
	"context"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const hydrateForChunkSize = 64

type forRowMarkerPair struct {
	open  js.Value
	close js.Value
	order int
}

// scanForRowMarkerPairs claims all direct-sibling <!--$<scope>:K:<key>--> ...
// <!--/<scope>:K--> pairs between openC and closeC in a single linear O(N) pass.
func scanForRowMarkerPairs(openC, closeC js.Value, scope string) map[string]forRowMarkerPair {
	openPrefix := "$" + scope + ":K:"
	closeText := "/" + scope + ":K"
	var pairs map[string]forRowMarkerPair
	var curScope string
	var curOpen js.Value
	order := 0

	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		if jsInt(cur.Get("nodeType")) != 8 {
			continue
		}
		text := jsString(cur.Get("data"))
		// Markers nested inside a row (conditionals, binds, nested lists) start
		// with openPrefix too; only the row's own close ends it, so they are
		// skipped while a row is open.
		if jsNil(curOpen) && strings.HasPrefix(text, openPrefix) {
			curScope = text[1:]
			curOpen = cur
			continue
		}
		if text == closeText && !jsNil(curOpen) {
			if pairs == nil {
				pairs = make(map[string]forRowMarkerPair, 16)
			}
			if _, exists := pairs[curScope]; !exists {
				pairs[curScope] = forRowMarkerPair{
					open:  curOpen,
					close: cur,
					order: order,
				}
				order++
			}
			curScope = ""
			curOpen = js.Undefined()
		}
	}
	return pairs
}

type forChunkState struct {
	rt          *wasmRuntime
	mu          sync.Mutex
	disposed    bool
	done        bool
	hasTimer    bool
	timerHandle js.Value
	cb          js.Func
	hasCB       bool
	stScope     js.Value
	flushFn     func() ([]*mountedForRow, bool)
}

func (cs *forChunkState) cancel() {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	if cs.disposed {
		cs.mu.Unlock()
		return
	}
	cs.disposed = true
	cs.done = true
	hasTimer := cs.hasTimer
	timerHandle := cs.timerHandle
	cs.hasTimer = false
	stScope := cs.stScope
	hasCB := cs.hasCB
	cb := cs.cb
	cs.hasCB = false
	cs.flushFn = nil
	cs.mu.Unlock()

	if hasTimer && !jsNil(stScope) {
		g := js.Global()
		if clearScope, ok := resolveJSMethodScope(stScope, g, "clearTimeout"); ok && !jsNil(timerHandle) {
			clearScope.Call("clearTimeout", timerHandle)
		}
	}
	if hasCB {
		cb.Release()
	}
	rt := cs.rt
	rt.hydrateChunks--
	if rt.hydrateChunks == 0 && rt.readyOwner != nil {
		owner := rt.readyOwner
		rt.readyOwner = nil
		acquireWasmReady(rt, owner)
	}
}

func (cs *forChunkState) flush() ([]*mountedForRow, bool) {
	if cs == nil {
		return nil, false
	}
	cs.mu.Lock()
	fn := cs.flushFn
	finished := cs.disposed || cs.done
	cs.mu.Unlock()
	if finished || fn == nil {
		return nil, false
	}
	rows, replaced := fn()
	cs.cancel()
	return rows, replaced
}

//go:noinline
func hydrateForInitialRows(
	ctx context.Context,
	sc *scopeCursor,
	parentOwner *rx.Owner,
	parent js.Value,
	openC js.Value,
	closeC js.Value,
	scope string,
	fn *view.ForNode,
	specs view.ForCursor,
) []*mountedForRow {
	rows, cs := hydrateForInitialRowsChunked(ctx, sc, parentOwner, parent, openC, closeC, scope, fn, specs)
	if cs != nil {
		if rebuilt, replaced := cs.flush(); replaced {
			return rebuilt
		}
	}
	return rows
}

//go:noinline
func hydrateForInitialRowsChunked(
	ctx context.Context,
	sc *scopeCursor,
	parentOwner *rx.Owner,
	parent js.Value,
	openC js.Value,
	closeC js.Value,
	scope string,
	fn *view.ForNode,
	specs view.ForCursor,
) ([]*mountedForRow, *forChunkState) {
	rowCount := 0
	if specs != nil {
		rowCount = specs.Len()
	}
	if rowCount == 0 {
		if !openC.Get("nextSibling").Equal(closeC) {
			removeBetweenMarkers(openC, closeC)
		}
		return nil, nil
	}

	// Single linear O(N) sibling scan to claim all row marker pairs and verify DOM order in O(1) per row.
	pairs := scanForRowMarkerPairs(openC, closeC, scope)
	rowSlab := make([]mountedForRow, rowCount)
	out := make([]*mountedForRow, rowCount)
	prevBoundary := openC
	var prevRowClose js.Value
	lastOrder := -1
	nextIdx := 0

	bindRange := func(limit int) ([]*mountedForRow, bool) {
		for nextIdx < limit {
			i := nextIdx
			key := specs.Key(i)
			escKey := escapeQueryKey(key)
			rowScope := scope + ":K:" + escKey
			pair, ok := pairs[rowScope]
			if !ok {
				return fallbackRebuildForRows(ctx, sc.rt, parentOwner, parent, openC, closeC, fn, specs, out, i,
					rowScope, "for-row-marker", "missing", "missing ForRow marker "+rowScope), true
			}
			if pair.order <= lastOrder {
				return fallbackRebuildForRows(ctx, sc.rt, parentOwner, parent, openC, closeC, fn, specs, out, i,
					rowScope, "for-row-marker", "out-of-order", "out-of-order ForRow marker "+rowScope), true
			}
			lastOrder = pair.order
			rowOpen := pair.open
			rowClose := pair.close

			// Remove any stale leading or interstitial DOM nodes between prevBoundary and rowOpen.
			if !prevBoundary.Get("nextSibling").Equal(rowOpen) {
				removeBetweenMarkers(prevBoundary, rowOpen)
			}
			if !jsNil(prevRowClose) {
				parent.Call("removeChild", prevRowClose)
				prevRowClose = js.Undefined()
			}

			ro := parentOwner.NewChild()
			rCtx := rx.WithOwner(ctx, ro)
			rNode := specs.Render(i, rCtx)

			firstRowNode := rowOpen.Get("nextSibling")
			sub := sc.forkWithCursor(rowScope, parent, firstRowNode)
			if err := sub.hydrateNode(rCtx, rNode, true); err != nil {
				sc.rt.reportError(rCtx, err)
				reportWasmHydrationFallback(rCtx, sc.rt, rowScope, "", "", err)
				ro.Dispose()
				removeBetweenMarkers(rowOpen, rowClose)
				ro = parentOwner.NewChild()
				rCtx = rx.WithOwner(ctx, ro)
				rNode = specs.Render(i, rCtx)
				mr, _ := mountNodeInParent(rCtx, sc.rt, parent, rowClose, rNode)
				rowSlab[i] = mountedForRow{
					key:         key,
					owner:       ro,
					nodes:       mr.nodes,
					rootElemIdx: -1,
				}
				if _, single := rNode.(*view.ElementNode); !single {
					rowSlab[i].mark = rowOpen
				}
				out[i] = &rowSlab[i]
			} else {
				if !jsNil(firstRowNode) && !firstRowNode.Equal(rowClose) && firstRowNode.Get("nextSibling").Equal(rowClose) {
					rowSlab[i] = mountedForRow{
						key:         key,
						owner:       ro,
						rootEl:      firstRowNode,
						rootElemIdx: -1,
					}
				} else {
					// A multi-node row keeps rowOpen as its start mark, so its
					// range moves as a unit when a branch inside it changes.
					mr := collectNodesBetween(rowOpen, rowClose)
					rowSlab[i] = mountedForRow{
						key:         key,
						owner:       ro,
						nodes:       mr.nodes,
						mark:        rowOpen,
						rootElemIdx: -1,
					}
				}
				out[i] = &rowSlab[i]
			}

			// Remove rowOpen now and keep rowClose as prevBoundary until the next
			// matched row (or end of loop) so stale interstitial/trailing nodes can be trimmed.
			// A multi-node row keeps rowOpen, which is its mark.
			if jsNil(out[i].mark) {
				parent.Call("removeChild", rowOpen)
			}
			prevBoundary = rowClose
			prevRowClose = rowClose

			if fn.OnRowMount != nil {
				fn.OnRowMount(key, out[i].handle())
			}
			nextIdx++
		}

		if nextIdx >= rowCount {
			if !prevBoundary.Get("nextSibling").Equal(closeC) {
				removeBetweenMarkers(prevBoundary, closeC)
			}
			if !jsNil(prevRowClose) {
				parent.Call("removeChild", prevRowClose)
				prevRowClose = js.Undefined()
			}
		}
		return out, false
	}

	firstLimit := rowCount
	if firstLimit > hydrateForChunkSize {
		firstLimit = hydrateForChunkSize
	}
	res, fellBack := bindRange(firstLimit)
	if fellBack || nextIdx >= rowCount {
		return res, nil
	}

	g := js.Global()
	win := g.Get("window")
	stScope, hasTimerAPI := resolveJSMethodScope(win, g, "setTimeout")
	if !hasTimerAPI {
		res, _ = bindRange(rowCount)
		return res, nil
	}

	sc.rt.hydrateChunks++
	cs := &forChunkState{
		rt:      sc.rt,
		stScope: stScope,
		flushFn: func() ([]*mountedForRow, bool) {
			if nextIdx >= rowCount {
				return out, false
			}
			return bindRange(rowCount)
		},
	}

	var scheduleNext func()
	cs.cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		cs.mu.Lock()
		cs.hasTimer = false
		if cs.disposed || cs.done || (parentOwner != nil && parentOwner.Disposed()) || ctx.Err() != nil {
			cs.mu.Unlock()
			cs.cancel()
			return nil
		}
		cs.mu.Unlock()

		chunkEnd := nextIdx + hydrateForChunkSize
		if chunkEnd > rowCount {
			chunkEnd = rowCount
		}
		rebuilt, didFallback := bindRange(chunkEnd)
		if didFallback {
			for j := 0; j < len(out) && j < len(rebuilt); j++ {
				out[j] = rebuilt[j]
			}
			cs.cancel()
			return nil
		}
		if nextIdx >= rowCount {
			cs.cancel()
			return nil
		}
		scheduleNext()
		return nil
	})
	cs.hasCB = true

	scheduleNext = func() {
		cs.mu.Lock()
		if cs.disposed || cs.done {
			cs.mu.Unlock()
			return
		}
		cs.hasTimer = true
		cs.mu.Unlock()

		handle := stScope.Call("setTimeout", cs.cb, 0)
		cs.mu.Lock()
		if cs.disposed || cs.done {
			cs.hasTimer = false
			cs.mu.Unlock()
			if clearScope, ok := resolveJSMethodScope(stScope, g, "clearTimeout"); ok && !jsNil(handle) {
				clearScope.Call("clearTimeout", handle)
			}
			return
		}
		cs.timerHandle = handle
		cs.mu.Unlock()
	}

	scheduleNext()
	return out, cs
}
