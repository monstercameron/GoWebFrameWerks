//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"syscall/js"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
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

//go:noinline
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
	if rt != nil && !jsNil(rt.js.win) {
		if loc := rt.js.win.Get("location"); !jsNil(loc) {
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

//go:noinline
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
	if jsNil(el) {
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
		ok = !jsNil(parsed) && parsed.Type() == js.TypeObject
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

	if cssArr := parsed.Get("css"); !jsNil(cssArr) {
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

	if flagsObj := parsed.Get("flags"); !jsNil(flagsObj) && flagsObj.Type() == js.TypeObject {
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

	if resObj := parsed.Get("resources"); !jsNil(resObj) && resObj.Type() == js.TypeObject {
		bd.resources = jsObjectToRawBytesMap(rt, resObj)
	}

	if routeObj := parsed.Get("route"); !jsNil(routeObj) && routeObj.Type() == js.TypeObject {
		if loadersObj := routeObj.Get("loaders"); !jsNil(loadersObj) && loadersObj.Type() == js.TypeObject {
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

func indexSubtreeDOM(rt *wasmRuntime, idx *domIndex, root js.Value) {
	if fwList := root.Call("querySelectorAll", "[data-fw]"); !jsNil(fwList) {
		n := jsInt(fwList.Get("length"))
		for i := 0; i < n; i++ {
			el := fwList.Index(i)
			if s := jsString(el.Call("getAttribute", "data-fw")); s != "" {
				idx.elements[s] = el
			}
		}
	}
	if susList := root.Call("querySelectorAll", "[data-fw-suspense]"); !jsNil(susList) {
		n := jsInt(susList.Get("length"))
		for i := 0; i < n; i++ {
			el := susList.Index(i)
			if s := jsString(el.Call("getAttribute", "data-fw-suspense")); s != "" {
				idx.suspense[s] = el
			}
		}
	}
	// NodeFilter.SHOW_COMMENT (128) skips all element and text nodes natively.
	tw := rt.js.doc.Call("createTreeWalker", root, 128, js.Null())
	for n := tw.Call("nextNode"); !jsNil(n); n = tw.Call("nextNode") {
		indexCommentNode(idx, n)
	}
}

//go:noinline
func buildDOMIndex(rt *wasmRuntime, rootEl js.Value) *domIndex {
	idx := &domIndex{
		elements:     make(map[string]js.Value, 64),
		openMarkers:  make(map[string]js.Value, 64),
		closeMarkers: make(map[string]js.Value, 64),
		suspense:     make(map[string]js.Value, 8),
	}
	if jsNil(rootEl) {
		return idx
	}
	indexSubtreeDOM(rt, idx, rootEl)
	return idx
}

//go:noinline
func buildRangeDOMIndex(rt *wasmRuntime, openC, closeC js.Value) *domIndex {
	idx := &domIndex{
		elements:     make(map[string]js.Value, 16),
		openMarkers:  make(map[string]js.Value, 16),
		closeMarkers: make(map[string]js.Value, 16),
		suspense:     make(map[string]js.Value, 4),
	}
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		nt := jsInt(cur.Get("nodeType"))
		if nt == 1 {
			if s := jsString(cur.Call("getAttribute", "data-fw")); s != "" {
				idx.elements[s] = cur
			}
			if s := jsString(cur.Call("getAttribute", "data-fw-suspense")); s != "" {
				idx.suspense[s] = cur
			}
			indexSubtreeDOM(rt, idx, cur)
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
			if !jsNil(sc.cur) {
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
		// A dev build walks trailing static elements too, so each one's
		// data-fw-owner is replaced by the client's ID (see retagOwnerDOM).
		if isLast && lastActive >= 0 && !devhook.Enabled {
			limit = lastActive + 1
		} else if isLast && lastActive < 0 && !devhook.Enabled {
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
				if !childIsLast || devhook.Enabled {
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
		return sc.hydratePortal(ctx, n, isLast)
	}
	return nil
}

//go:noinline
func (sc *scopeCursor) hydratePortal(ctx context.Context, n *view.PortalNode, isLast bool) error {
	sc.nextPortalID++
	scope := sc.nextScope()
	if !isLast && sc.cursorValid {
		// Advance past <!--$portal:pid--> comment in the host tree.
		sc.skipPendingText()
		if !jsNil(sc.cur) {
			sc.cur = sc.cur.Get("nextSibling")
		} else {
			sc.cursorValid = false
		}
	}
	if n.Child == nil {
		return nil
	}
	var target js.Value
	if n.TargetSelector != "" {
		target = sc.rt.js.query(n.TargetSelector)
	}
	if jsNil(target) {
		target = sc.rt.js.doc.Get("body")
	}
	if jsNil(target) {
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
			childOwner, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, childOwner, openC, closeC, scope, err, n.Child)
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
	return nil
}

func (sc *scopeCursor) resolveBindSlot(scope string, kindLabel string, isLast bool) (tn js.Value, lastVal string, err error) {
	wantOpen := "$" + scope
	wantClose := "/" + scope

	if sc.cursorValid {
		sc.skipPendingText()
		if !jsNil(sc.cur) {
			if jsString(sc.cur.Get("nodeValue")) == wantOpen && jsInt(sc.cur.Get("nodeType")) == 8 {
				openC := sc.cur
				sib := openC.Get("nextSibling")
				if jsNil(sib) {
					// An empty slot that is the only child of its element.
					return sc.appendBindText(openC), "", nil
				}
				nv := sib.Get("nodeValue")
				if nv.Type() == js.TypeString {
					s := nv.String()
					if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
						// Empty SSR slot: <!--$scope--><!--/scope-->
						tn = sc.rt.js.newText("")
						p := sc.parentEl
						if jsNil(p) {
							p = sib.Get("parentNode")
						}
						if !jsNil(p) {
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
							if !jsNil(closeC) && jsString(closeC.Get("nodeValue")) == wantClose && jsInt(closeC.Get("nodeType")) == 8 {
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
		sc.cursorValid = false
	}

	idx := sc.sess.ensureIndex()
	openC, ok1 := idx.openMarkers[scope]
	closeC, ok2 := idx.closeMarkers[scope]
	if ok1 && !ok2 {
		// A sole child has no closing marker: after the opening one comes at
		// most its text, and then the element ends. Anything else is a mismatch.
		sib := openC.Get("nextSibling")
		if jsNil(sib) {
			return sc.appendBindText(openC), "", nil
		}
		if jsInt(sib.Get("nodeType")) == 3 && jsNil(sib.Get("nextSibling")) {
			return sib, jsString(sib.Get("nodeValue")), nil
		}
	}
	if !ok1 || !ok2 {
		return js.Undefined(), "", newHydrateMismatch(scope, kindLabel+"-markers", "missing", "missing "+kindLabel+" hydration markers at scope "+scope)
	}

	sib := openC.Get("nextSibling")
	if !jsNil(sib) {
		nv := sib.Get("nodeValue")
		if nv.Type() == js.TypeString {
			s := nv.String()
			if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
				tn = sc.rt.js.newText("")
				p := closeC.Get("parentNode")
				if !jsNil(p) {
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
	if !jsNil(p) {
		p.Call("insertBefore", tn, closeC)
	}
	return tn, "", nil
}

// appendBindText adds the text node of an empty sole-child slot after openC.
func (sc *scopeCursor) appendBindText(openC js.Value) js.Value {
	tn := sc.rt.js.newText("")
	if p := openC.Get("parentNode"); !jsNil(p) {
		p.Call("appendChild", tn)
	}
	return tn
}

func (sc *scopeCursor) hydrateBindText(ctx context.Context, n *view.BindTextNode, isLast bool) error {
	var target js.Value
	var last, prop string
	if sc.inRawText {
		target = sc.parentEl
		if jsNil(target) {
			return nil
		}
		last = jsString(target.Get("textContent"))
		prop = "textContent"
	} else {
		var err error
		target, last, err = sc.resolveBindSlot(sc.nextScope(), "text", isLast)
		if err != nil {
			return err
		}
		prop = "nodeValue"
	}
	evalFn := n.Eval
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := ""
		if evalFn != nil {
			next = evalFn(t)
		}
		if next == last {
			return
		}
		last = next
		target.Set(prop, next)
		if devhook.Enabled {
			notifyDevDOMUpdate(target, "text")
		}
	})
	return nil
}

func (sc *scopeCursor) hydrateBindInt(ctx context.Context, n *view.BindIntNode, isLast bool) error {
	var target js.Value
	var lastStr, prop string
	if sc.inRawText {
		target = sc.parentEl
		if jsNil(target) {
			return nil
		}
		lastStr = jsString(target.Get("textContent"))
		prop = "textContent"
	} else {
		var err error
		target, lastStr, err = sc.resolveBindSlot(sc.nextScope(), "int", isLast)
		if err != nil {
			return err
		}
		prop = "nodeValue"
	}
	evalFn := n.Eval
	first := true
	var lastInt int
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := 0
		if evalFn != nil {
			next = evalFn(t)
		}
		if first {
			first = false
			lastInt = next
			if intMatchesASCII(next, lastStr) {
				lastStr = ""
				return
			}
			lastStr = ""
		} else if next == lastInt {
			return
		}
		lastInt = next
		target.Set(prop, intToString(next))
		if devhook.Enabled {
			notifyDevDOMUpdate(target, "int")
		}
	})
	return nil
}

// isBlockedAttrHydrate reports whether a dynamic attribute is never applied
// during hydration: event handlers, srcdoc, and style (inline styles violate the
// strict CSP and SSR omits them). The style check is one length compare for
// every other name.
func isBlockedAttrHydrate(name string) bool {
	if isValidAttrASCII(name) {
		return isBlockedAttrFast(name) || isStyleAttrFast(name)
	}
	return sanitize.IsBlockedAttr(name) || strings.EqualFold(name, "style")
}

// attrKindHydrate classifies a dynamic attribute for value sanitisation,
// matching the SSR and client-mount classification. Names that fail the ASCII
// precheck fall back to the general sanitize.IsURLAttr.
func attrKindHydrate(name string) attrKind {
	if isValidAttrASCII(name) {
		return attrKindOf(name)
	}
	if sanitize.IsURLAttr(name) {
		return attrKindURL
	}
	return attrKindPlain
}

func watchWithOwnerOrCtx(ctx context.Context, owner *rx.Owner, fn func(*rx.Track)) {
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
		return
	}
	rx.WatchSync(ctx, fn)
}

// lazyHydrateElem provides either an already-resolved js.Value element (hydrateElement)
// or lazily resolves a batchElemRef on first mutation (scanDynamicElementFull).
type lazyHydrateElem struct {
	el  js.Value
	ref batchElemRef
}

func (l *lazyHydrateElem) get() js.Value {
	if jsNil(l.el) {
		if l.ref.batch != nil {
			l.el = l.ref.resolve()
		}
	}
	return l.el
}

type hydrateElemItems struct {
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
	unmounts       []view.UnmountHook
	headDirectives []view.HeadDirective
	globalHandlers []view.GlobalEventHandler
}

//go:noinline
func collectHydrateElemItems(el *view.ElementNode, isRawTag bool, scanChildren bool) (items hydrateElemItems, isDynamic, hasAnyChild bool, lastDynItem int) {
	lastDynItem = -1
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if isClassAttrFast(it.Name) && it.Set && it.Value != "" {
				if items.hasStaticCls {
					items.staticClass += " " + it.Value
				} else {
					items.staticClass = it.Value
					items.hasStaticCls = true
				}
			}
		case view.DynamicAttr:
			isDynamic = true
			if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				cp := it
				items.dynClassItem = &cp
			} else {
				items.dynAttrs = append(items.dynAttrs, it)
			}
		case view.DynamicBoolAttr:
			isDynamic = true
			if !isBlockedAttrHydrate(it.Name) && !attrShadowed(el.Items, i, it.Name) {
				items.dynBools = append(items.dynBools, it)
			}
		case view.BindValueItem:
			isDynamic = true
			items.bindVals = append(items.bindVals, it)
		case view.BindCheckedItem:
			isDynamic = true
			items.bindChks = append(items.bindChks, it)
		case view.BindSelectItem:
			isDynamic = true
			items.bindSels = append(items.bindSels, it)
		case view.BindFilesItem:
			isDynamic = true
			items.bindFiles = append(items.bindFiles, it)
		case view.EventHandler:
			isDynamic = true
			items.handlers = append(items.handlers, it)
		case view.RefBinding:
			isDynamic = true
			items.refs = append(items.refs, it)
		case view.MountHook:
			isDynamic = true
			items.mounts = append(items.mounts, it)
		case view.UnmountHook:
			isDynamic = true
			items.unmounts = append(items.unmounts, it)
		case view.StyleItem:
			items.staticStyles = append(items.staticStyles, it)
		case view.ExternalClassItem:
			if it.ClassName != "" {
				items.extClasses = append(items.extClasses, it.ClassName)
			}
		case view.DynamicStyleItem:
			isDynamic = true
			items.dynStyles = append(items.dynStyles, it)
		case view.DynamicCSSVarItem:
			isDynamic = true
			items.dynVars = append(items.dynVars, it)
		case view.HeadDirective:
			items.headDirectives = append(items.headDirectives, it)
		case view.GlobalEventHandler:
			items.globalHandlers = append(items.globalHandlers, it)
		case view.Node:
			if scanChildren {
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
	}
	return items, isDynamic, hasAnyChild, lastDynItem
}

func hydrateBaseClassStr(rt *wasmRuntime, sess *hydrateSession, items *hydrateElemItems, needAlways bool) string {
	var styleCls string
	if len(items.staticStyles) > 0 {
		if sess != nil {
			styleCls = sess.ensureStaticStyles(items.staticStyles)
		} else {
			var entries []view.StyleRuleEntry
			styleCls, entries = css.MergeSheets(items.staticStyles...)
			rt.css.ensureEntries(entries)
		}
	}
	if !needAlways && items.dynClassItem == nil {
		return ""
	}
	if styleCls == "" && len(items.extClasses) == 0 {
		return items.staticClass
	}
	baseClasses := make([]string, 0, len(items.extClasses)+2)
	if styleCls != "" {
		baseClasses = append(baseClasses, styleCls)
	}
	baseClasses = append(baseClasses, items.extClasses...)
	if items.hasStaticCls {
		baseClasses = append(baseClasses, items.staticClass)
	}
	return strings.Join(baseClasses, " ")
}

//go:noinline
func bindElemDynProperties(ctx context.Context, owner *rx.Owner, rt *wasmRuntime, sess *hydrateSession, target *lazyHydrateElem, items *hydrateElemItems, skipInitial bool) {
	baseClassStr := hydrateBaseClassStr(rt, sess, items, !skipInitial)
	if !skipInitial && items.dynClassItem == nil && baseClassStr != "" {
		setElementClass(target.get(), baseClassStr)
	}

	var whenFlags []bool
	var whenClasses []string
	if (items.dynClassItem != nil || !skipInitial) && len(items.dynStyles) > 0 {
		whenFlags = make([]bool, len(items.dynStyles))
		whenClasses = make([]string, len(items.dynStyles))
	}
	for idx, ds := range items.dynStyles {
		i := idx
		if sess != nil {
			sess.ensureWhenStyle(ds.ClassName, idx, ds.Entries)
		} else {
			rt.css.ensureEntries(css.WithWhenSublayer(ds.Entries, idx))
		}
		cls := ds.ClassName
		if whenClasses != nil {
			whenClasses[i] = cls
		}
		whenFn := ds.When
		first := true
		last := false
		var cl js.Value
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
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
				if !skipInitial && items.dynClassItem == nil && on && cls != "" {
					elJS := target.get()
					if !jsNil(elJS) {
						cl = elJS.Get("classList")
						cl.Call("toggle", cls, true)
					}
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
				elJS := target.get()
				if !jsNil(elJS) {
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

	if items.dynClassItem != nil {
		evalFn := items.dynClassItem.Eval
		first := true
		last := ""
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			wasFirst := first
			if first {
				first = false
				last = next
				if skipInitial {
					return
				}
			} else if next == last {
				return
			}
			last = next
			elJS := target.get()
			if jsNil(elJS) {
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
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "class")
			}
		})
	}

	for _, da := range items.dynAttrs {
		attrName := da.Name
		keepEmpty := da.KeepEmpty
		evalFn := da.Eval
		kind := attrKindHydrate(attrName)
		first := true
		last := ""
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if kind != attrKindPlain && next != "" {
				next, _ = sanitizeAttrValue(kind, next, false)
			}
			wasFirst := first
			if first {
				first = false
				last = next
				if skipInitial && hydrateAttrMatches(target.get(), attrName, next) {
					return
				}
			} else if next == last {
				return
			}
			last = next
			elJS := target.get()
			if jsNil(elJS) {
				return
			}
			if next == "" && !keepEmpty {
				elJS.Call("removeAttribute", attrName)
			} else {
				elJS.Call("setAttribute", attrName, next)
			}
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "attr:"+attrName)
			}
		})
	}

	for _, db := range items.dynBools {
		attrName := db.Name
		evalFn := db.Eval
		first := true
		last := false
		watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
			on := false
			if evalFn != nil {
				on = evalFn(t)
			}
			wasFirst := first
			if first {
				first = false
				last = on
				if skipInitial {
					if el := target.get(); jsNil(el) || el.Call("hasAttribute", attrName).Bool() == on {
						return
					}
				}
			} else if on == last {
				return
			}
			last = on
			elJS := target.get()
			if jsNil(elJS) {
				return
			}
			setBoolDOMAttr(elJS, attrName, on)
			if devhook.Enabled && !wasFirst {
				notifyDevDOMUpdate(elJS, "attr:"+attrName)
			}
		})
	}

	if len(items.dynVars) > 0 {
		var styleObj js.Value
		for _, dv := range items.dynVars {
			varName := dv.VarName
			evalFn := dv.Eval
			first := true
			last := ""
			watchWithOwnerOrCtx(ctx, owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				wasFirst := first
				if first {
					first = false
					last = next
					if skipInitial {
						return
					}
				} else if next == last {
					return
				}
				last = next
				elJS := target.get()
				if jsNil(elJS) {
					return
				}
				if styleObj.IsUndefined() {
					styleObj = elJS.Get("style")
				}
				styleObj.Call("setProperty", varName, next)
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(elJS, "cssvar:"+varName)
				}
			})
		}
	}
}

func attachRefsAndMounts(ctx context.Context, owner *rx.Owner, domEl js.Value, tag string, refs []view.RefBinding, mounts []view.MountHook) {
	for _, rb := range refs {
		rb.Bind(wasmel.New(domEl))
		if owner != nil {
			r := rb
			owner.OnCleanup(func() {
				r.Bind(nil)
			})
		}
	}
	for _, mh := range mounts {
		mh.Fn(ctx, wasmel.New(domEl))
	}
	if devhook.Enabled {
		registerDevOwnerDOM(owner, domEl, tag)
	}
}

// hydrateAttrMatches reports whether the server-rendered attribute already holds
// want. It runs once per bound attribute on the first hydration pass, so a
// server value that differs from the client value is patched, not left stale.
func hydrateAttrMatches(el js.Value, name, want string) bool {
	if jsNil(el) {
		return true
	}
	cur := el.Call("getAttribute", name)
	if cur.IsNull() || cur.IsUndefined() {
		return want == ""
	}
	return cur.String() == want
}

//go:noinline
func hydrateAttachFormAndEvents(ctx context.Context, rt *wasmRuntime, domEl js.Value, items *hydrateElemItems) {
	if jsNil(domEl) {
		return
	}
	for _, h := range items.handlers {
		rt.events.attachHandler(ctx, domEl, h)
	}
	// Adopt live user input values BEFORE starting initial BindValue/BindChecked effects.
	for _, bv := range items.bindVals {
		cur := jsString(domEl.Get("value"))
		def := jsString(domEl.Get("defaultValue"))
		adopted := cur != def
		if adopted && bv.Write != nil {
			bv.Write(cur)
		}
		bindValueDirect(ctx, rt, domEl, bv, adopted)
	}
	for _, bc := range items.bindChks {
		cur := jsBool(domEl.Get("checked"))
		def := jsBool(domEl.Get("defaultChecked"))
		adopted := cur != def
		if adopted && bc.Write != nil {
			bc.Write(cur)
		}
		bindCheckedDirect(ctx, rt, domEl, bc, adopted)
	}
	for _, bf := range items.bindFiles {
		if bf.OnFiles != nil {
			onFiles := bf.OnFiles
			rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
				onFiles(target.Get("files"))
			})
		}
	}
}

//go:noinline
func hydrateAttachPostChildren(ctx context.Context, rt *wasmRuntime, domEl js.Value, tag string, items *hydrateElemItems) {
	if jsNil(domEl) {
		return
	}
	owner, _ := rx.OwnerFromContext(ctx)
	for _, bs := range items.bindSels {
		adopted := isSelectDirty(domEl)
		if adopted && bs.Write != nil {
			bs.Write(jsString(domEl.Get("value")))
		}
		bindSelectDirect(ctx, rt, domEl, bs, adopted)
	}
	attachRefsAndMounts(ctx, owner, domEl, tag, items.refs, items.mounts)
	for _, uh := range items.unmounts {
		registerUnmountHook(ctx, rt, owner, domEl, uh)
	}
}

func (sc *scopeCursor) hydrateElement(ctx context.Context, el *view.ElementNode, isLast bool) error {
	if !hydrateIsValidHTMLTag(el.Tag) {
		return nil
	}

	// O(1) Qwik-style hydration boundary skip: elements marked data-fw-static="1"
	// or data-fw-island="<name>" (owned by MountIslands) with no dynamic
	// bindings/events on their own node skip descending into DOM children
	// completely (zero DOM child walk, zero childNodes JS crossings).
	if hasHydrationBoundaryMarker(el) {
		if !isLast || devhook.Enabled {
			sc.skipStaticNode(el)
		}
		sc.advanceSkippedScopes(el)
		return nil
	}
	if isStaticSubtree(el, 0) {
		if !isLast || devhook.Enabled {
			sc.skipStaticNode(el)
		}
		return nil
	}

	isRawTag := hydrateIsRCDATAOrRAWTEXTTag(el.Tag)
	items, isDynamic, hasAnyChild, lastDynItem := collectHydrateElemItems(el, isRawTag, true)
	for _, hd := range items.headDirectives {
		sc.rt.head.apply(ctx, hd)
	}
	for _, gh := range items.globalHandlers {
		sc.rt.events.attachGlobal(ctx, gh)
	}

	var domEl js.Value
	var nextSib js.Value
	nextValid := false

	if isDynamic {
		elScope := sc.nextScope()
		matched := false
		if sc.cursorValid {
			sc.skipPendingText()
			if !jsNil(sc.cur) {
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
			if !ok || jsNil(domEl) {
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

		owner, _ := rx.OwnerFromContext(ctx)
		target := &lazyHydrateElem{el: domEl}
		bindElemDynProperties(ctx, owner, sc.rt, sc.sess, target, &items, true)
		if len(items.handlers) > 0 || len(items.bindVals) > 0 || len(items.bindChks) > 0 || len(items.bindFiles) > 0 {
			hydrateAttachFormAndEvents(ctx, sc.rt, domEl, &items)
		}
	} else if sc.cursorValid {
		// Non-dynamic wrapper element that has dynamic descendants (or head/global directives).
		sc.skipPendingText()
		if !jsNil(sc.cur) && hydrateEqualFoldASCII(jsString(sc.cur.Get("tagName")), el.Tag) {
			domEl = sc.cur
			if !isLast {
				nextSib = sc.cur.Get("nextSibling")
				nextValid = true
			}
		} else {
			sc.cursorValid = false
		}
	}

	if devhook.Enabled && !jsNil(domEl) {
		retagOwnerDOM(el, domEl)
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
			if hasDynText && !jsNil(domEl) {
				hydrateRawTextChildren(ctx, sc.rt, domEl, children)
			}
		}
	} else if lastDynItem >= 0 {
		prevRaw := sc.inRawText
		prevParent := sc.parentEl
		prevCur := sc.cur
		prevValid := sc.cursorValid
		prevSawText := sc.sawText

		if !jsNil(domEl) {
			sc.parentEl = domEl
			sc.cur = domEl.Get("firstChild")
			sc.cursorValid = !jsNil(sc.cur)
			sc.sawText = false
		} else {
			// The element was not located (the cursor is lost after a filled
			// conditional or list, and a static wrapper has no scope to look up).
			// Its descendants must not take the outer element for their parent:
			// they read the real one from their own markers.
			sc.parentEl = js.Undefined()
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
		sc.cursorValid = !jsNil(nextSib)
		sc.sawText = false
	}

	if isDynamic && (len(items.bindSels) > 0 || len(items.refs) > 0 || len(items.mounts) > 0 || len(items.unmounts) > 0 || devhook.Enabled) {
		hydrateAttachPostChildren(ctx, sc.rt, domEl, el.Tag, &items)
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

//go:noinline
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
		var buf []byte
		for _, ch := range children {
			evalRawTextNode(runCtx, rt, t, &buf, ch)
		}
		next := string(buf)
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

//go:noinline
func evalRawTextNode(ctx context.Context, rt *wasmRuntime, t *rx.Track, b *[]byte, node view.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return
	case view.TextNode:
		*b = append(*b, n.Content...)
	case *view.TextNode:
		if n != nil {
			*b = append(*b, n.Content...)
		}
	case view.RawHTMLNode:
		*b = append(*b, n.HTML...)
	case *view.RawHTMLNode:
		if n != nil {
			*b = append(*b, n.HTML...)
		}
	case *view.BindTextNode:
		if n != nil && n.Eval != nil {
			*b = append(*b, n.Eval(t)...)
		}
	case *view.BindIntNode:
		if n != nil && n.Eval != nil {
			*b = strconv.AppendInt(*b, int64(n.Eval(t)), 10)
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
		var sub []byte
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
			*b = append(*b, sub...)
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
	if jsNil(opts) {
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

//go:noinline
func hydrateFallbackRemount(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	branchOwner *rx.Owner,
	openC, closeC js.Value,
	scope string,
	err error,
	renderFn func(context.Context) view.Node,
) (*rx.Owner, mountedRange) {
	rt.reportError(ctx, err)
	reportWasmHydrationFallback(ctx, rt, scope, "", "", err)
	if branchOwner != nil {
		branchOwner.Dispose()
	}
	removeBetweenMarkers(openC, closeC)
	var nextOwner *rx.Owner
	if parentOwner != nil {
		nextOwner = parentOwner.NewChild()
	} else {
		_, nextOwner = rx.NewRootContext(ctx)
	}
	nextCtx := rx.WithOwner(ctx, nextOwner)
	p := closeC.Get("parentNode")
	mr, _ := mountNode(nextCtx, rt, p, closeC, renderFn(nextCtx))
	return nextOwner, mr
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
		_, _ = mountNode(branchCtx, sc.rt, closeC.Get("parentNode"), closeC, renderFn(branchCtx))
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
			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			if err := sub.hydrateNode(branchCtx, renderFn(branchCtx), true); err != nil {
				branchOwner, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, branchOwner, openC, closeC, scope, err, renderFn)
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
		_, _ = mountNode(branchCtx, sc.rt, closeC.Get("parentNode"), closeC, renderFn(branchCtx))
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
	if jsNil(el) {
		return el
	}
	if ref.depth == 0 {
		return el
	}
	if ref.depth == 1 {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		return ch.Index(int(ref.child0))
	}
	for _, idx := range ref.path {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if jsNil(el) {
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
	if jsNil(el) {
		return el
	}
	if depth == 0 {
		return el
	}
	if depth == 1 {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		return ch.Index(int(child0))
	}
	for _, idx := range path {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if jsNil(el) {
			return el
		}
	}
	return el
}

func (m *forHydrateMeta) resolveBindText(rowIdx int32, depth uint8, child0 int32, path []int32, openChildIdx, scopeIdx int32) js.Value {
	parentEl := m.resolveElem(rowIdx, depth, child0, path)
	if jsNil(parentEl) {
		return js.Undefined()
	}
	keyEsc := ""
	if int(rowIdx) < len(m.keys) {
		keyEsc = escapeQueryKey(m.keys[rowIdx])
	}
	wantOpen := "$" + m.forScope + ":K:" + keyEsc + "." + strconv.Itoa(int(scopeIdx))
	var openC js.Value
	cn := parentEl.Get("childNodes")
	if !jsNil(cn) {
		cand := cn.Index(int(openChildIdx))
		if !jsNil(cand) && jsInt(cand.Get("nodeType")) == 8 && jsString(cand.Get("nodeValue")) == wantOpen {
			openC = cand
		}
	}
	if jsNil(openC) {
		for cur := parentEl.Get("firstChild"); !jsNil(cur); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == wantOpen {
				openC = cur
				break
			}
		}
	}
	if jsNil(openC) {
		return js.Undefined()
	}
	sib := openC.Get("nextSibling")
	if !jsNil(sib) && jsInt(sib.Get("nodeType")) == 3 {
		return sib
	}
	tn := m.rt.js.newText("")
	parentEl.Call("insertBefore", tn, sib)
	return tn
}

//go:noinline
func applyBatchTextNode(meta *forHydrateMeta, rowIdx int32, depth uint8, child0 int32, path []int32, openChildIdx, scopeIdx int32, tn *js.Value, val, label string) {
	if tn.IsUndefined() {
		*tn = meta.resolveBindText(rowIdx, depth, child0, path, openChildIdx, scopeIdx)
	}
	if !jsNil(*tn) {
		tn.Set("nodeValue", val)
		if devhook.Enabled {
			notifyDevDOMUpdate(*tn, label)
		}
	}
}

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
				applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, val, "text")
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, next, "text")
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
				applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, val, "int")
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, intToString(next), "int")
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
	kind      attrKind
	doneFirst bool
}

func (w *batchAttrWatcher) run(t *rx.Track) {
	next := ""
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if w.kind != attrKindPlain && next != "" {
		next, _ = sanitizeAttrValue(w.kind, next, false)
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
	if jsNil(w.el) {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if jsNil(w.el) {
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
		if jsNil(w.el) {
			w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
			if jsNil(w.el) {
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
	if jsNil(w.el) {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if jsNil(w.el) {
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
	rowPrefixBuf []byte
	rowPrefix    string
	nextChildIdx int32
	postOps      *[]func()
	pathScratch  []int32
	slabSize     int

	textSlab []batchTextWatcher
	intSlab  []batchIntWatcher
	attrSlab []batchAttrWatcher
	whenSlab []batchWhenWatcher
	boolSlab []batchBoolWatcher
}

func (s *htmlRowScanner) allocTextWatcher() *batchTextWatcher {
	if len(s.textSlab) == 0 {
		s.textSlab = make([]batchTextWatcher, s.slabSize)
	}
	w := &s.textSlab[0]
	s.textSlab = s.textSlab[1:]
	return w
}

func (s *htmlRowScanner) allocIntWatcher() *batchIntWatcher {
	if len(s.intSlab) == 0 {
		s.intSlab = make([]batchIntWatcher, s.slabSize)
	}
	w := &s.intSlab[0]
	s.intSlab = s.intSlab[1:]
	return w
}

func (s *htmlRowScanner) allocAttrWatcher() *batchAttrWatcher {
	if len(s.attrSlab) == 0 {
		s.attrSlab = make([]batchAttrWatcher, s.slabSize)
	}
	w := &s.attrSlab[0]
	s.attrSlab = s.attrSlab[1:]
	return w
}

func (s *htmlRowScanner) allocWhenWatcher() *batchWhenWatcher {
	if len(s.whenSlab) == 0 {
		s.whenSlab = make([]batchWhenWatcher, s.slabSize)
	}
	w := &s.whenSlab[0]
	s.whenSlab = s.whenSlab[1:]
	return w
}

func (s *htmlRowScanner) allocBoolWatcher() *batchBoolWatcher {
	if len(s.boolSlab) == 0 {
		s.boolSlab = make([]batchBoolWatcher, s.slabSize)
	}
	w := &s.boolSlab[0]
	s.boolSlab = s.boolSlab[1:]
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

func (s *htmlRowScanner) scanBindRawSlot() (rawText string, scopeIdx int32, adv int, ok bool) {
	scopeIdx = s.nextScopeIdx()
	afterOpen, ok := matchScopeCommentPrefix(s.html, s.pos, s.endPos, '$', s.rowPrefix, scopeIdx)
	if !ok {
		return "", 0, 0, false
	}
	s.pos = afterOpen

	closeRel := strings.IndexByte(s.html[s.pos:s.endPos], '<')
	if closeRel < 0 {
		return "", 0, 0, false
	}
	rawText = s.html[s.pos : s.pos+closeRel]
	// adv counts the DOM nodes of the slot: the opening comment, the text if
	// there is one, and the closing comment unless the slot is a sole child,
	// which the element's end tag follows directly.
	adv = 1
	if len(rawText) > 0 {
		adv++
	}
	end := s.pos + closeRel
	if afterClose, closed := matchScopeCommentPrefix(s.html, end, s.endPos, '/', s.rowPrefix, scopeIdx); closed {
		s.pos = afterClose
		return rawText, scopeIdx, adv + 1, true
	}
	if !strings.HasPrefix(s.html[end:s.endPos], "</") {
		return "", 0, 0, false
	}
	s.pos = end
	return rawText, scopeIdx, adv, true
}

func (s *htmlRowScanner) scanBindTextSlot(n *view.BindTextNode, openChildIdx int) (int, bool) {
	rawText, scopeIdx, adv, ok := s.scanBindRawSlot()
	if !ok {
		return 0, false
	}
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
	return adv, true
}

func (s *htmlRowScanner) scanBindIntSlot(n *view.BindIntNode, openChildIdx int) (int, bool) {
	rawText, scopeIdx, adv, ok := s.scanBindRawSlot()
	if !ok {
		return 0, false
	}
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
	return adv, true
}

func (s *htmlRowScanner) scanElement(ctx context.Context, el *view.ElementNode) bool {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return true
	}
	if hydrateIsRCDATAOrRAWTEXTTag(el.Tag) {
		return false
	}

	// Pass 1: zero-allocation classification of el.Items.
	// Concrete Node types are matched before view.Node to avoid runtime.assertI2I2 on the hot path.
	var (
		isDynamic       bool
		hasDynChild     bool
		needsFull       bool
		hasBoundaryAttr bool
		childCount      int
		firstChildIdx   int
	)
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && len(it.Name) == 14 {
				if (it.Name == RenderStaticAttr && it.Value == "1") ||
					(it.Name == IslandAttrName && IsValidIslandName(it.Value)) {
					hasBoundaryAttr = true
				}
			}
		case view.StyleItem, view.ExternalClassItem:
			// Static metadata.
		case *view.BindIntNode, *view.BindTextNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
			hasDynChild = true
		case view.TextNode, *view.TextNode, view.NoneNode, *view.NoneNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
		case *view.ElementNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
			if !hasDynChild && !isStaticSubtree(it, 0) {
				hasDynChild = true
			}
		case view.DynamicAttr:
			isDynamic = true
			if isClassAttrFast(it.Name) {
				needsFull = true
			}
		case view.DynamicBoolAttr, view.DynamicStyleItem:
			isDynamic = true
		case view.DynamicCSSVarItem, view.BindValueItem, view.BindCheckedItem,
			view.BindSelectItem, view.BindFilesItem, view.EventHandler,
			view.RefBinding, view.MountHook, view.UnmountHook:
			isDynamic = true
			needsFull = true
		case view.HeadDirective, view.GlobalEventHandler:
			needsFull = true
		case view.Node:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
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
		if !attrSpanHasDataFWPrefix(s.html[attrStart:attrEnd], s.rowPrefix, elIdx) {
			return false
		}
	}
	s.pos = afterOpen

	if !isDynamic && !needsFull {
		if isVoidHTMLTag(el.Tag) {
			return true
		}
		if hasBoundaryAttr {
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			childScopes, _, _ := countSkippedScopes(el, false)
			s.nextChildIdx += int32(childScopes)
			return true
		}
		if !hasDynChild {
			if childCount == 1 {
				switch el.Items[firstChildIdx].(type) {
				case view.TextNode, *view.TextNode:
					if rel := strings.IndexByte(s.html[s.pos:s.endPos], '<'); rel >= 0 {
						if afterClose, ok := matchCloseTag(s.html, s.pos+rel, s.endPos, el.Tag); ok {
							s.pos = afterClose
							return true
						}
					}
				}
			}
			afterClose := skipToClosingTag(s.html, s.pos, s.endPos, el.Tag)
			if afterClose < 0 {
				return false
			}
			s.pos = afterClose
			return true
		}
		if childCount == 1 {
			switch sole := el.Items[firstChildIdx].(type) {
			case *view.BindIntNode:
				if sole != nil {
					if _, ok := s.scanBindIntSlot(sole, 0); !ok {
						return false
					}
				}
				afterClose, ok := matchCloseTag(s.html, s.pos, s.endPos, el.Tag)
				if !ok {
					return false
				}
				s.pos = afterClose
				return true
			case *view.BindTextNode:
				if sole != nil {
					if _, ok := s.scanBindTextSlot(sole, 0); !ok {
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
		}
		return s.scanElementChildren(ctx, el, firstChildIdx)
	}

	if !needsFull {
		// Ultra-fast zero-slice dynamic path (BindAttr / BindBoolAttr / css.When without BindClass/events/refs).
		depth, child0, path := s.currentPath()
		whenIdx := 0
		for i, item := range el.Items {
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
				if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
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
				w.kind = attrKindHydrate(it.Name)
				rxinternal.WatchWithOwner(s.rowOwner, w.run)
			case view.DynamicBoolAttr:
				if isBlockedAttrHydrate(it.Name) || attrShadowed(el.Items, i, it.Name) {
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
		if isVoidHTMLTag(el.Tag) {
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
		return s.scanElementChildren(ctx, el, firstChildIdx)
	}

	return s.scanDynamicElementFull(ctx, el, isDynamic, hasDynChild, firstChildIdx)
}

func (s *htmlRowScanner) scanElementChildren(ctx context.Context, el *view.ElementNode, startIdx int) bool {
	var childElemIdx int32
	var childNodeIdx int
	inTextRun := false
	for i := startIdx; i < len(el.Items); i++ {
		item := el.Items[i]
		if item == nil {
			continue
		}
		if childEl, ok := item.(*view.ElementNode); ok {
			if childEl == nil || (!childEl.SafeTag && !isValidTagASCII(childEl.Tag)) {
				continue
			}
			inTextRun = false
			idx := childElemIdx
			childElemIdx++
			childNodeIdx++
			s.pathScratch = append(s.pathScratch, idx)
			ok := s.scanElement(ctx, childEl)
			s.pathScratch = s.pathScratch[:len(s.pathScratch)-1]
			if !ok {
				return false
			}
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

//go:noinline
func (s *htmlRowScanner) scanDynamicElementFull(ctx context.Context, el *view.ElementNode, isDynamic, hasDynChild bool, firstChildIdx int) bool {
	items, _, _, _ := collectHydrateElemItems(el, false, false)

	if len(items.headDirectives) > 0 {
		hds := items.headDirectives
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, hd := range hds {
				rt.head.apply(ctx, hd)
			}
		})
	}
	if len(items.globalHandlers) > 0 {
		ghs := items.globalHandlers
		rt := s.sess.rt
		*s.postOps = append(*s.postOps, func() {
			for _, gh := range ghs {
				rt.events.attachGlobal(ctx, gh)
			}
		})
	}

	if isDynamic {
		target := &lazyHydrateElem{ref: s.currentElemRef()}
		bindElemDynProperties(ctx, s.rowOwner, s.sess.rt, s.sess, target, &items, true)

		if len(items.handlers) > 0 || len(items.bindVals) > 0 || len(items.bindChks) > 0 || len(items.bindFiles) > 0 {
			rt := s.sess.rt
			itCopy := items
			*s.postOps = append(*s.postOps, func() {
				hydrateAttachFormAndEvents(ctx, rt, target.get(), &itCopy)
			})
		}

		if len(items.bindSels) > 0 || len(items.refs) > 0 || len(items.mounts) > 0 || len(items.unmounts) > 0 || devhook.Enabled {
			rt := s.sess.rt
			itCopy := items
			tag := el.Tag
			defer func() {
				*s.postOps = append(*s.postOps, func() {
					hydrateAttachPostChildren(ctx, rt, target.get(), tag, &itCopy)
				})
			}()
		}
	}

	if isVoidHTMLTag(el.Tag) {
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

	return s.scanElementChildren(ctx, el, firstChildIdx)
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
		if n == nil || (!n.SafeTag && !isValidTagASCII(n.Tag)) {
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
		adv, ok := s.scanBindTextSlot(n, *childNodeIdx)
		if !ok {
			return false
		}
		*childNodeIdx += adv
		return true

	case *view.BindIntNode:
		if n == nil {
			return true
		}
		*inTextRun = false
		adv, ok := s.scanBindIntSlot(n, *childNodeIdx)
		if !ok {
			return false
		}
		*childNodeIdx += adv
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
	return batchCreateForRows(ctx, rt, parentOwner, parent, closeC, false, fn, specs, true)
}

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
				mr, _ := mountNode(rCtx, sc.rt, parent, rowClose, rNode)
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

//go:noinline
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

//go:noinline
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
			sc.cursorValid = !jsNil(sc.cur)
			sc.sawText = false
			hErr := sc.hydrateNode(subCtx, resolved, true)
			sc.cur = prevCur
			sc.cursorValid = prevValid
			sc.sawText = prevSawText
			if hErr != nil {
				subOwner, subRange = hydrateFallbackRemount(ctx, sc.rt, parentOwner, subOwner, openC, closeC, awKey, hErr, func(context.Context) view.Node { return resolved })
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

// The chunk hydrators of a stream live on the runtime (wasmRuntime.chunkHydrators),
// not in a package-level map, so two apps on one page never share them. The
// runtime runs on the single Wasm goroutine, so no lock is needed.

func registerChunkHydrator(rt *wasmRuntime, id string, fn func()) {
	if rt == nil || id == "" || fn == nil {
		return
	}
	if rt.chunkHydrators == nil {
		rt.chunkHydrators = make(map[string]func(), 4)
	}
	rt.chunkHydrators[id] = fn
}

func unregisterChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	delete(rt.chunkHydrators, id)
}

func invokeChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	fn := rt.chunkHydrators[id]
	delete(rt.chunkHydrators, id)
	if fn != nil {
		fn()
	}
}

// cleanupStreamHydrators drops every chunk hydrator of rt. Hydrators whose
// template never arrived can no longer run once the owner is disposed or the
// stream has ended.
func cleanupStreamHydrators(rt *wasmRuntime) {
	if rt == nil {
		return
	}
	rt.chunkHydrators = nil
}

//go:noinline
func (sc *scopeCursor) hydrateSuspense(ctx context.Context, n *view.SuspenseNode, isLast bool) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}

	openC, closeC, hasMarkers := sc.findMarkerPair("sus:"+scope, "$sus:"+scope, isLast)

	var susID string
	var susEl js.Value
	if hasMarkers {
		for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 1 {
				if attr := cur.Call("getAttribute", "data-fw-suspense"); attr.Type() == js.TypeString {
					if id := attr.String(); id != "" {
						if sc.sess.idx != nil {
							if el, ok := sc.sess.idx.suspense[id]; ok && !jsNil(el) {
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

	if susID != "" && !jsNil(susEl) {
		parentOwner, _ := rx.OwnerFromContext(ctx)
		registerChunkHydrator(sc.rt, susID, func() {
			if parentOwner != nil && parentOwner.Disposed() {
				return
			}
			p := closeC.Get("parentNode")
			if jsNil(p) {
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
				_, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, childOwner, openC, closeC, scope, err, n.Child)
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
	if jsNil(node) || jsInt(node.Get("nodeType")) != 1 {
		return false
	}
	if !eqFoldASCII(jsString(node.Get("tagName")), "script") {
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
	if rt == nil || jsNil(rt.js.doc) {
		return
	}
	scripts := rt.js.doc.Call("querySelectorAll", "script[data-fw-css-chunk], script[data-fw-res]")
	if jsNil(scripts) {
		return
	}
	n := jsInt(scripts.Get("length"))
	for i := 0; i < n; i++ {
		applyStreamScriptNode(rt, scripts.Index(i))
	}
}

func startStreamObserver(ctx context.Context, rt *wasmRuntime) {
	if !jsNil(rt.js.win) {
		if disconnectPre := rt.js.win.Get("__FW_DISCONNECT_STREAM_SWAP__"); disconnectPre.Type() == js.TypeFunction {
			disconnectPre.Invoke()
		}
	}

	doc := rt.js.doc
	body := doc.Get("body")
	if jsNil(body) {
		// Register the cleanup before returning so hydrators registered
		// earlier are released when the owner is disposed.
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	applyScript := func(node js.Value) bool {
		return applyStreamScriptNode(rt, node)
	}

	applyTemplate := func(node js.Value) {
		if jsNil(node) || jsInt(node.Get("nodeType")) != 1 {
			return
		}
		if !eqFoldASCII(jsString(node.Get("tagName")), "template") {
			return
		}
		if id := jsString(node.Call("getAttribute", "data-fw-chunk")); id != "" {
			target := doc.Call("querySelector", `[data-fw-suspense="`+escapeAttrSelector(id)+`"]`)
			if !jsNil(target) {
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
			if !jsNil(target) {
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
		return !jsNil(q)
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
	if jsNil(moCtor) {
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
		if !jsNil(observer) {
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
			// The stream has ended and no suspense placeholder is left, so a
			// hydrator still registered can never be invoked. Release it now.
			disconnect()
			cleanupStreamHydrators(rt)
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
		ok = !jsNil(arr)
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
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
		mr.nodes = append(mr.nodes, cur)
	}
	return mr
}

func removeBetweenMarkers(openC, closeC js.Value) {
	p := openC.Get("parentNode")
	if jsNil(p) {
		return
	}
	for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); {
		next := cur.Get("nextSibling")
		p.Call("removeChild", cur)
		cur = next
	}
}

func findClosingCommentAfter(startNode js.Value, closeText string, limitNode js.Value) js.Value {
	for cur := startNode.Get("nextSibling"); !jsNil(cur) && !cur.Equal(limitNode); cur = cur.Get("nextSibling") {
		if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == closeText {
			return cur
		}
	}
	return js.Undefined()
}

func removeDOMNode(n js.Value) {
	if jsNil(n) {
		return
	}
	p := n.Get("parentNode")
	if !jsNil(p) {
		p.Call("removeChild", n)
	}
}
