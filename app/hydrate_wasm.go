//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type hydrateMismatchDetail struct {
	err      error
	nodePath string
	expected string
	actual   string
	reason   string
}

func (e *hydrateMismatchDetail) Error() string {
	return e.err.Error()
}

func (e *hydrateMismatchDetail) Unwrap() error {
	return e.err
}

func newHydrateMismatch(nodePath, expected, actual, reason string) error {
	return &hydrateMismatchDetail{
		err:      errcode.New(errcode.HydrateMismatch, reason, nil),
		nodePath: nodePath,
		expected: expected,
		actual:   actual,
		reason:   reason,
	}
}

func hydrationRoutePath(ctx context.Context, rt *wasmRuntime) string {
	if rc := router.From(ctx); rc != nil {
		if p := rc.Path(rx.Untracked()); p != "" {
			return p
		}
	}
	if rt != nil && !rt.js.win.IsUndefined() && !rt.js.win.IsNull() {
		if loc := rt.js.win.Get("location"); !loc.IsUndefined() && !loc.IsNull() {
			if p := jsString(loc.Get("pathname")); p != "" {
				return p
			}
		}
	}
	return ""
}

// findHydrateMismatchDetail walks err's unwrap chain without using errors.As,
// avoiding internal/reflectlite and reflection type metadata in js/wasm builds.
func findHydrateMismatchDetail(err error) *hydrateMismatchDetail {
	for err != nil {
		if d, ok := err.(*hydrateMismatchDetail); ok {
			return d
		}
		if u, ok := err.(interface{ Unwrap() error }); ok {
			err = u.Unwrap()
			continue
		}
		if mu, ok := err.(interface{ Unwrap() []error }); ok {
			for _, sub := range mu.Unwrap() {
				if d := findHydrateMismatchDetail(sub); d != nil {
					return d
				}
			}
		}
		return nil
	}
	return nil
}

func reportWasmHydrationFallback(ctx context.Context, rt *wasmRuntime, nodePath, expected, actual string, err error) {
	if !hasHydrationFallbackObserver() {
		return
	}
	reason := ""
	if err != nil {
		reason = err.Error()
		if detail := findHydrateMismatchDetail(err); detail != nil {
			if detail.nodePath != "" {
				nodePath = detail.nodePath
			}
			if detail.expected != "" {
				expected = detail.expected
			}
			if detail.actual != "" {
				actual = detail.actual
			}
			if detail.reason != "" {
				reason = detail.reason
			}
		}
	}
	ReportHydrationFallback(HydrationFallbackEvent{
		Path:     hydrationRoutePath(ctx, rt),
		NodePath: nodePath,
		Expected: expected,
		Actual:   actual,
		Reason:   reason,
	})
}

type bootData struct {
	v            int
	build        string
	css          []string
	locale       string
	flags        map[string]bool
	resources    map[string][]byte
	routeLoaders map[string][]byte
}

func parseBootPayload(rt *wasmRuntime) (bootData, bool) {
	el := rt.js.doc.Call("getElementById", "__fw_boot")
	if el.IsUndefined() || el.IsNull() {
		return bootData{}, false
	}
	raw := jsString(el.Get("textContent"))
	if strings.TrimSpace(raw) == "" {
		return bootData{}, false
	}

	var parsed js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		parsed = rt.js.jsonObj.Call("parse", raw)
		ok = !parsed.IsUndefined() && !parsed.IsNull() && parsed.Type() == js.TypeObject
	}()
	if !ok {
		rt.reportError(context.Background(), errcode.New(
			errcode.HydrateBootCorrupt,
			"invalid __fw_boot JSON payload",
			nil,
		))
		return bootData{}, false
	}

	bd := bootData{
		v:      jsInt(parsed.Get("v")),
		build:  jsString(parsed.Get("build")),
		locale: jsString(parsed.Get("locale")),
	}

	if cssArr := parsed.Get("css"); !cssArr.IsUndefined() && !cssArr.IsNull() {
		n := jsInt(cssArr.Get("length"))
		if n > 0 {
			bd.css = make([]string, 0, n)
			for i := 0; i < n; i++ {
				if s := jsString(cssArr.Index(i)); s != "" {
					bd.css = append(bd.css, s)
				}
			}
		}
	}

	if flagsObj := parsed.Get("flags"); !flagsObj.IsUndefined() && !flagsObj.IsNull() && flagsObj.Type() == js.TypeObject {
		keys := rt.js.objectObj.Call("keys", flagsObj)
		n := jsInt(keys.Get("length"))
		if n > 0 {
			bd.flags = make(map[string]bool, n)
			for i := 0; i < n; i++ {
				k := jsString(keys.Index(i))
				if k != "" {
					bd.flags[k] = jsBool(flagsObj.Get(k))
				}
			}
		}
	}

	if resObj := parsed.Get("resources"); !resObj.IsUndefined() && !resObj.IsNull() && resObj.Type() == js.TypeObject {
		bd.resources = jsObjectToRawBytesMap(rt, resObj)
	}

	if routeObj := parsed.Get("route"); !routeObj.IsUndefined() && !routeObj.IsNull() && routeObj.Type() == js.TypeObject {
		if loadersObj := routeObj.Get("loaders"); !loadersObj.IsUndefined() && !loadersObj.IsNull() && loadersObj.Type() == js.TypeObject {
			bd.routeLoaders = jsObjectToRawBytesMap(rt, loadersObj)
		}
	}

	return bd, true
}

func jsObjectToRawBytesMap(rt *wasmRuntime, obj js.Value) map[string][]byte {
	keys := rt.js.objectObj.Call("keys", obj)
	n := jsInt(keys.Get("length"))
	if n == 0 {
		return nil
	}
	out := make(map[string][]byte, n)
	for i := 0; i < n; i++ {
		k := jsString(keys.Index(i))
		if k == "" {
			continue
		}
		v := obj.Get(k)
		if v.IsUndefined() {
			continue
		}
		s := jsString(rt.js.jsonObj.Call("stringify", v))
		if s != "" {
			out[k] = []byte(s)
		}
	}
	return out
}

type domIndex struct {
	elements     map[string]js.Value
	openMarkers  map[string]js.Value
	closeMarkers map[string]js.Value
	suspense     map[string]js.Value
}

func indexCommentNode(idx *domIndex, n js.Value) {
	val := jsString(n.Get("nodeValue"))
	if len(val) < 2 {
		return
	}
	if val[0] == '$' {
		key := val[1:]
		if _, exists := idx.openMarkers[key]; !exists {
			idx.openMarkers[key] = n
		}
	} else if val[0] == '/' {
		key := val[1:]
		if _, exists := idx.closeMarkers[key]; !exists {
			idx.closeMarkers[key] = n
		}
	}
}

func buildDOMIndex(rt *wasmRuntime, rootEl js.Value) *domIndex {
	idx := &domIndex{
		elements:     make(map[string]js.Value, 64),
		openMarkers:  make(map[string]js.Value, 64),
		closeMarkers: make(map[string]js.Value, 64),
		suspense:     make(map[string]js.Value, 8),
	}
	if rootEl.IsUndefined() || rootEl.IsNull() {
		return idx
	}
	// Collect only elements carrying data-fw / data-fw-suspense via native selector
	// engine instead of calling getAttribute on every static element in the tree.
	if fwList := rootEl.Call("querySelectorAll", "[data-fw]"); !fwList.IsUndefined() && !fwList.IsNull() {
		n := jsInt(fwList.Get("length"))
		for i := 0; i < n; i++ {
			el := fwList.Index(i)
			if s := jsString(el.Call("getAttribute", "data-fw")); s != "" {
				idx.elements[s] = el
			}
		}
	}
	if susList := rootEl.Call("querySelectorAll", "[data-fw-suspense]"); !susList.IsUndefined() && !susList.IsNull() {
		n := jsInt(susList.Get("length"))
		for i := 0; i < n; i++ {
			el := susList.Index(i)
			if s := jsString(el.Call("getAttribute", "data-fw-suspense")); s != "" {
				idx.suspense[s] = el
			}
		}
	}
	// NodeFilter.SHOW_COMMENT (128) skips all element and text nodes natively.
	tw := rt.js.doc.Call("createTreeWalker", rootEl, 128, js.Null())
	for n := tw.Call("nextNode"); !n.IsUndefined() && !n.IsNull(); n = tw.Call("nextNode") {
		indexCommentNode(idx, n)
	}
	return idx
}

func buildRangeDOMIndex(rt *wasmRuntime, openC, closeC js.Value) *domIndex {
	idx := &domIndex{
		elements:     make(map[string]js.Value, 16),
		openMarkers:  make(map[string]js.Value, 16),
		closeMarkers: make(map[string]js.Value, 16),
		suspense:     make(map[string]js.Value, 4),
	}
	for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		nt := jsInt(cur.Get("nodeType"))
		if nt == 1 {
			if s := jsString(cur.Call("getAttribute", "data-fw")); s != "" {
				idx.elements[s] = cur
			}
			if s := jsString(cur.Call("getAttribute", "data-fw-suspense")); s != "" {
				idx.suspense[s] = cur
			}
			if fwList := cur.Call("querySelectorAll", "[data-fw]"); !fwList.IsUndefined() && !fwList.IsNull() {
				n := jsInt(fwList.Get("length"))
				for i := 0; i < n; i++ {
					el := fwList.Index(i)
					if s := jsString(el.Call("getAttribute", "data-fw")); s != "" {
						idx.elements[s] = el
					}
				}
			}
			if susList := cur.Call("querySelectorAll", "[data-fw-suspense]"); !susList.IsUndefined() && !susList.IsNull() {
				n := jsInt(susList.Get("length"))
				for i := 0; i < n; i++ {
					el := susList.Index(i)
					if s := jsString(el.Call("getAttribute", "data-fw-suspense")); s != "" {
						idx.suspense[s] = el
					}
				}
			}
			tw := rt.js.doc.Call("createTreeWalker", cur, 128, js.Null())
			for n := tw.Call("nextNode"); !n.IsUndefined() && !n.IsNull(); n = tw.Call("nextNode") {
				indexCommentNode(idx, n)
			}
		} else if nt == 8 {
			indexCommentNode(idx, cur)
		}
	}
	return idx
}

type whenStyleCacheKey struct {
	cls string
	idx int
}

type hydrateSession struct {
	rt         *wasmRuntime
	rootEl     js.Value
	idx        *domIndex
	whenSeen   map[whenStyleCacheKey]struct{}
	staticSeen map[string]struct{}
}

func (s *hydrateSession) ensureIndex() *domIndex {
	if s.idx == nil {
		s.idx = buildDOMIndex(s.rt, s.rootEl)
	}
	return s.idx
}

func (s *hydrateSession) ensureWhenStyle(cls string, idx int, entries []view.StyleRuleEntry) {
	if len(entries) == 0 {
		return
	}
	if cls != "" {
		key := whenStyleCacheKey{cls: cls, idx: idx}
		if s.whenSeen == nil {
			s.whenSeen = make(map[whenStyleCacheKey]struct{}, 8)
		}
		if _, ok := s.whenSeen[key]; ok {
			return
		}
		s.whenSeen[key] = struct{}{}
	}
	s.rt.css.ensureEntries(css.WithWhenSublayer(entries, idx))
}

