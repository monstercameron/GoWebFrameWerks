//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type scopeCursor struct {
	rt           *wasmRuntime
	sess         *hydrateSession
	scopePrefix  string
	nextChildIdx int
	nextPortalID int
	nextAwaitIdx int
	inRawText    bool
	parentEl     js.Value
	cur          js.Value
	cursorValid  bool
	sawText      bool
}

func (sc *scopeCursor) fork(scope string) *scopeCursor {
	return &scopeCursor{
		rt:          sc.rt,
		sess:        sc.sess,
		scopePrefix: scope,
		inRawText:   sc.inRawText,
		parentEl:    sc.parentEl,
	}
}

func (sc *scopeCursor) forkWithCursor(scope string, parentEl, cur js.Value) *scopeCursor {
	return &scopeCursor{
		rt:          sc.rt,
		sess:        sc.sess,
		scopePrefix: scope,
		inRawText:   sc.inRawText,
		parentEl:    parentEl,
		cur:         cur,
		cursorValid: !jsNil(cur),
	}
}

func (sc *scopeCursor) nextScope() string {
	i := sc.nextChildIdx
	sc.nextChildIdx++
	if sc.scopePrefix == "" {
		return strconv.Itoa(i)
	}
	return sc.scopePrefix + "." + strconv.Itoa(i)
}

func (sc *scopeCursor) skipPendingText() {
	if !sc.sawText {
		return
	}
	sc.sawText = false
	for !jsNil(sc.cur) && jsInt(sc.cur.Get("nodeType")) == 3 {
		sc.cur = sc.cur.Get("nextSibling")
	}
}

func (sc *scopeCursor) skipStaticNode(node view.Node) {
	if !sc.cursorValid || node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return
	case view.TextNode:
		if n.Content != "" {
			sc.sawText = true
		}
	case *view.TextNode:
		if n != nil && n.Content != "" {
			sc.sawText = true
		}
	case view.RawHTMLNode, *view.RawHTMLNode:
		sc.cursorValid = false
	case *view.ElementNode:
		if n == nil || !hydrateIsValidHTMLTag(n.Tag) {
			return
		}
		sc.skipPendingText()
		if jsNil(sc.cur) {
			sc.cursorValid = false
			return
		}
		if devhook.Enabled {
			retagOwnerDOM(n, sc.cur)
		}
		sc.cur = sc.cur.Get("nextSibling")
	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		sc.skipPendingText()
		if jsNil(sc.cur) {
			sc.cursorValid = false
			return
		}
		sc.cur = sc.cur.Get("nextSibling")
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				sc.skipStaticNode(child)
				if !sc.cursorValid {
					return
				}
			}
		}
	}
}

func (sc *scopeCursor) findMarkerPair(openKey, closeKey string, isLast bool) (openC, closeC js.Value, ok bool) {
	if sc.cursorValid {
		sc.skipPendingText()
		if !jsNil(sc.cur) {
			if jsString(sc.cur.Get("nodeValue")) == "$"+openKey && jsInt(sc.cur.Get("nodeType")) == 8 {
				candOpen := sc.cur
				wantClose := "/" + closeKey
				var candClose js.Value
				if isLast && !jsNil(sc.parentEl) {
					lc := sc.parentEl.Get("lastChild")
					if !jsNil(lc) && jsString(lc.Get("nodeValue")) == wantClose && jsInt(lc.Get("nodeType")) == 8 {
						candClose = lc
					}
				}
				if jsNil(candClose) {
					sib := candOpen.Get("nextSibling")
					if !jsNil(sib) && jsString(sib.Get("nodeValue")) == wantClose && jsInt(sib.Get("nodeType")) == 8 {
						candClose = sib
					}
				}
				if !jsNil(candClose) {
					if !isLast {
						sc.cur = candClose.Get("nextSibling")
					}
					return candOpen, candClose, true
				}
			}
		}
	}
	sc.cursorValid = false
	idx := sc.sess.ensureIndex()
	o, ok1 := idx.openMarkers[openKey]
	c, ok2 := idx.closeMarkers[closeKey]
	return o, c, ok1 && ok2
}

// withDOMPersistBag attaches the raw text of <script id="__fw_persist__"> (if
// present in the document) as a lazy source on ctx. Actual wire decoding is
// deferred to rx.PersistBagFromContext so apps that never call rx.Persist can
// dead-code-eliminate rx/persist.go completely.
func withDOMPersistBag(ctx context.Context, rt *wasmRuntime) context.Context {
	if rt == nil || jsNil(rt.js.doc) {
		return ctx
	}
	if _, ok := rxinternal.LazyPersistSourceFromContext(ctx); ok {
		return ctx
	}
	el := rt.js.doc.Call("getElementById", "__fw_persist__")
	if jsNil(el) {
		return ctx
	}
	raw := jsString(el.Get("textContent"))
	if strings.TrimSpace(raw) == "" {
		return ctx
	}
	return rxinternal.WithLazyPersistSource(ctx, &rxinternal.LazyPersistSource{
		Raw: raw,
		OnError: func(err error) {
			rt.reportError(context.Background(), errcode.New(
				errcode.HydrateBootCorrupt,
				"invalid __fw_persist__ payload",
				err,
			))
		},
	})
}

func (sc *scopeCursor) advanceSkippedScopes(el *view.ElementNode) {
	childScopes, portals, awaits := countSkippedScopes(el, sc.inRawText)
	sc.nextChildIdx += childScopes
	sc.nextPortalID += portals
	sc.nextAwaitIdx += awaits
}

func hydrateRoot(ctx context.Context, rt *wasmRuntime, rootEl js.Value, node view.Node) error {
	return hydrateRootWithScope(ctx, rt, rootEl, node, "", 0)
}

func hydrateRootWithScope(ctx context.Context, rt *wasmRuntime, rootEl js.Value, node view.Node, scopePrefix string, startChildIdx int) error {
	ctx = withDOMPersistBag(ctx, rt)
	sess := &hydrateSession{
		rt:     rt,
		rootEl: rootEl,
	}
	var first js.Value
	if !jsNil(rootEl) {
		first = rootEl.Get("firstChild")
	}
	sc := &scopeCursor{
		rt:           rt,
		sess:         sess,
		scopePrefix:  scopePrefix,
		nextChildIdx: startChildIdx,
		parentEl:     rootEl,
		cur:          first,
		cursorValid:  !jsNil(first),
	}
	if err := sc.hydrateNode(ctx, node, true); err != nil {
		reportWasmHydrationFallback(ctx, rt, "", "", "", err)
		return err
	}
	return nil
}