func (s *hydrateSession) ensureStaticStyles(styles []view.StyleItem) string {
	if len(styles) == 0 {
		return ""
	}
	if len(styles) == 1 && styles[0] != nil {
		if cls := styles[0].StyleClassName(); cls != "" {
			if s.staticSeen == nil {
				s.staticSeen = make(map[string]struct{}, 8)
			}
			if _, ok := s.staticSeen[cls]; ok {
				return cls
			}
			s.staticSeen[cls] = struct{}{}
		}
	}
	cls, entries := css.MergeSheets(styles...)
	s.rt.css.ensureEntries(entries)
	return cls
}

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
		cursorValid: !cur.IsUndefined() && !cur.IsNull(),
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
	for !sc.cur.IsUndefined() && !sc.cur.IsNull() && jsInt(sc.cur.Get("nodeType")) == 3 {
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
		if sc.cur.IsUndefined() || sc.cur.IsNull() {
			sc.cursorValid = false
			return
		}
		sc.cur = sc.cur.Get("nextSibling")
	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		sc.skipPendingText()
		if sc.cur.IsUndefined() || sc.cur.IsNull() {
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
		if !sc.cur.IsUndefined() && !sc.cur.IsNull() {
			if jsString(sc.cur.Get("nodeValue")) == "$"+openKey && jsInt(sc.cur.Get("nodeType")) == 8 {
				candOpen := sc.cur
				wantClose := "/" + closeKey
				var candClose js.Value
				if isLast && !sc.parentEl.IsUndefined() && !sc.parentEl.IsNull() {
					lc := sc.parentEl.Get("lastChild")
					if !lc.IsUndefined() && !lc.IsNull() && jsString(lc.Get("nodeValue")) == wantClose && jsInt(lc.Get("nodeType")) == 8 {
						candClose = lc
					}
				}
				if candClose.IsUndefined() || candClose.IsNull() {
					sib := candOpen.Get("nextSibling")
					if !sib.IsUndefined() && !sib.IsNull() && jsString(sib.Get("nodeValue")) == wantClose && jsInt(sib.Get("nodeType")) == 8 {
						candClose = sib
					}
				}
				if !candClose.IsUndefined() && !candClose.IsNull() {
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

func hydrateRoot(ctx context.Context, rt *wasmRuntime, rootEl js.Value, node view.Node) error {
	sess := &hydrateSession{
		rt:     rt,
		rootEl: rootEl,
	}
	var first js.Value
	if !rootEl.IsUndefined() && !rootEl.IsNull() {
		first = rootEl.Get("firstChild")
	}
	sc := &scopeCursor{
		rt:          rt,
		sess:        sess,
		parentEl:    rootEl,
		cur:         first,
		cursorValid: !first.IsUndefined() && !first.IsNull(),
	}
	if err := sc.hydrateNode(ctx, node, true); err != nil {
		reportWasmHydrationFallback(ctx, rt, "", "", "", err)
		return err
	}
	return nil
}

func (sc *scopeCursor) hydrateNode(ctx context.Context, node view.Node, isLast bool) error {
	if node == nil {
		return nil
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return nil

	case view.TextNode:
		if !isLast && sc.cursorValid && n.Content != "" {
			sc.sawText = true
		}
		return nil

	case *view.TextNode:
		if !isLast && sc.cursorValid && n != nil && n.Content != "" {
			sc.sawText = true
		}
		return nil

	case view.RawHTMLNode, *view.RawHTMLNode:
		if !isLast {
			sc.cursorValid = false
		}
		return nil

	case *view.PortalSlotNode:
		if !isLast && sc.cursorValid && n != nil && n.ID != "" {
			sc.skipPendingText()
			if !sc.cur.IsUndefined() && !sc.cur.IsNull() {
				sc.cur = sc.cur.Get("nextSibling")
			} else {
				sc.cursorValid = false
			}
		}
		return nil

	case *view.FragmentNode:
		if n == nil {
			return nil
		}
		// Find last non-static child so trailing static siblings take 0 JS crossings.
		lastActive := -1
		for i, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				sc.rt.head.apply(ctx, hd)
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				sc.rt.events.attachGlobal(ctx, gh)
				continue
			}
			if child, ok := item.(view.Node); ok {
				if !isStaticSubtree(child, 0) {
					lastActive = i
				}
			}
		}
		limit := len(n.Items)
		if isLast && lastActive >= 0 {
			limit = lastActive + 1
		} else if isLast && lastActive < 0 {
			return nil
		}
		for i := 0; i < limit; i++ {
			item := n.Items[i]
			if item == nil {
				continue
			}
			child, ok := item.(view.Node)
			if !ok {
				continue
			}
			childIsLast := isLast && i == lastActive
			if isStaticSubtree(child, 0) {
				if !childIsLast {
					sc.skipStaticNode(child)
				}
				continue
			}
			if err := sc.hydrateNode(ctx, child, childIsLast); err != nil {
				return err
			}
		}
		return nil

	case *view.BindTextNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindText(ctx, n, isLast)

	case *view.BindIntNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindInt(ctx, n, isLast)

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return nil
		}
		return sc.hydrateElement(ctx, n, isLast)

	case *view.CondNode:
		if n == nil {
			return nil
		}
		return sc.hydrateCond(ctx, n, isLast)

	case *view.SwitchNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSwitch(ctx, n, isLast)

	case *view.ForNode:
		if n == nil {
			return nil
		}
		return sc.hydrateFor(ctx, n, isLast)

	case *view.ErrorBoundaryNode:
		if n == nil {
			return nil
		}
		return sc.hydrateErrorBoundary(ctx, n, isLast)

	case *view.SuspenseNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSuspense(ctx, n, isLast)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return nil
		}
		return sc.hydrateAwait(ctx, n, isLast)

	case *view.PortalNode:
		if n == nil {
			return nil
		}
		sc.nextPortalID++
		scope := sc.nextScope()
		if !isLast && sc.cursorValid {
			// Advance past <!--$portal:pid--> comment in the host tree.
			sc.skipPendingText()
			if !sc.cur.IsUndefined() && !sc.cur.IsNull() {
				sc.cur = sc.cur.Get("nextSibling")
			} else {
				sc.cursorValid = false
			}
		}
		if n.Child != nil {
			var target js.Value
			if n.TargetSelector != "" {
				target = sc.rt.js.query(n.TargetSelector)
			}
			if target.IsUndefined() || target.IsNull() {
				target = sc.rt.js.doc.Get("body")
			}
			if target.IsUndefined() || target.IsNull() {
				return nil
			}
			parentOwner, _ := rx.OwnerFromContext(ctx)
			childOwner := parentOwner.NewChild()
			childCtx := rx.WithOwner(ctx, childOwner)
			portalIdx := buildDOMIndex(sc.rt, target)
			openC, ok1 := portalIdx.openMarkers["p:"+scope]
			closeC, ok2 := portalIdx.closeMarkers["$p:"+scope]
			if ok1 && ok2 {
				rangeIdx := buildRangeDOMIndex(sc.rt, openC, closeC)
				subSess := &hydrateSession{
					rt:     sc.rt,
					rootEl: target,
					idx:    rangeIdx,
				}
				sub := &scopeCursor{
					rt:          sc.rt,
					sess:        subSess,
					scopePrefix: scope,
					parentEl:    target,
					cur:         openC.Get("nextSibling"),
					cursorValid: true,
				}
				if err := sub.hydrateNode(childCtx, n.Child(childCtx), true); err != nil {
					sc.rt.reportError(childCtx, err)
					reportWasmHydrationFallback(childCtx, sc.rt, scope, "", "", err)
					childOwner.Dispose()
					removeBetweenMarkers(openC, closeC)
					childOwner = parentOwner.NewChild()
					childCtx = rx.WithOwner(ctx, childOwner)
					p := closeC.Get("parentNode")
					if p.IsUndefined() || p.IsNull() {
						p = target
					}
					_, _ = mountNode(childCtx, sc.rt, p, closeC, n.Child(childCtx))
				}
			} else {
				openC = sc.rt.js.newComment("$p:" + scope)
				closeC = sc.rt.js.newComment("/$p:" + scope)
				target.Call("appendChild", openC)
				target.Call("appendChild", closeC)
				_, _ = mountNode(childCtx, sc.rt, target, closeC, n.Child(childCtx))
			}
			if parentOwner != nil {
				parentOwner.OnCleanup(func() {
					if childOwner != nil {
						childOwner.Dispose()
						childOwner = nil
					}
					removeBetweenMarkers(openC, closeC)
					removeDOMNode(openC)
					removeDOMNode(closeC)
				})
			}
		}
		return nil
	}
	return nil
}

func (sc *scopeCursor) resolveBindSlot(scope string, kindLabel string, isLast bool) (tn js.Value, lastVal string, err error) {
	wantOpen := "$" + scope
	wantClose := "/" + scope

	if sc.cursorValid {
		sc.skipPendingText()
		if !sc.cur.IsUndefined() && !sc.cur.IsNull() {
			if jsString(sc.cur.Get("nodeValue")) == wantOpen && jsInt(sc.cur.Get("nodeType")) == 8 {
				openC := sc.cur
				sib := openC.Get("nextSibling")
				if !sib.IsUndefined() && !sib.IsNull() {
					nv := sib.Get("nodeValue")
					if nv.Type() == js.TypeString {
						s := nv.String()
						if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
							// Empty SSR slot: <!--$scope--><!--/scope-->
							tn = sc.rt.js.newText("")
							p := sc.parentEl
							if p.IsUndefined() || p.IsNull() {
								p = sib.Get("parentNode")
							}
							if !p.IsUndefined() && !p.IsNull() {
								p.Call("insertBefore", tn, sib)
							}
							if !isLast {
								sc.cur = sib.Get("nextSibling")
							}
							return tn, "", nil
						}
						if (len(s) == 0 || (s[0] != '$' && s[0] != '/')) || jsInt(sib.Get("nodeType")) == 3 {
							if !isLast {
								closeC := sib.Get("nextSibling")
								if !closeC.IsUndefined() && !closeC.IsNull() && jsString(closeC.Get("nodeValue")) == wantClose && jsInt(closeC.Get("nodeType")) == 8 {
									sc.cur = closeC.Get("nextSibling")
								} else {
									sc.cursorValid = false
								}
							}
							return sib, s, nil
						}
					}
				}
			}
		}
		sc.cursorValid = false
	}

	idx := sc.sess.ensureIndex()
	openC, ok1 := idx.openMarkers[scope]
	closeC, ok2 := idx.closeMarkers[scope]
	if !ok1 || !ok2 {
		return js.Undefined(), "", newHydrateMismatch(scope, kindLabel+"-markers", "missing", "missing "+kindLabel+" hydration markers at scope "+scope)
	}

	sib := openC.Get("nextSibling")
	if !sib.IsUndefined() && !sib.IsNull() {
		nv := sib.Get("nodeValue")
		if nv.Type() == js.TypeString {
			s := nv.String()
			if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
				tn = sc.rt.js.newText("")
				p := closeC.Get("parentNode")
				if !p.IsUndefined() && !p.IsNull() {
					p.Call("insertBefore", tn, closeC)
				}
				return tn, "", nil
			}
			if (len(s) == 0 || (s[0] != '$' && s[0] != '/')) || jsInt(sib.Get("nodeType")) == 3 {
				return sib, s, nil
			}
		}
	}
	tn = sc.rt.js.newText("")
	p := closeC.Get("parentNode")
	if !p.IsUndefined() && !p.IsNull() {
		p.Call("insertBefore", tn, closeC)
	}
	return tn, "", nil
}

func (sc *scopeCursor) hydrateBindText(ctx context.Context, n *view.BindTextNode, isLast bool) error {
	if sc.inRawText {
		parentEl := sc.parentEl
		if parentEl.IsUndefined() || parentEl.IsNull() {
			return nil
		}
		first := true
		last := jsString(parentEl.Get("textContent"))
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := ""
			if n.Eval != nil {
				next = n.Eval(t)
			}
			if first {
				first = false
				if next == last {
					return
				}
			} else if next == last {
				return
			}
			last = next
			parentEl.Set("textContent", next)
			if devhook.Enabled {
				notifyDevDOMUpdate(parentEl, "text")
			}
		})
		return nil
	}

	scope := sc.nextScope()
	tn, last, err := sc.resolveBindSlot(scope, "text", isLast)
	if err != nil {
		return err
	}

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := ""
		if n.Eval != nil {
			next = n.Eval(t)
		}
		if first {
			first = false
			if next == last {
				return
			}
		} else if next == last {
			return
		}
		last = next
		tn.Set("nodeValue", next)
		if devhook.Enabled {
			notifyDevDOMUpdate(tn, "text")
		}
	})
	return nil
}

func (sc *scopeCursor) hydrateBindInt(ctx context.Context, n *view.BindIntNode, isLast bool) error {
	if sc.inRawText {
		parentEl := sc.parentEl
		if parentEl.IsUndefined() || parentEl.IsNull() {
			return nil
		}
		first := true
		lastStr := jsString(parentEl.Get("textContent"))
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := 0
			if n.Eval != nil {
				next = n.Eval(t)
			}
			s := intToString(next)
			if first {
				first = false
				if s == lastStr {
					return
				}
			} else if s == lastStr {
				return
			}
			lastStr = s
			parentEl.Set("textContent", s)
			if devhook.Enabled {
				notifyDevDOMUpdate(parentEl, "int")
			}
		})
		return nil
	}

	scope := sc.nextScope()
	tn, lastStr, err := sc.resolveBindSlot(scope, "int", isLast)
	if err != nil {
		return err
	}

	first := true
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := 0
		if n.Eval != nil {
			next = n.Eval(t)
		}
		s := intToString(next)
		if first {
			first = false
			if s == lastStr {
				return
			}
		} else if s == lastStr {
			return
		}
		lastStr = s
		tn.Set("nodeValue", s)
		if devhook.Enabled {
			notifyDevDOMUpdate(tn, "int")
		}
	})
	return nil
}

func (sc *scopeCursor) hydrateElement(ctx context.Context, el *view.ElementNode, isLast bool) error {
	if !hydrateIsValidHTMLTag(el.Tag) {
		return nil
	}

	// Fast static-subtree short-circuit: skip entire static elements without
	// descending into their DOM children.
	if isStaticSubtree(el, 0) {
		if !isLast {
			sc.skipStaticNode(el)
		}
		return nil
	}

	var (
		isDynamic    bool
		staticStyles []view.StyleItem
		extClasses   []string
		staticClass  string
		hasStaticCls bool
		dynClassItem *view.DynamicAttr
		dynStyles    []view.DynamicStyleItem
		dynVars      []view.DynamicCSSVarItem
		dynAttrs     []view.DynamicAttr
		dynBools     []view.DynamicBoolAttr
		handlers     []view.EventHandler
		bindVals     []view.BindValueItem
		bindChks     []view.BindCheckedItem
		bindSels     []view.BindSelectItem
		bindFiles    []view.BindFilesItem
		refs         []view.RefBinding
		mounts       []view.MountHook
		lastDynItem  = -1
		hasAnyChild  bool
	)

	isRawTag := hydrateIsRCDATAOrRAWTEXTTag(el.Tag)

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if hydrateEqualFoldASCII(it.Name, "class") && it.Set && it.Value != "" {
				if hasStaticCls {
					staticClass += " " + it.Value
				} else {
					staticClass = it.Value
					hasStaticCls = true
				}
			}

		case view.DynamicAttr:
			isDynamic = true
			if sanitize.IsBlockedAttr(it.Name) {
				continue
			}
			if hydrateEqualFoldASCII(it.Name, "class") {
				cp := it
				dynClassItem = &cp
			} else {
				dynAttrs = append(dynAttrs, it)
			}

		case view.DynamicBoolAttr:
			isDynamic = true
			if !sanitize.IsBlockedAttr(it.Name) {
				dynBools = append(dynBools, it)
			}

		case view.BindValueItem:
			isDynamic = true
			bindVals = append(bindVals, it)

		case view.BindCheckedItem:
			isDynamic = true
			bindChks = append(bindChks, it)

		case view.BindSelectItem:
			isDynamic = true
			bindSels = append(bindSels, it)

		case view.BindFilesItem:
			isDynamic = true
			bindFiles = append(bindFiles, it)

		case view.EventHandler:
			isDynamic = true
			handlers = append(handlers, it)

		case view.RefBinding:
			isDynamic = true
			refs = append(refs, it)

		case view.MountHook:
			isDynamic = true
			mounts = append(mounts, it)

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.ExternalClassItem:
			if it.ClassName != "" {
				extClasses = append(extClasses, it.ClassName)
			}

		case view.DynamicStyleItem:
			isDynamic = true
			dynStyles = append(dynStyles, it)

		case view.DynamicCSSVarItem:
			isDynamic = true
			dynVars = append(dynVars, it)

		case view.HeadDirective:
			sc.rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			sc.rt.events.attachGlobal(ctx, it)

		case view.Node:
			hasAnyChild = true
			if isRawTag {
				if !isDynamic && containsBindTextOrInt(it) {
					isDynamic = true
				}
				lastDynItem = i
			} else if !isStaticSubtree(it, 0) {
				lastDynItem = i
			}
		}
	}

	var domEl js.Value
	var nextSib js.Value
	nextValid := false

	if isDynamic {
		elScope := sc.nextScope()
		matched := false
		if sc.cursorValid {
			sc.skipPendingText()
			if !sc.cur.IsUndefined() && !sc.cur.IsNull() {
				actualTag := jsString(sc.cur.Get("tagName"))
				if hydrateEqualFoldASCII(actualTag, el.Tag) && jsString(sc.cur.Call("getAttribute", "data-fw")) == elScope {
					domEl = sc.cur
					matched = true
					if !isLast {
						nextSib = sc.cur.Get("nextSibling")
						nextValid = true
					}
				}
			}
		}
		if !matched {
			sc.cursorValid = false
			idx := sc.sess.ensureIndex()
			var ok bool
			domEl, ok = idx.elements[elScope]
			if !ok || domEl.IsUndefined() || domEl.IsNull() {
				return newHydrateMismatch(elScope, el.Tag, "missing", "missing element at scope "+elScope)
			}
			actualTag := jsString(domEl.Get("tagName"))
			if !hydrateEqualFoldASCII(actualTag, el.Tag) {
				return newHydrateMismatch(
					elScope,
					el.Tag,
					actualTag,
					"tag mismatch at scope "+elScope+": got "+actualTag+", want "+el.Tag,
				)
			}
		}

		// Attach reactive class/attribute/CSS-var bindings without mutating identical SSR DOM.
		var baseClassStr string
		if len(staticStyles) > 0 {
			cls := sc.sess.ensureStaticStyles(staticStyles)
			if dynClassItem != nil {
				var baseClasses []string
				if cls != "" {
					baseClasses = append(baseClasses, cls)
				}
				baseClasses = append(baseClasses, extClasses...)
				if hasStaticCls {
					baseClasses = append(baseClasses, staticClass)
				}
				baseClassStr = strings.Join(baseClasses, " ")
			}
		} else if dynClassItem != nil {
			if len(extClasses) == 0 {
				baseClassStr = staticClass
			} else {
				baseClasses := make([]string, 0, len(extClasses)+1)
				baseClasses = append(baseClasses, extClasses...)
				if hasStaticCls {
					baseClasses = append(baseClasses, staticClass)
				}
				baseClassStr = strings.Join(baseClasses, " ")
			}
		}

		var whenFlags []bool
		var whenClasses []string
		if dynClassItem != nil && len(dynStyles) > 0 {
			whenFlags = make([]bool, len(dynStyles))
			whenClasses = make([]string, len(dynStyles))
		}
		for idx, ds := range dynStyles {
			i := idx
			sc.sess.ensureWhenStyle(ds.ClassName, idx, ds.Entries)
			cls := ds.ClassName
			if whenClasses != nil {
				whenClasses[i] = cls
			}
			whenFn := ds.When
			first := true
			last := false
			var cl js.Value
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if first {
					first = false
					last = on
					if whenFlags != nil {
						whenFlags[i] = on
					}
					return
				}
				if on == last {
					return
				}
				last = on
				if whenFlags != nil {
					whenFlags[i] = on
				}
				if cls != "" {
					if cl.IsUndefined() {
						cl = domEl.Get("classList")
					}
					cl.Call("toggle", cls, on)
					if devhook.Enabled {
						notifyDevDOMUpdate(domEl, "class")
					}
				}
			})
		}

		if dynClassItem != nil {
			evalFn := dynClassItem.Eval
			first := true
			last := ""
			rx.WatchSync(ctx, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if first {
					first = false
					last = next
					return
				}
				if next == last {
					return
				}
				last = next
				combined := joinNonEmpty(baseClassStr, next)
				for i, on := range whenFlags {
					if on && whenClasses[i] != "" {
						combined = joinNonEmpty(combined, whenClasses[i])
					}
				}
				if combined == "" {
					domEl.Call("removeAttribute", "class")
				} else {
					setElementClass(domEl, combined)
				}
				if devhook.Enabled {
					notifyDevDOMUpdate(domEl, "class")
				}
			})
		}

		for _, da := range dynAttrs {
			attrName := da.Name
			evalFn := da.Eval
			isURL := sanitize.IsURLAttr(attrName)
			first := true
			last := ""
			rx.WatchSync(ctx, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if isURL && next != "" {
					next, _ = sanitize.URL(next)
				}
				if first {
					first = false
					last = next
					return
				}
				if next == last {
					return
				}
				last = next
				if next == "" {
					domEl.Call("removeAttribute", attrName)
				} else {
					domEl.Call("setAttribute", attrName, next)
				}
				if devhook.Enabled {
					notifyDevDOMUpdate(domEl, "attr:"+attrName)
				}
			})
		}

		for _, db := range dynBools {
			attrName := db.Name
			evalFn := db.Eval
			first := true
			last := false
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := false
				if evalFn != nil {
					on = evalFn(t)
				}
				if first {
					first = false
					last = on
					return
				}
				if on == last {
					return
				}
				last = on
				setBoolDOMAttr(domEl, attrName, on)
				if devhook.Enabled {
					notifyDevDOMUpdate(domEl, "attr:"+attrName)
				}
			})
		}

		if len(dynVars) > 0 {
			var styleObj js.Value
			for _, dv := range dynVars {
				varName := dv.VarName
				evalFn := dv.Eval
				first := true
				last := ""
				rx.WatchSync(ctx, func(t *rx.Track) {
					next := ""
					if evalFn != nil {
						next = evalFn(t)
					}
					if first {
						first = false
						last = next
						return
					}
					if next == last {
						return
					}
					last = next
					if styleObj.IsUndefined() {
						styleObj = domEl.Get("style")
					}
					styleObj.Call("setProperty", varName, next)
					if devhook.Enabled {
						notifyDevDOMUpdate(domEl, "cssvar:"+varName)
					}
				})
			}
		}

		for _, h := range handlers {
			sc.rt.events.attachHandler(ctx, domEl, h)
		}

		// Adopt live user input values BEFORE starting initial BindValue/BindChecked effects.
		for _, bv := range bindVals {
			cur := jsString(domEl.Get("value"))
			def := jsString(domEl.Get("defaultValue"))
			adopted := cur != def
			if adopted && bv.Write != nil {
				bv.Write(cur)
			}
			bindValueDirect(ctx, sc.rt, domEl, bv, adopted)
		}

		for _, bc := range bindChks {
			cur := jsBool(domEl.Get("checked"))
			def := jsBool(domEl.Get("defaultChecked"))
			adopted := cur != def
			if adopted && bc.Write != nil {
				bc.Write(cur)
			}
			bindCheckedDirect(ctx, sc.rt, domEl, bc, adopted)
		}

		for _, bf := range bindFiles {
			if bf.OnFiles != nil {
				onFiles := bf.OnFiles
				sc.rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
					onFiles(target.Get("files"))
				})
			}
		}
	} else if sc.cursorValid {
		// Non-dynamic wrapper element that has dynamic descendants (or head/global directives).
		sc.skipPendingText()
		if !sc.cur.IsUndefined() && !sc.cur.IsNull() && hydrateEqualFoldASCII(jsString(sc.cur.Get("tagName")), el.Tag) {
			domEl = sc.cur
			if !isLast {
				nextSib = sc.cur.Get("nextSibling")
				nextValid = true
			}
		} else {
			sc.cursorValid = false
		}
	}

	// Hydrate child nodes before BindSelect and MountHook run.
	if isRawTag {
		if hasAnyChild {
			var children []view.Node
			hasDynText := false
			for _, item := range el.Items {
				if ch, ok := item.(view.Node); ok {
					children = append(children, ch)
					sc.advanceRawTextScopes(ch)
					if !hasDynText && containsBindTextOrInt(ch) {
						hasDynText = true
					}
				}
			}
			if hasDynText && !domEl.IsUndefined() && !domEl.IsNull() {
				hydrateRawTextChildren(ctx, sc.rt, domEl, children)
			}
		}
	} else if lastDynItem >= 0 {
		prevRaw := sc.inRawText
		prevParent := sc.parentEl
		prevCur := sc.cur
		prevValid := sc.cursorValid
		prevSawText := sc.sawText

		if !domEl.IsUndefined() && !domEl.IsNull() {
			sc.parentEl = domEl
			sc.cur = domEl.Get("firstChild")
			sc.cursorValid = !sc.cur.IsUndefined() && !sc.cur.IsNull()
			sc.sawText = false
		} else {
			sc.cursorValid = false
			sc.sawText = false
		}

		for i := 0; i <= lastDynItem; i++ {
			item := el.Items[i]
			if item == nil {
				continue
			}
			ch, ok := item.(view.Node)
			if !ok {
				continue
			}
			childIsLast := i == lastDynItem
			if isStaticSubtree(ch, 0) {
				if !childIsLast {
					sc.skipStaticNode(ch)
				}
				continue
			}
			if err := sc.hydrateNode(ctx, ch, childIsLast); err != nil {
				sc.inRawText = prevRaw
				sc.parentEl = prevParent
				sc.cur = prevCur
				sc.cursorValid = prevValid
				sc.sawText = prevSawText
				return err
			}
		}

		sc.inRawText = prevRaw
		sc.parentEl = prevParent
		sc.cur = prevCur
		sc.cursorValid = prevValid
		sc.sawText = prevSawText
	}

	// Advance outer cursor past this element if caller has subsequent siblings.
	if nextValid {
		sc.cur = nextSib
		sc.cursorValid = !nextSib.IsUndefined() && !nextSib.IsNull()
		sc.sawText = false
	}

	if isDynamic {
		owner, _ := rx.OwnerFromContext(ctx)
		for _, bs := range bindSels {
			adopted := isSelectDirty(domEl)
			if adopted && bs.Write != nil {
				bs.Write(jsString(domEl.Get("value")))
			}
			bindSelectDirect(ctx, sc.rt, domEl, bs, adopted)
		}
		for _, rb := range refs {
			rb.Bind(wasmElHandle{el: domEl})
			if owner != nil {
				r := rb
				owner.OnCleanup(func() {
					r.Bind(nil)
				})
			}
		}
		for _, mh := range mounts {
			mh.Fn(ctx, wasmElHandle{el: domEl})
		}
		if devhook.Enabled {
			registerDevOwnerDOM(owner, domEl, el.Tag)
		}
	}
	return nil
}

func containsBindTextOrInt(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.CondNode:
		return n != nil
	case *view.SwitchNode:
		return n != nil
	case *view.ForNode:
		return n != nil
	case *view.ErrorBoundaryNode:
		return n != nil
	case *view.SuspenseNode:
		return n != nil
	case *view.AwaitNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && containsBindTextOrInt(child) {
				return true
			}
		}
	}
	return false
}

func (sc *scopeCursor) advanceRawTextScopes(node view.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				sc.advanceRawTextScopes(child)
			}
		}
	case *view.CondNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.SwitchNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.ForNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.ErrorBoundaryNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.SuspenseNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.PortalNode:
		if n != nil {
			sc.nextPortalID++
			_ = sc.nextScope()
		}
	case *view.AwaitNode:
		if n != nil && n.Poll != nil {
			sc.nextAwaitIdx++
		}
	}
}

func hydrateRawTextChildren(ctx context.Context, rt *wasmRuntime, domEl js.Value, children []view.Node) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var evalOwner *rx.Owner
	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if evalOwner != nil {
				evalOwner.Dispose()
				evalOwner = nil
			}
		})
	}

	first := true
	last := jsString(domEl.Get("textContent"))
	watchSafe(ctx, rt, func(t *rx.Track) {
		if evalOwner != nil {
			evalOwner.Dispose()
			evalOwner = nil
		}
		runCtx := ctx
		if parentOwner != nil {
			evalOwner = parentOwner.NewChild()
			runCtx = rx.WithOwner(ctx, evalOwner)
		}
		var b strings.Builder
		for _, ch := range children {
			evalRawTextNode(runCtx, rt, t, &b, ch)
		}
		next := b.String()
		if first {
			first = false
			if next == last {
				return
			}
		} else if next == last {
			return
		}
		last = next
		domEl.Set("textContent", next)
		if devhook.Enabled {
			notifyDevDOMUpdate(domEl, "text")
		}
	})
}

func evalRawTextNode(ctx context.Context, rt *wasmRuntime, t *rx.Track, b *strings.Builder, node view.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return
	case view.TextNode:
		b.WriteString(n.Content)
	case *view.TextNode:
		if n != nil {
			b.WriteString(n.Content)
		}
	case view.RawHTMLNode:
		b.WriteString(n.HTML)
	case *view.RawHTMLNode:
		if n != nil {
			b.WriteString(n.HTML)
		}
	case *view.BindTextNode:
		if n != nil && n.Eval != nil {
			b.WriteString(n.Eval(t))
		}
	case *view.BindIntNode:
		if n != nil && n.Eval != nil {
			writeInt(b, n.Eval(t))
		}
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if child, ok := item.(view.Node); ok {
				evalRawTextNode(ctx, rt, t, b, child)
			}
		}
	case *view.CondNode:
		if n == nil {
			return
		}
		cond := false
		if n.When != nil {
			cond = n.When(t)
		}
		if cond && n.Then != nil {
			evalRawTextNode(ctx, rt, t, b, n.Then(ctx))
		} else if !cond && n.Otherwise != nil {
			evalRawTextNode(ctx, rt, t, b, n.Otherwise(ctx))
		}
	case *view.SwitchNode:
		if n == nil || n.Eval == nil {
			return
		}
		_, renderFn := n.Eval(t)
		if renderFn != nil {
			evalRawTextNode(ctx, rt, t, b, renderFn(ctx))
		}
	case *view.ForNode:
		if n == nil {
			return
		}
		if n.RowsFast != nil {
			cur := n.RowsFast(t)
			for i := 0; i < cur.Len(); i++ {
				evalRawTextNode(ctx, rt, t, b, cur.Render(i, ctx))
			}
		} else if n.Rows != nil {
			for _, row := range n.Rows(t) {
				if row.Render != nil {
					evalRawTextNode(ctx, rt, t, b, row.Render(ctx))
				}
			}
		}
	case *view.ErrorBoundaryNode:
		if n == nil || n.Child == nil {
			return
		}
		var caught error
		var sub strings.Builder
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			evalRawTextNode(ctx, rt, t, &sub, n.Child(ctx))
		}()
		if caught != nil {
			rt.reportError(ctx, caught)
			if n.Fallback != nil {
				evalRawTextNode(ctx, rt, t, b, n.Fallback(caught, func() {}))
			}
		} else {
			b.WriteString(sub.String())
		}
	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			rt.reportError(ctx, err)
			return
		}
		if ready {
			evalRawTextNode(ctx, rt, t, b, resolved)
		}
	case *view.SuspenseNode:
		if n == nil || n.Child == nil {
			return
		}
		evalRawTextNode(ctx, rt, t, b, n.Child(ctx))
	}
}

func isSelectDirty(selEl js.Value) bool {
	opts := selEl.Get("options")
	if opts.IsUndefined() || opts.IsNull() {
		return false
	}
	n := jsInt(opts.Get("length"))
	for i := 0; i < n; i++ {
		opt := opts.Index(i)
		if jsBool(opt.Get("selected")) != jsBool(opt.Get("defaultSelected")) {
			return true
		}
	}
	return false
}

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
		if !hydrated {
			hydrated = true
			lastCond = next

			var renderFn func(context.Context) view.Node
			if next {
				renderFn = n.Then
			} else {
				renderFn = n.Otherwise
			}
			if renderFn == nil {
				return
			}
			branchOwner = parentOwner.NewChild()
			branchCtx := rx.WithOwner(ctx, branchOwner)
			node := renderFn(branchCtx)

			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			if err := sub.hydrateNode(branchCtx, node, true); err != nil {
				// Scoped subtree recovery without disturbing sibling subtrees.
				sc.rt.reportError(branchCtx, err)
				reportWasmHydrationFallback(branchCtx, sc.rt, scope, "", "", err)
				branchOwner.Dispose()
				removeBetweenMarkers(openC, closeC)
				branchOwner = parentOwner.NewChild()
				branchCtx = rx.WithOwner(ctx, branchOwner)
				p := closeC.Get("parentNode")
				_, _ = mountNode(branchCtx, sc.rt, p, closeC, renderFn(branchCtx))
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

		var renderFn func(context.Context) view.Node
		if next {
			renderFn = n.Then
		} else {
			renderFn = n.Otherwise
		}
		if renderFn == nil {
			return
		}
		branchOwner = parentOwner.NewChild()
		branchCtx := rx.WithOwner(ctx, branchOwner)
		p := closeC.Get("parentNode")
		_, _ = mountNode(branchCtx, sc.rt, p, closeC, renderFn(branchCtx))
	})

	return nil
}

func (sc *scopeCursor) hydrateSwitch(ctx context.Context, n *view.SwitchNode, isLast bool) error {
	if n.Eval == nil {
		return nil
	}
	scope := sc.nextScope()
	openC, closeC, ok := sc.findMarkerPair(scope, scope, isLast)
	if !ok {
		return newHydrateMismatch(scope, "switch-markers", "missing", "missing SwitchNode markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hydrated    bool
		lastIdx     = -2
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
		idx, renderFn := n.Eval(t)
		if !hydrated {
			hydrated = true
			lastIdx = idx
			if renderFn == nil {
				return
			}
			branchOwner = parentOwner.NewChild()
			branchCtx := rx.WithOwner(ctx, branchOwner)
			node := renderFn(branchCtx)

			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			if err := sub.hydrateNode(branchCtx, node, true); err != nil {
				sc.rt.reportError(branchCtx, err)
				reportWasmHydrationFallback(branchCtx, sc.rt, scope, "", "", err)
				branchOwner.Dispose()
				removeBetweenMarkers(openC, closeC)
				branchOwner = parentOwner.NewChild()
				branchCtx = rx.WithOwner(ctx, branchOwner)
				p := closeC.Get("parentNode")
				_, _ = mountNode(branchCtx, sc.rt, p, closeC, renderFn(branchCtx))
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
		p := closeC.Get("parentNode")
		_, _ = mountNode(branchCtx, sc.rt, p, closeC, renderFn(branchCtx))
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
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			for _, r := range rows {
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
		if p.IsUndefined() || p.IsNull() {
			p = closeC.Get("parentNode")
		}
		if !hydrated {
			hydrated = true
			if batched, ok := tryHydrateForBatch(ctx, sc, parentOwner, p, openC, closeC, scope, n, next); ok {
				rows = batched
				needTrimRowComments = len(rows) > 0
				return
			}
			rows = hydrateForInitialRows(ctx, sc, parentOwner, p, openC, closeC, scope, n, next)
			return
		}
		if needTrimRowComments {
			needTrimRowComments = false
			trimForRowComments(p, openC, closeC)
		}
		rows = reconcileFor(ctx, sc.rt, parentOwner, p, closeC, false, n, rows, next)
	})

	return nil
}

// batchElemRef identifies a DOM element inside a batched For row by element-only
// child indices so hydration requires zero per-row js.Value handles. Depth 0 (row
// root) and depth 1 (direct child cell) allocate zero heap memory.
type batchElemRef struct {
	batch  *domBatch
	rowIdx int
	depth  uint8
	child0 int32
	path   []int32
}

func (ref batchElemRef) resolve() js.Value {
	el := ref.batch.getEl(ref.rowIdx)
	if el.IsUndefined() || el.IsNull() {
		return el
	}
	if ref.depth == 0 {
		return el
	}
	if ref.depth == 1 {
		ch := el.Get("children")
		if ch.IsUndefined() || ch.IsNull() {
			return js.Undefined()
		}
		return ch.Index(int(ref.child0))
	}
	for _, idx := range ref.path {
		ch := el.Get("children")
		if ch.IsUndefined() || ch.IsNull() {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if el.IsUndefined() || el.IsNull() {
			return el
		}
	}
	return el
}

type forHydrateMeta struct {
	rt       *wasmRuntime
	batch    *domBatch
	forScope string
	keys     []string
}

func (m *forHydrateMeta) resolveElem(rowIdx int32, depth uint8, child0 int32, path []int32) js.Value {
	el := m.batch.getEl(int(rowIdx))
	if el.IsUndefined() || el.IsNull() {
		return el
	}
	if depth == 0 {
		return el
	}
	if depth == 1 {
		ch := el.Get("children")
		if ch.IsUndefined() || ch.IsNull() {
			return js.Undefined()
		}
		return ch.Index(int(child0))
	}
	for _, idx := range path {
		ch := el.Get("children")
		if ch.IsUndefined() || ch.IsNull() {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if el.IsUndefined() || el.IsNull() {
			return el
		}
	}
	return el
}

func (m *forHydrateMeta) resolveBindText(rowIdx int32, depth uint8, child0 int32, path []int32, openChildIdx, scopeIdx int32) js.Value {
	parentEl := m.resolveElem(rowIdx, depth, child0, path)
	if parentEl.IsUndefined() || parentEl.IsNull() {
		return js.Undefined()
	}
	keyEsc := ""
	if int(rowIdx) < len(m.keys) {
		keyEsc = escapeQueryKey(m.keys[rowIdx])
	}
	wantOpen := "$" + m.forScope + ":K:" + keyEsc + "." + strconv.Itoa(int(scopeIdx))
	var openC js.Value
	cn := parentEl.Get("childNodes")
	if !cn.IsUndefined() && !cn.IsNull() {
		cand := cn.Index(int(openChildIdx))
		if !cand.IsUndefined() && !cand.IsNull() && jsInt(cand.Get("nodeType")) == 8 && jsString(cand.Get("nodeValue")) == wantOpen {
			openC = cand
		}
	}
	if openC.IsUndefined() || openC.IsNull() {
		for cur := parentEl.Get("firstChild"); !cur.IsUndefined() && !cur.IsNull(); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == wantOpen {
				openC = cur
				break
			}
		}
	}
	if openC.IsUndefined() || openC.IsNull() {
		return js.Undefined()
	}
	sib := openC.Get("nextSibling")
	if !sib.IsUndefined() && !sib.IsNull() && jsInt(sib.Get("nodeType")) == 3 {
		return sib
	}
	tn := m.rt.js.newText("")
	parentEl.Call("insertBefore", tn, sib)
	return tn
}

const watcherPoolChunk = 128

type batchTextWatcher struct {
	meta         *forHydrateMeta
	evalFn       func(view.TrackToken) string
	last         string
	tn           js.Value
	path         []int32
	postOps      *[]func()
	rowIdx       int32
	child0       int32
	openChildIdx int32
	scopeIdx     int32
	depth        uint8
	doneFirst    bool
}

func (w *batchTextWatcher) run(t *rx.Track) {
	next := ""
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		if next == w.last {
			// Replace substring of innerHTML with app's own string so innerHTML can be GC'd.
			w.last = next
			w.postOps = nil
			return
		}
		w.last = next
		val := next
		if w.postOps != nil {
			*w.postOps = append(*w.postOps, func() {
				if w.tn.IsUndefined() {
					w.tn = w.meta.resolveBindText(w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx)
				}
				if !w.tn.IsUndefined() && !w.tn.IsNull() {
					w.tn.Set("nodeValue", val)
					if devhook.Enabled {
						notifyDevDOMUpdate(w.tn, "text")
					}
				}
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	if w.tn.IsUndefined() {
		w.tn = w.meta.resolveBindText(w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx)
	}
	if !w.tn.IsUndefined() && !w.tn.IsNull() {
		w.tn.Set("nodeValue", next)
		if devhook.Enabled {
			notifyDevDOMUpdate(w.tn, "text")
		}
	}
}

type batchIntWatcher struct {
	meta         *forHydrateMeta
	evalFn       func(view.TrackToken) int
	initRaw      string
	tn           js.Value
	path         []int32
	postOps      *[]func()
	last         int
	rowIdx       int32
	child0       int32
	openChildIdx int32
	scopeIdx     int32
	depth        uint8
	doneFirst    bool
}

func (w *batchIntWatcher) run(t *rx.Track) {
	next := 0
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = next
		if intMatchesASCII(next, w.initRaw) {
			w.initRaw = ""
			w.postOps = nil
			return
		}
		w.initRaw = ""
		val := intToString(next)
		if w.postOps != nil {
			*w.postOps = append(*w.postOps, func() {
				if w.tn.IsUndefined() {
					w.tn = w.meta.resolveBindText(w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx)
				}
				if !w.tn.IsUndefined() && !w.tn.IsNull() {
					w.tn.Set("nodeValue", val)
					if devhook.Enabled {
						notifyDevDOMUpdate(w.tn, "int")
					}
				}
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	if w.tn.IsUndefined() {
		w.tn = w.meta.resolveBindText(w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx)
	}
	if !w.tn.IsUndefined() && !w.tn.IsNull() {
		w.tn.Set("nodeValue", intToString(next))
		if devhook.Enabled {
			notifyDevDOMUpdate(w.tn, "int")
		}
	}
}

type batchAttrWatcher struct {
	meta      *forHydrateMeta
	evalFn    func(view.TrackToken) string
	attrName  string
	last      string
	el        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	isURL     bool
	doneFirst bool
}

func (w *batchAttrWatcher) run(t *rx.Track) {
	next := ""
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if w.isURL && next != "" {
		next, _ = sanitize.URL(next)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = next
		return
	}
	if next == w.last {
		return
	}
	w.last = next
	if w.el.IsUndefined() || w.el.IsNull() {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if w.el.IsUndefined() || w.el.IsNull() {
			return
		}
	}
	if next == "" {
		w.el.Call("removeAttribute", w.attrName)
	} else {
		w.el.Call("setAttribute", w.attrName, next)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "attr:"+w.attrName)
	}
}

type batchWhenWatcher struct {
	meta      *forHydrateMeta
	whenFn    func(view.TrackToken) bool
	cls       string
	el        js.Value
	cl        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	last      bool
	doneFirst bool
}

func (w *batchWhenWatcher) run(t *rx.Track) {
	on := false
	if w.whenFn != nil {
		on = w.whenFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = on
		return
	}
	if on == w.last {
		return
	}
	w.last = on
	if w.cls == "" {
		return
	}
	if w.cl.IsUndefined() {
		if w.el.IsUndefined() || w.el.IsNull() {
			w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
			if w.el.IsUndefined() || w.el.IsNull() {
				return
			}
		}
		w.cl = w.el.Get("classList")
	}
	w.cl.Call("toggle", w.cls, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "class")
	}
}

type batchBoolWatcher struct {
	meta      *forHydrateMeta
	evalFn    func(view.TrackToken) bool
	attrName  string
	el        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	last      bool
	doneFirst bool
}

func (w *batchBoolWatcher) run(t *rx.Track) {
	on := false
	if w.evalFn != nil {
		on = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = on
		return
	}
	if on == w.last {
		return
	}
	w.last = on
	if w.el.IsUndefined() || w.el.IsNull() {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if w.el.IsUndefined() || w.el.IsNull() {
			return
		}
	}
	setBoolDOMAttr(w.el, w.attrName, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "attr:"+w.attrName)
	}
}

type htmlRowScanner struct {
	sess         *hydrateSession
	meta         *forHydrateMeta
	batch        *domBatch
	rowOwner     *rx.Owner
	rowIdx       int32
	html         string
	pos          int
	endPos       int
	forScope     string
	keyEsc       string
	nextChildIdx int32
	postOps      *[]func()
	pathScratch  []int32

	textChunk *[watcherPoolChunk]batchTextWatcher
	textUsed  int
	intChunk  *[watcherPoolChunk]batchIntWatcher
	intUsed   int
	attrChunk *[watcherPoolChunk]batchAttrWatcher
	attrUsed  int
	whenChunk *[watcherPoolChunk]batchWhenWatcher
	whenUsed  int
	boolChunk *[watcherPoolChunk]batchBoolWatcher
	boolUsed  int
}

func (s *htmlRowScanner) allocTextWatcher() *batchTextWatcher {
	if s.textChunk == nil || s.textUsed == watcherPoolChunk {
		s.textChunk = new([watcherPoolChunk]batchTextWatcher)
		s.textUsed = 0
	}
	w := &s.textChunk[s.textUsed]
	s.textUsed++
	return w
}

func (s *htmlRowScanner) allocIntWatcher() *batchIntWatcher {
	if s.intChunk == nil || s.intUsed == watcherPoolChunk {
		s.intChunk = new([watcherPoolChunk]batchIntWatcher)
		s.intUsed = 0
	}
	w := &s.intChunk[s.intUsed]
	s.intUsed++
	return w
}

func (s *htmlRowScanner) allocAttrWatcher() *batchAttrWatcher {
	if s.attrChunk == nil || s.attrUsed == watcherPoolChunk {
		s.attrChunk = new([watcherPoolChunk]batchAttrWatcher)
		s.attrUsed = 0
	}
	w := &s.attrChunk[s.attrUsed]
	s.attrUsed++
	return w
}

func (s *htmlRowScanner) allocWhenWatcher() *batchWhenWatcher {
	if s.whenChunk == nil || s.whenUsed == watcherPoolChunk {
		s.whenChunk = new([watcherPoolChunk]batchWhenWatcher)
		s.whenUsed = 0
	}
	w := &s.whenChunk[s.whenUsed]
	s.whenUsed++
	return w
}

func (s *htmlRowScanner) allocBoolWatcher() *batchBoolWatcher {
	if s.boolChunk == nil || s.boolUsed == watcherPoolChunk {
		s.boolChunk = new([watcherPoolChunk]batchBoolWatcher)
		s.boolUsed = 0
	}
	w := &s.boolChunk[s.boolUsed]
	s.boolUsed++
	return w
}

func (s *htmlRowScanner) nextScopeIdx() int32 {
	i := s.nextChildIdx
	s.nextChildIdx++
	return i
}

func (s *htmlRowScanner) currentPath() (depth uint8, child0 int32, path []int32) {
	d := len(s.pathScratch)
	if d == 0 {
		return 0, 0, nil
	}
	if d == 1 {
		return 1, s.pathScratch[0], nil
	}
	cp := make([]int32, d)
	copy(cp, s.pathScratch)
	return 2, 0, cp
}

func (s *htmlRowScanner) currentElemRef() batchElemRef {
	d := len(s.pathScratch)
	if d == 0 {
		return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 0}
	}
	if d == 1 {
		return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 1, child0: s.pathScratch[0]}
	}
	cp := make([]int32, d)
	copy(cp, s.pathScratch)
	return batchElemRef{batch: s.batch, rowIdx: int(s.rowIdx), depth: 2, path: cp}
}

func (s *htmlRowScanner) scanElement(ctx context.Context, el *view.ElementNode) bool {
	if el == nil || (!el.SafeTag && !hydrateIsValidHTMLTag(el.Tag)) {
		return true
	}
	if hydrateIsRCDATAOrRAWTEXTTag(el.Tag) {
		return false
	}

	// Pass 1: zero-allocation classification of el.Items.
	var (
		isDynamic   bool
		hasDynChild bool
		needsFull   bool
	)
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr, view.StyleItem, view.ExternalClassItem:
			// Static metadata.
		case view.DynamicAttr:
			isDynamic = true
			if hydrateEqualFoldASCII(it.Name, "class") {
				needsFull = true
			}
		case view.DynamicBoolAttr, view.DynamicStyleItem:
			isDynamic = true
		case view.DynamicCSSVarItem, view.BindValueItem, view.BindCheckedItem,
			view.BindSelectItem, view.BindFilesItem, view.EventHandler,
			view.RefBinding, view.MountHook:
			isDynamic = true
			needsFull = true
		case view.HeadDirective, view.GlobalEventHandler:
			needsFull = true
		case view.Node:
			if !hasDynChild && !isStaticSubtree(it, 0) {
				hasDynChild = true
			}
		}
	}
	if devhook.Enabled && isDynamic {
		needsFull = true
	}

	attrStart, attrEnd, afterOpen, ok := matchOpenTag(s.html, s.pos, s.endPos, el.Tag)
	if !ok {
		return false
	}
	if isDynamic {
		elIdx := s.nextScopeIdx()
		if !attrSpanHasDataFWParts(s.html[attrStart:attrEnd], s.forScope, s.keyEsc, elIdx) {
			return false
		}
	}
	s.pos = afterOpen

	if !isDynamic && !needsFull {
		if hydrateIsVoidTag(el.Tag) {
			return true
		}
		if !hasDynChild {
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			return true
		}
		return s.scanElementChildren(ctx, el)
	}

	if !needsFull {
		// Ultra-fast zero-slice dynamic path (BindAttr / BindBoolAttr / css.When without BindClass/events/refs).
		depth, child0, path := s.currentPath()
		whenIdx := 0
		for _, item := range el.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.StyleItem:
				if cls := it.StyleClassName(); cls != "" {
					if s.sess.staticSeen == nil {
						s.sess.staticSeen = make(map[string]struct{}, 8)
					}
					if _, seen := s.sess.staticSeen[cls]; !seen {
						s.sess.staticSeen[cls] = struct{}{}
						s.sess.rt.css.ensureEntries(it.StyleEntries())
					}
				}
			case view.DynamicStyleItem:
				s.sess.ensureWhenStyle(it.ClassName, whenIdx, it.Entries)
				whenIdx++
				w := s.allocWhenWatcher()
				w.meta = s.meta
				w.whenFn = it.When
				w.cls = it.ClassName
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			case view.DynamicAttr:
				if sanitize.IsBlockedAttr(it.Name) {
					continue
				}
				w := s.allocAttrWatcher()
				w.meta = s.meta
				w.evalFn = it.Eval
				w.attrName = it.Name
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				w.isURL = sanitize.IsURLAttr(it.Name)
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			case view.DynamicBoolAttr:
				if sanitize.IsBlockedAttr(it.Name) {
					continue
				}
				w := s.allocBoolWatcher()
				w.meta = s.meta
				w.evalFn = it.Eval
				w.attrName = it.Name
				w.rowIdx = s.rowIdx
				w.depth = depth
				w.child0 = child0
				w.path = path
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			}
		}
		if hydrateIsVoidTag(el.Tag) {
			return true
		}
		if !hasDynChild {
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			return true
		}
		return s.scanElementChildren(ctx, el)
	}

	return s.scanDynamicElementFull(ctx, el, isDynamic, hasDynChild)
}

func (s *htmlRowScanner) scanElementChildren(ctx context.Context, el *view.ElementNode) bool {
	var childElemIdx int32
	var childNodeIdx int
	inTextRun := false
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		child, ok := item.(view.Node)
		if !ok {
			continue
		}
		if !s.scanChild(ctx, child, &childElemIdx, &childNodeIdx, &inTextRun) {
			return false
		}
	}
	afterClose, ok := matchCloseTag(s.html, s.pos, s.endPos, el.Tag)
	if !ok {
		return false
	}
	s.pos = afterClose
	return true
}

func (s *htmlRowScanner) scanDynamicElementFull(ctx context.Context, el *view.ElementNode, isDynamic, hasDynChild bool) bool {
	var (
		staticStyles   []view.StyleItem
		extClasses     []string
		staticClass    string
		hasStaticCls   bool
		dynClassItem   *view.DynamicAttr
		dynStyles      []view.DynamicStyleItem
		dynVars        []view.DynamicCSSVarItem
		dynAttrs       []view.DynamicAttr
		dynBools       []view.DynamicBoolAttr
		handlers       []view.EventHandler
		bindVals       []view.BindValueItem
		bindChks       []view.BindCheckedItem
		bindSels       []view.BindSelectItem
		bindFiles      []view.BindFilesItem
		refs           []view.RefBinding
		mounts         []view.MountHook
		headDirectives []view.HeadDirective
		globalHandlers []view.GlobalEventHandler
	)

	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if hydrateEqualFoldASCII(it.Name, "class") && it.Set && it.Value != "" {
				if hasStaticCls {
					staticClass += " " + it.Value
				} else {
					staticClass = it.Value
					hasStaticCls = true
				}
			}
		case view.DynamicAttr:
			if sanitize.IsBlockedAttr(it.Name) {
				continue
			}
			if hydrateEqualFoldASCII(it.Name, "class") {
				cp := it
				dynClassItem = &cp
			} else {
				dynAttrs = append(dynAttrs, it)
			}
		case view.DynamicBoolAttr:
			if !sanitize.IsBlockedAttr(it.Name) {
				dynBools = append(dynBools, it)
			}
		case view.BindValueItem:
			bindVals = append(bindVals, it)
		case view.BindCheckedItem:
			bindChks = append(bindChks, it)
		case view.BindSelectItem:
			bindSels = append(bindSels, it)
		case view.BindFilesItem:
			bindFiles = append(bindFiles, it)
		case view.EventHandler:
			handlers = append(handlers, it)
		case view.RefBinding:
			refs = append(refs, it)
		case view.MountHook:
			mounts = append(mounts, it)
		case view.StyleItem:
			staticStyles = append(staticStyles, it)
		case view.ExternalClassItem:
			if it.ClassName != "" {
				extClasses = append(extClasses, it.ClassName)
			}
		case view.DynamicStyleItem:
			dynStyles = append(dynStyles, it)
		case view.DynamicCSSVarItem:
			dynVars = append(dynVars, it)
		case view.HeadDirective:
			headDirectives = append(headDirectives, it)
		case view.GlobalEventHandler:
			globalHandlers = append(globalHandlers, it)
		}
	}

	if len(headDirectives) > 0 {
		hds := headDirectives
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, hd := range hds {
				rt.head.apply(ctx, hd)
			}
		})
	}
	if len(globalHandlers) > 0 {
		ghs := globalHandlers
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, gh := range ghs {
				rt.events.attachGlobal(ctx, gh)
			}
		})
	}

	if isDynamic {
		ref := s.currentElemRef()
		var cachedEl js.Value
		getEl := func() js.Value {
			if cachedEl.IsUndefined() || cachedEl.IsNull() {
				cachedEl = ref.resolve()
			}
			return cachedEl
		}

		var baseClassStr string
		if len(staticStyles) > 0 {
			cls := s.sess.ensureStaticStyles(staticStyles)
			if dynClassItem != nil {
				var baseClasses []string
				if cls != "" {
					baseClasses = append(baseClasses, cls)
				}
				baseClasses = append(baseClasses, extClasses...)
				if hasStaticCls {
					baseClasses = append(baseClasses, staticClass)
				}
				baseClassStr = strings.Join(baseClasses, " ")
			}
		} else if dynClassItem != nil {
			if len(extClasses) == 0 {
				baseClassStr = staticClass
			} else {
				baseClasses := make([]string, 0, len(extClasses)+1)
				baseClasses = append(baseClasses, extClasses...)
				if hasStaticCls {
					baseClasses = append(baseClasses, staticClass)
				}
				baseClassStr = strings.Join(baseClasses, " ")
			}
		}

		var whenFlags []bool
		var whenClasses []string
		if dynClassItem != nil && len(dynStyles) > 0 {
			whenFlags = make([]bool, len(dynStyles))
			whenClasses = make([]string, len(dynStyles))
		}
		for idx, ds := range dynStyles {
			i := idx
			s.sess.ensureWhenStyle(ds.ClassName, idx, ds.Entries)
			cls := ds.ClassName
			if whenClasses != nil {
				whenClasses[i] = cls
			}
			whenFn := ds.When
			first := true
			last := false
			var cl js.Value
			rxinternal.WatchWithOwner(s.rowOwner, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if first {
					first = false
					last = on
					if whenFlags != nil {
						whenFlags[i] = on
					}
					return
				}
				if on == last {
					return
				}
				last = on
				if whenFlags != nil {
					whenFlags[i] = on
				}
				if cls != "" {
					elJS := getEl()
					if !elJS.IsUndefined() && !elJS.IsNull() {
						if cl.IsUndefined() {
							cl = elJS.Get("classList")
						}
						cl.Call("toggle", cls, on)
						if devhook.Enabled {
							notifyDevDOMUpdate(elJS, "class")
						}
					}
				}
			})
		}

		if dynClassItem != nil {
			evalFn := dynClassItem.Eval
			first := true
			last := ""
			rxinternal.WatchWithOwner(s.rowOwner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if first {
					first = false
					last = next
					return
				}
				if next == last {
					return
				}
				last = next
				elJS := getEl()
				if elJS.IsUndefined() || elJS.IsNull() {
					return
				}
				combined := joinNonEmpty(baseClassStr, next)
				for i, on := range whenFlags {
					if on && whenClasses[i] != "" {
						combined = joinNonEmpty(combined, whenClasses[i])
					}
				}
				if combined == "" {
					elJS.Call("removeAttribute", "class")
				} else {
					setElementClass(elJS, combined)
				}
				if devhook.Enabled {
					notifyDevDOMUpdate(elJS, "class")
				}
			})
		}

		depth, child0, path := s.currentPath()
		for _, da := range dynAttrs {
			w := s.allocAttrWatcher()
			w.meta = s.meta
			w.evalFn = da.Eval
			w.attrName = da.Name
			w.rowIdx = s.rowIdx
			w.depth = depth
			w.child0 = child0
			w.path = path
			w.isURL = sanitize.IsURLAttr(da.Name)
			rxinternal.WatchWithOwner(s.rowOwner, w.run)
		}

		for _, db := range dynBools {
			w := s.allocBoolWatcher()
			w.meta = s.meta
			w.evalFn = db.Eval
			w.attrName = db.Name
			w.rowIdx = s.rowIdx
			w.depth = depth
			w.child0 = child0
			w.path = path
			rxinternal.WatchWithOwner(s.rowOwner, w.run)
		}

		if len(dynVars) > 0 {
			var styleObj js.Value
			for _, dv := range dynVars {
				varName := dv.VarName
				evalFn := dv.Eval
				first := true
				last := ""
				rxinternal.WatchWithOwner(s.rowOwner, func(t *rx.Track) {
					next := ""
					if evalFn != nil {
						next = evalFn(t)
					}
					if first {
						first = false
						last = next
						return
					}
					if next == last {
						return
					}
					last = next
					elJS := getEl()
					if elJS.IsUndefined() || elJS.IsNull() {
						return
					}
					if styleObj.IsUndefined() {
						styleObj = elJS.Get("style")
					}
					styleObj.Call("setProperty", varName, next)
					if devhook.Enabled {
						notifyDevDOMUpdate(elJS, "cssvar:"+varName)
					}
				})
			}
		}

		if len(handlers) > 0 || len(bindVals) > 0 || len(bindChks) > 0 || len(bindFiles) > 0 {
			rt := s.sess.rt
			hs, bvs, bcs, bfs := handlers, bindVals, bindChks, bindFiles
			*s.postOps = append(*s.postOps, func() {
				elJS := getEl()
				if elJS.IsUndefined() || elJS.IsNull() {
					return
				}
				for _, h := range hs {
					rt.events.attachHandler(ctx, elJS, h)
				}
				for _, bv := range bvs {
					cur := jsString(elJS.Get("value"))
					def := jsString(elJS.Get("defaultValue"))
					adopted := cur != def
					if adopted && bv.Write != nil {
						bv.Write(cur)
					}
					bindValueDirect(ctx, rt, elJS, bv, adopted)
				}
				for _, bc := range bcs {
					cur := jsBool(elJS.Get("checked"))
					def := jsBool(elJS.Get("defaultChecked"))
					adopted := cur != def
					if adopted && bc.Write != nil {
						bc.Write(cur)
					}
					bindCheckedDirect(ctx, rt, elJS, bc, adopted)
				}
				for _, bf := range bfs {
					if bf.OnFiles != nil {
						onFiles := bf.OnFiles
						rt.events.attachBindChange(ctx, elJS, func(target js.Value) {
							onFiles(target.Get("files"))
						})
					}
				}
			})
		}

		if len(bindSels) > 0 || len(refs) > 0 || len(mounts) > 0 || devhook.Enabled {
			rt := s.sess.rt
			bss, rbs, mhs := bindSels, refs, mounts
			tag := el.Tag
			defer func() {
				*s.postOps = append(*s.postOps, func() {
					elJS := getEl()
					if elJS.IsUndefined() || elJS.IsNull() {
						return
					}
					owner, _ := rx.OwnerFromContext(ctx)
					for _, bs := range bss {
						adopted := isSelectDirty(elJS)
						if adopted && bs.Write != nil {
							bs.Write(jsString(elJS.Get("value")))
						}
						bindSelectDirect(ctx, rt, elJS, bs, adopted)
					}
					for _, rb := range rbs {
						rb.Bind(wasmElHandle{el: elJS})
						if owner != nil {
							r := rb
							owner.OnCleanup(func() {
								r.Bind(nil)
							})
						}
					}
					for _, mh := range mhs {
						mh.Fn(ctx, wasmElHandle{el: elJS})
					}
					if devhook.Enabled {
						registerDevOwnerDOM(owner, elJS, tag)
					}
				})
			}()
		}
	}

	if hydrateIsVoidTag(el.Tag) {
		return true
	}

	if !hasDynChild {
		afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
		if afterClose < 0 {
			return false
		}
		s.pos = afterClose
		return true
	}

	return s.scanElementChildren(ctx, el)
}

func (s *htmlRowScanner) scanChild(ctx context.Context, node view.Node, childElemIdx *int32, childNodeIdx *int, inTextRun *bool) bool {
	if node == nil {
		return true
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return true

	case view.TextNode:
		if n.Content == "" {
			return true
		}
		if !*inTextRun {
			*inTextRun = true
			*childNodeIdx++
		}
		if s.pos < s.endPos && s.html[s.pos] != '<' {
			rel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
			if rel < 0 {
				return false
			}
			s.pos += rel
		}
		return true

	case *view.TextNode:
		if n == nil || n.Content == "" {
			return true
		}
		if !*inTextRun {
			*inTextRun = true
			*childNodeIdx++
		}
		if s.pos < s.endPos && s.html[s.pos] != '<' {
			rel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
			if rel < 0 {
				return false
			}
			s.pos += rel
		}
		return true

	case *view.FragmentNode:
		if n == nil {
			return true
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt := s.sess.rt
				h := hd
				*s.postOps = append(*s.postOps, func() {
					rt.head.apply(ctx, h)
				})
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				rt := s.sess.rt
				g := gh
				*s.postOps = append(*s.postOps, func() {
					rt.events.attachGlobal(ctx, g)
				})
				continue
			}
			if ch, ok := item.(view.Node); ok {
				if !s.scanChild(ctx, ch, childElemIdx, childNodeIdx, inTextRun) {
					return false
				}
			}
		}
		return true

	case *view.ElementNode:
		if n == nil || (!n.SafeTag && !hydrateIsValidHTMLTag(n.Tag)) {
			return true
		}
		*inTextRun = false
		idx := *childElemIdx
		*childElemIdx++
		*childNodeIdx++
		s.pathScratch = append(s.pathScratch, idx)
		ok := s.scanElement(ctx, n)
		s.pathScratch = s.pathScratch[:len(s.pathScratch)-1]
		return ok

	case *view.BindTextNode:
		if n == nil {
			return true
		}
		*inTextRun = false
		scopeIdx := s.nextScopeIdx()
		afterOpen, ok := matchScopeComment(s.html, s.pos, s.endPos, '$', s.forScope, s.keyEsc, scopeIdx)
		if !ok {
			return false
		}
		openChildIdx := *childNodeIdx
		*childNodeIdx++
		s.pos = afterOpen

		closeRel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
		if closeRel < 0 {
			return false
		}
		rawText := s.html[s.pos : s.pos+closeRel]
		afterClose, ok := matchScopeComment(s.html, s.pos+closeRel, s.endPos, '/', s.forScope, s.keyEsc, scopeIdx)
		if !ok {
			return false
		}
		if len(rawText) > 0 {
			*childNodeIdx++
		}
		*childNodeIdx++
		s.pos = afterClose

		depth, child0, path := s.currentPath()
		w := s.allocTextWatcher()
		w.meta = s.meta
		w.evalFn = n.Eval
		w.last = unescapeInnerHTMLText(rawText)
		w.rowIdx = s.rowIdx
		w.depth = depth
		w.child0 = child0
		w.path = path
		w.openChildIdx = int32(openChildIdx)
		w.scopeIdx = scopeIdx
		w.postOps = s.postOps
		rxinternal.WatchWithOwner(s.rowOwner, w.run)
		return true

	case *view.BindIntNode:
		if n == nil {
			return true
		}
		*inTextRun = false
		scopeIdx := s.nextScopeIdx()
		afterOpen, ok := matchScopeComment(s.html, s.pos, s.endPos, '$', s.forScope, s.keyEsc, scopeIdx)
		if !ok {
			return false
		}
		openChildIdx := *childNodeIdx
		*childNodeIdx++
		s.pos = afterOpen

		closeRel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
		if closeRel < 0 {
			return false
		}
		rawText := s.html[s.pos : s.pos+closeRel]
		afterClose, ok := matchScopeComment(s.html, s.pos+closeRel, s.endPos, '/', s.forScope, s.keyEsc, scopeIdx)
		if !ok {
			return false
		}
		if len(rawText) > 0 {
			*childNodeIdx++
		}
		*childNodeIdx++
		s.pos = afterClose

		depth, child0, path := s.currentPath()
		w := s.allocIntWatcher()
		w.meta = s.meta
		w.evalFn = n.Eval
		w.initRaw = rawText
		w.rowIdx = s.rowIdx
		w.depth = depth
		w.child0 = child0
		w.path = path
		w.openChildIdx = int32(openChildIdx)
		w.scopeIdx = scopeIdx
		w.postOps = s.postOps
		rxinternal.WatchWithOwner(s.rowOwner, w.run)
		return true

	default:
		// Control-flow boundaries (Cond, Switch, For, Suspense, Await, Portal,
		// ErrorBoundary) or RawHTML inside a row fall back to the cursor hydrator.
		return false
	}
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
	if parent.IsUndefined() || parent.IsNull() {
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

	scanner := htmlRowScanner{
		sess:        sc.sess,
		meta:        meta,
		batch:       batch,
		html:        html,
		endPos:      endPos,
		forScope:    scope,
		postOps:     &postOps,
		pathScratch: make([]int32, 0, 4),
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
		if !ok || elNode == nil || (!elNode.SafeTag && !hydrateIsValidHTMLTag(elNode.Tag)) {
			return rollback()
		}

		scanner.rowOwner = ro
		scanner.rowIdx = int32(i)
		scanner.pos = pos
		scanner.keyEsc = escKey
		scanner.nextChildIdx = 0
		scanner.pathScratch = scanner.pathScratch[:0]

		if !scanner.scanElement(rCtx, elNode) {
			return rollback()
		}
		pos = scanner.pos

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

func trimForRowComments(parent, openC, closeC js.Value) {
	if parent.IsUndefined() || parent.IsNull() {
		return
	}
	for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); {
		next := cur.Get("nextSibling")
		if jsInt(cur.Get("nodeType")) == 8 {
			parent.Call("removeChild", cur)
		}
		cur = next
	}
}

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
	rowCount := 0
	if specs != nil {
		rowCount = specs.Len()
	}
	if rowCount == 0 {
		if !openC.Get("nextSibling").Equal(closeC) {
			removeBetweenMarkers(openC, closeC)
		}
		return nil
	}

	idx := sc.sess.ensureIndex()
	closeMarkerText := "/" + scope + ":K"
	rowSlab := make([]mountedForRow, rowCount)
	out := make([]*mountedForRow, rowCount)
	prevBoundary := openC
	var prevRowClose js.Value

	for i := 0; i < rowCount; i++ {
		key := specs.Key(i)
		escKey := escapeQueryKey(key)
		rowScope := scope + ":K:" + escKey
		rowOpen, ok := idx.openMarkers[rowScope]
		if !ok {
			// Fallback: rebuild entire list cleanly in place if SSR keys diverged.
			for j := 0; j < i; j++ {
				if out[j] != nil && out[j].owner != nil {
					out[j].owner.Dispose()
				}
			}
			err := newHydrateMismatch(rowScope, "for-row-marker", "missing", "missing ForRow marker "+rowScope)
			sc.rt.reportError(ctx, err)
			reportWasmHydrationFallback(ctx, sc.rt, rowScope, "for-row-marker", "missing", err)
			removeBetweenMarkers(openC, closeC)
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, specs, true)
		}

		// Verify rowOpen appears in DOM order between prevBoundary and closeC.
		foundInOrder := false
		for cur := prevBoundary.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
			if cur.Equal(rowOpen) {
				foundInOrder = true
				break
			}
		}
		if !foundInOrder {
			for j := 0; j < i; j++ {
				if out[j] != nil && out[j].owner != nil {
					out[j].owner.Dispose()
				}
			}
			err := newHydrateMismatch(rowScope, "for-row-marker", "out-of-order", "out-of-order ForRow marker "+rowScope)
			sc.rt.reportError(ctx, err)
			reportWasmHydrationFallback(ctx, sc.rt, rowScope, "for-row-marker", "out-of-order", err)
			removeBetweenMarkers(openC, closeC)
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, specs, true)
		}

		rowClose := findClosingCommentAfter(rowOpen, closeMarkerText, closeC)
		if rowClose.IsUndefined() || rowClose.IsNull() {
			for j := 0; j < i; j++ {
				if out[j] != nil && out[j].owner != nil {
					out[j].owner.Dispose()
				}
			}
			err := newHydrateMismatch(rowScope, "for-row-close-marker", "missing", "missing closing ForRow marker "+rowScope)
			sc.rt.reportError(ctx, err)
			reportWasmHydrationFallback(ctx, sc.rt, rowScope, "for-row-close-marker", "missing", err)
			removeBetweenMarkers(openC, closeC)
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, specs, true)
		}

		// Remove any stale leading or interstitial DOM nodes between prevBoundary and rowOpen.
		if !prevBoundary.Get("nextSibling").Equal(rowOpen) {
			removeBetweenMarkers(prevBoundary, rowOpen)
		}
		if !prevRowClose.IsUndefined() && !prevRowClose.IsNull() {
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
			mr, _ := mountNode(rCtx, sc.rt, parent, rowClose, rNode)
			rowSlab[i] = mountedForRow{
				key:         key,
				owner:       ro,
				nodes:       mr.nodes,
				rootElemIdx: -1,
			}
			out[i] = &rowSlab[i]
		} else {
			if !firstRowNode.IsUndefined() && !firstRowNode.IsNull() && !firstRowNode.Equal(rowClose) && firstRowNode.Get("nextSibling").Equal(rowClose) {
				rowSlab[i] = mountedForRow{
					key:         key,
					owner:       ro,
					rootEl:      firstRowNode,
					rootElemIdx: -1,
				}
			} else {
				mr := collectNodesBetween(rowOpen, rowClose)
				rowSlab[i] = mountedForRow{
					key:         key,
					owner:       ro,
					nodes:       mr.nodes,
					rootElemIdx: -1,
				}
			}
			out[i] = &rowSlab[i]
		}

		// Remove rowOpen now and keep rowClose as prevBoundary until the next
		// matched row (or end of loop) so stale interstitial/trailing nodes can be trimmed.
		parent.Call("removeChild", rowOpen)
		prevBoundary = rowClose
		prevRowClose = rowClose

		if fn.OnRowMount != nil {
			fn.OnRowMount(key, out[i].handle())
		}
	}

	if !prevBoundary.Get("nextSibling").Equal(closeC) {
		removeBetweenMarkers(prevBoundary, closeC)
	}
	if !prevRowClose.IsUndefined() && !prevRowClose.IsNull() {
		parent.Call("removeChild", prevRowClose)
	}

	return out
}

func (sc *scopeCursor) hydrateErrorBoundary(ctx context.Context, n *view.ErrorBoundaryNode, isLast bool) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}
	openC, closeC, ok := sc.findMarkerPair("eb:"+scope, "$eb:"+scope, isLast)
	if !ok {
		return newHydrateMismatch(scope, "error-boundary-markers", "missing", "missing ErrorBoundary markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	resetSig := rx.New(0)

	var (
		subOwner          *rx.Owner
		subRange          mountedRange
		inError           bool
		hydrated          bool
		initialHydrateErr error
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
		})
	}

	var showFallback func(err error)
	resetFn := func() {
		resetSig.Update(func(v int) int { return v + 1 })
	}

	showFallback = func(err error) {
		if inError {
			return
		}
		inError = true
		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		sc.rt.reportError(ctx, err)
		if n.Fallback == nil {
			return
		}
		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		fbCtx := rx.WithOwner(ctx, subOwner)
		fbNode := n.Fallback(err, resetFn)
		p := closeC.Get("parentNode")
		subRange, _ = mountNode(fbCtx, sc.rt, p, closeC, fbNode)
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = resetSig.Get(t)
		inError = false

		if !hydrated {
			hydrated = true
			if parentOwner != nil {
				subOwner = parentOwner.NewChild()
			} else {
				_, subOwner = rx.NewRootContext(ctx)
			}
			subOwner.SetErrorHandler(func(err error) bool {
				showFallback(err)
				return true
			})
			childCtx := rx.WithOwner(ctx, subOwner)

			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			var caught error
			var hErr error
			func() {
				defer func() {
					if r := recover(); r != nil {
						caught = recoverToPanicError(r)
					}
				}()
				hErr = sub.hydrateNode(childCtx, n.Child(childCtx), true)
			}()
			if caught != nil {
				showFallback(caught)
				return
			}
			if inError {
				return
			}
			if hErr != nil {
				if subOwner != nil {
					subOwner.Dispose()
					subOwner = nil
				}
				initialHydrateErr = hErr
				return
			}
			subRange = collectNodesBetween(openC, closeC)
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		subOwner.SetErrorHandler(func(err error) bool {
			showFallback(err)
			return true
		})
		childCtx := rx.WithOwner(ctx, subOwner)

		var caught error
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			p := closeC.Get("parentNode")
			subRange, _ = mountNode(childCtx, sc.rt, p, closeC, n.Child(childCtx))
		}()
		if caught != nil {
			showFallback(caught)
		}
	})

	return initialHydrateErr
}

func (sc *scopeCursor) hydrateAwait(ctx context.Context, n *view.AwaitNode, isLast bool) error {
	if n == nil || n.Poll == nil {
		return nil
	}
	awaitID := sc.nextAwaitIdx
	sc.nextAwaitIdx++
	awKey := "aw:" + sc.scopePrefix + ":" + strconv.Itoa(awaitID)
	openC, closeC, ok := sc.findMarkerPair(awKey, "$"+awKey, isLast)

	if !ok {
		var hydrated bool
		var initialErr error
		watchSafe(ctx, sc.rt, func(t *rx.Track) {
			ready, err, resolved := n.Poll(ctx, t)
			if err != nil {
				if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.ReportError(err) {
					return
				}
				sc.rt.reportError(ctx, err)
				return
			}
			if !hydrated {
				hydrated = true
				if ready {
					initialErr = sc.hydrateNode(ctx, resolved, isLast)
				}
			}
		})
		return initialErr
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	tracker, hasTracker := rx.Use(ctx, suspenseTrackerKey)
	var trackID uint64
	if hasTracker && tracker != nil {
		trackID = tracker.alloc()
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				tracker.setPending(trackID, false)
			})
		}
	}

	var (
		subOwner   *rx.Owner
		subRange   mountedRange
		hydrated   bool
		initialErr error
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
		})
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			if hasTracker && tracker != nil {
				tracker.setPending(trackID, false)
			}
			if parentOwner != nil && parentOwner.ReportError(err) {
				return
			}
			sc.rt.reportError(ctx, err)
			return
		}
		if !hydrated {
			hydrated = true
			if !ready {
				subRange = collectNodesBetween(openC, closeC)
				return
			}
			if parentOwner != nil {
				subOwner = parentOwner.NewChild()
			} else {
				_, subOwner = rx.NewRootContext(ctx)
			}
			subCtx := rx.WithOwner(ctx, subOwner)
			prevCur := sc.cur
			prevValid := sc.cursorValid
			prevSawText := sc.sawText
			sc.cur = openC.Get("nextSibling")
			sc.cursorValid = !sc.cur.IsUndefined() && !sc.cur.IsNull()
			sc.sawText = false
			hErr := sc.hydrateNode(subCtx, resolved, true)
			sc.cur = prevCur
			sc.cursorValid = prevValid
			sc.sawText = prevSawText
			if hErr != nil {
				sc.rt.reportError(subCtx, hErr)
				reportWasmHydrationFallback(subCtx, sc.rt, awKey, "", "", hErr)
				if subOwner != nil {
					subOwner.Dispose()
				}
				removeBetweenMarkers(openC, closeC)
				if parentOwner != nil {
					subOwner = parentOwner.NewChild()
				} else {
					_, subOwner = rx.NewRootContext(ctx)
				}
				subCtx = rx.WithOwner(ctx, subOwner)
				p := closeC.Get("parentNode")
				subRange, _ = mountNode(subCtx, sc.rt, p, closeC, resolved)
			} else {
				subRange = collectNodesBetween(openC, closeC)
			}
			return
		}

		if !ready {
			if hasTracker && tracker != nil {
				tracker.setPending(trackID, true)
			}
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			removeBetweenMarkers(openC, closeC)
			subRange.nodes = nil
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		subCtx := rx.WithOwner(ctx, subOwner)
		p := closeC.Get("parentNode")
		subRange, _ = mountNode(subCtx, sc.rt, p, closeC, resolved)
		if hasTracker && tracker != nil {
			tracker.setPending(trackID, false)
		}
	})

	return initialErr
}

var (
	streamHydratorsMu sync.Mutex
	streamHydrators   = make(map[*wasmRuntime]map[string]func())
)

func registerChunkHydrator(rt *wasmRuntime, id string, fn func()) {
	if rt == nil || id == "" || fn == nil {
		return
	}
	streamHydratorsMu.Lock()
	m := streamHydrators[rt]
	if m == nil {
		m = make(map[string]func(), 4)
		streamHydrators[rt] = m
	}
	m[id] = fn
	streamHydratorsMu.Unlock()
}

func unregisterChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	streamHydratorsMu.Lock()
	if m := streamHydrators[rt]; m != nil {
		delete(m, id)
	}
	streamHydratorsMu.Unlock()
}

func invokeChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	streamHydratorsMu.Lock()
	var fn func()
	if m := streamHydrators[rt]; m != nil {
		fn = m[id]
		delete(m, id)
	}
	streamHydratorsMu.Unlock()
	if fn != nil {
		fn()
	}
}

func cleanupStreamHydrators(rt *wasmRuntime) {
	if rt == nil {
		return
	}
	streamHydratorsMu.Lock()
	delete(streamHydrators, rt)
	streamHydratorsMu.Unlock()
}

func (sc *scopeCursor) hydrateSuspense(ctx context.Context, n *view.SuspenseNode, isLast bool) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}

	openC, closeC, hasMarkers := sc.findMarkerPair("sus:"+scope, "$sus:"+scope, isLast)

	var susID string
	var susEl js.Value
	if hasMarkers {
		for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 1 {
				if attr := cur.Call("getAttribute", "data-fw-suspense"); attr.Type() == js.TypeString {
					if id := attr.String(); id != "" {
						if sc.sess.idx != nil {
							if el, ok := sc.sess.idx.suspense[id]; ok && !el.IsUndefined() && !el.IsNull() {
								susID = id
								susEl = el
							} else {
								susID = id
								susEl = cur
							}
						} else {
							susID = id
							susEl = cur
						}
						break
					}
				}
			}
		}
	}

	if susID != "" && !susEl.IsUndefined() && !susEl.IsNull() {
		parentOwner, _ := rx.OwnerFromContext(ctx)
		registerChunkHydrator(sc.rt, susID, func() {
			if parentOwner != nil && parentOwner.Disposed() {
				return
			}
			p := closeC.Get("parentNode")
			if p.IsUndefined() || p.IsNull() {
				return
			}
			chunkIdx := buildRangeDOMIndex(sc.rt, openC, closeC)
			var childOwner *rx.Owner
			if parentOwner != nil {
				childOwner = parentOwner.NewChild()
			} else {
				_, childOwner = rx.NewRootContext(ctx)
			}
			childCtx := rx.WithOwner(ctx, childOwner)
			subSess := &hydrateSession{
				rt:     sc.rt,
				rootEl: p,
				idx:    chunkIdx,
			}
			sub := &scopeCursor{
				rt:          sc.rt,
				sess:        subSess,
				scopePrefix: scope,
				parentEl:    p,
				cur:         openC.Get("nextSibling"),
				cursorValid: true,
			}
			if err := sub.hydrateNode(childCtx, n.Child(childCtx), true); err != nil {
				sc.rt.reportError(childCtx, err)
				reportWasmHydrationFallback(childCtx, sc.rt, scope, "", "", err)
				if childOwner != nil {
					childOwner.Dispose()
				}
				removeBetweenMarkers(openC, closeC)
				if parentOwner != nil {
					childOwner = parentOwner.NewChild()
				} else {
					_, childOwner = rx.NewRootContext(ctx)
				}
				childCtx = rx.WithOwner(ctx, childOwner)
				_, _ = mountNode(childCtx, sc.rt, p, closeC, n.Child(childCtx))
			}
		})
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				unregisterChunkHydrator(sc.rt, susID)
			})
		}
		return nil
	}

	if hasMarkers {
		sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
		return sub.hydrateNode(ctx, n.Child(ctx), true)
	}
	sub := sc.fork(scope)
	return sub.hydrateNode(ctx, n.Child(ctx), true)
}

// Streaming SSR MutationObserver

func applyStreamScriptNode(rt *wasmRuntime, node js.Value) bool {
	if node.IsUndefined() || node.IsNull() || jsInt(node.Get("nodeType")) != 1 {
		return false
	}
	if strings.ToUpper(jsString(node.Get("tagName"))) != "SCRIPT" {
		return false
	}
	if id := jsString(node.Call("getAttribute", "data-fw-css-chunk")); id != "" {
		raw := jsString(node.Get("textContent"))
		applyCSSChunkJSON(rt, raw)
		removeDOMNode(node)
		return true
	}
	if key := jsString(node.Call("getAttribute", "data-fw-res")); key != "" {
		raw := jsString(node.Get("textContent"))
		if raw != "" {
			rxinternal.SetBootData(rt.rxRT, key, []byte(raw))
		}
		removeDOMNode(node)
		return true
	}
	return false
}

func applyExistingStreamScripts(rt *wasmRuntime) {
	if rt == nil || rt.js.doc.IsUndefined() || rt.js.doc.IsNull() {
		return
	}
	scripts := rt.js.doc.Call("querySelectorAll", "script[data-fw-css-chunk], script[data-fw-res]")
	if scripts.IsUndefined() || scripts.IsNull() {
		return
	}
	n := jsInt(scripts.Get("length"))
	for i := 0; i < n; i++ {
		applyStreamScriptNode(rt, scripts.Index(i))
	}
}

func startStreamObserver(ctx context.Context, rt *wasmRuntime) {
	if !rt.js.win.IsUndefined() && !rt.js.win.IsNull() {
		if disconnectPre := rt.js.win.Get("__FW_DISCONNECT_STREAM_SWAP__"); disconnectPre.Type() == js.TypeFunction {
			disconnectPre.Invoke()
		}
	}

	doc := rt.js.doc
	body := doc.Get("body")
	if body.IsUndefined() || body.IsNull() {
		return
	}

	applyScript := func(node js.Value) bool {
		return applyStreamScriptNode(rt, node)
	}

	applyTemplate := func(node js.Value) {
		if node.IsUndefined() || node.IsNull() || jsInt(node.Get("nodeType")) != 1 {
			return
		}
		if strings.ToUpper(jsString(node.Get("tagName"))) != "TEMPLATE" {
			return
		}
		if id := jsString(node.Call("getAttribute", "data-fw-chunk")); id != "" {
			target := doc.Call("querySelector", `[data-fw-suspense="`+escapeAttrSelector(id)+`"]`)
			if !target.IsUndefined() && !target.IsNull() {
				content := node.Get("content")
				target.Call("replaceWith", content)
				invokeChunkHydrator(rt, id)
			} else {
				unregisterChunkHydrator(rt, id)
			}
			removeDOMNode(node)
			return
		}
		if id := jsString(node.Call("getAttribute", "data-fw-err")); id != "" {
			target := doc.Call("querySelector", `[data-fw-suspense="`+escapeAttrSelector(id)+`"]`)
			if !target.IsUndefined() && !target.IsNull() {
				target.Set("textContent", "Error loading content")
			}
			unregisterChunkHydrator(rt, id)
			rt.reportError(ctx, errcode.New(errcode.ConcPanic, "deferred suspense chunk error: "+jsString(node.Get("innerHTML")), nil))
			removeDOMNode(node)
		}
	}

	// Process any chunks already present in the document before observer attaches,
	// applying CSS and resource scripts before swapping/hydrating templates.
	// Combine with [data-fw-suspense] detection to avoid a second full-DOM scan.
	existing := doc.Call("querySelectorAll", "template[data-fw-chunk], template[data-fw-err], script[data-fw-css-chunk], script[data-fw-res], [data-fw-suspense]")
	n := jsInt(existing.Get("length"))
	if n > 0 {
		for i := 0; i < n; i++ {
			applyScript(existing.Index(i))
		}
		for i := 0; i < n; i++ {
			applyTemplate(existing.Index(i))
		}
	}

	// Only keep a live MutationObserver when the HTML document is still streaming
	// or unresolved [data-fw-suspense] placeholders exist. Observing body with
	// subtree:false avoids firing Wasm callbacks on normal app DOM updates inside #app.
	hasPendingSuspense := func() bool {
		q := doc.Call("querySelector", "[data-fw-suspense]")
		return !q.IsUndefined() && !q.IsNull()
	}
	isStillLoading := func() bool {
		return jsString(doc.Get("readyState")) == "loading"
	}
	if !isStillLoading() && (n == 0 || !hasPendingSuspense()) {
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	moCtor := rt.js.global.Get("MutationObserver")
	if moCtor.IsUndefined() || moCtor.IsNull() {
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	var observer js.Value
	disconnected := false
	var cb js.Func
	disconnect := func() {
		if disconnected {
			return
		}
		disconnected = true
		if !observer.IsUndefined() && !observer.IsNull() {
			observer.Call("disconnect")
		}
	}

	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		mutations := args[0]
		mLen := jsInt(mutations.Get("length"))
		for i := 0; i < mLen; i++ {
			added := mutations.Index(i).Get("addedNodes")
			aLen := jsInt(added.Get("length"))
			for j := 0; j < aLen; j++ {
				applyScript(added.Index(j))
			}
		}
		for i := 0; i < mLen; i++ {
			added := mutations.Index(i).Get("addedNodes")
			aLen := jsInt(added.Get("length"))
			for j := 0; j < aLen; j++ {
				applyTemplate(added.Index(j))
			}
		}
		if !isStillLoading() && !hasPendingSuspense() {
			disconnect()
		}
		return nil
	})

	observer = moCtor.New(cb)
	opts := rt.js.objectObj.New()
	opts.Set("childList", true)
	opts.Set("subtree", false)
	observer.Call("observe", body, opts)

	rt.rootOwner.OnCleanup(func() {
		disconnect()
		cb.Release()
		cleanupStreamHydrators(rt)
	})
}

func applyCSSChunkJSON(rt *wasmRuntime, raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	var arr js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		arr = rt.js.jsonObj.Call("parse", raw)
		ok = !arr.IsUndefined() && !arr.IsNull()
	}()
	if !ok {
		return
	}
	n := jsInt(arr.Get("length"))
	for i := 0; i < n; i++ {
		item := arr.Index(i)
		hash := jsString(item.Get("hash"))
		layer := jsString(item.Get("layer"))
		rule := jsString(item.Get("rule"))
		rt.css.insertRawRule(hash, layer, rule)
	}
}

// Helpers

func collectNodesBetween(openC, closeC js.Value) mountedRange {
	var mr mountedRange
	for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		mr.nodes = append(mr.nodes, cur)
	}
	return mr
}

func removeBetweenMarkers(openC, closeC js.Value) {
	p := openC.Get("parentNode")
	if p.IsUndefined() || p.IsNull() {
		return
	}
	for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); {
		next := cur.Get("nextSibling")
		p.Call("removeChild", cur)
		cur = next
	}
}

func findClosingCommentAfter(startNode js.Value, closeText string, limitNode js.Value) js.Value {
	for cur := startNode.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(limitNode); cur = cur.Get("nextSibling") {
		if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == closeText {
			return cur
		}
	}
	return js.Undefined()
}

func removeDOMNode(n js.Value) {
	if n.IsUndefined() || n.IsNull() {
		return
	}
	p := n.Get("parentNode")
	if !p.IsUndefined() && !p.IsNull() {
		p.Call("removeChild", n)
	}
}
