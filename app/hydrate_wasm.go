//go:build js && wasm

package app

import (
	"context"
	"errors"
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

func reportWasmHydrationFallback(ctx context.Context, rt *wasmRuntime, nodePath, expected, actual string, err error) {
	if !hasHydrationFallbackObserver() {
		return
	}
	reason := ""
	if err != nil {
		reason = err.Error()
		var detail *hydrateMismatchDetail
		if errors.As(err, &detail) && detail != nil {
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

func indexDOMNode(idx *domIndex, n js.Value) {
	nt := jsInt(n.Get("nodeType"))
	if nt == 1 {
		if fw := n.Call("getAttribute", "data-fw"); fw.Type() == js.TypeString {
			if s := fw.String(); s != "" {
				idx.elements[s] = n
			}
		}
		if sus := n.Call("getAttribute", "data-fw-suspense"); sus.Type() == js.TypeString {
			if s := sus.String(); s != "" {
				idx.suspense[s] = n
			}
		}
		return
	}
	if nt == 8 {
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
	// NodeFilter.SHOW_ELEMENT (1) | NodeFilter.SHOW_COMMENT (128) = 129
	tw := rt.js.doc.Call("createTreeWalker", rootEl, 129, js.Null())
	for n := tw.Call("nextNode"); !n.IsUndefined() && !n.IsNull(); n = tw.Call("nextNode") {
		indexDOMNode(idx, n)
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
			indexDOMNode(idx, cur)
			tw := rt.js.doc.Call("createTreeWalker", cur, 129, js.Null())
			for n := tw.Call("nextNode"); !n.IsUndefined() && !n.IsNull(); n = tw.Call("nextNode") {
				indexDOMNode(idx, n)
			}
		} else if nt == 8 {
			indexDOMNode(idx, cur)
		}
	}
	return idx
}

type scopeCursor struct {
	rt           *wasmRuntime
	idx          *domIndex
	scopePrefix  string
	nextChildIdx int
	nextPortalID int
	nextAwaitIdx int
	inRawText    bool
	parentEl     js.Value
}

func (sc *scopeCursor) fork(scope string) *scopeCursor {
	return &scopeCursor{
		rt:          sc.rt,
		idx:         sc.idx,
		scopePrefix: scope,
		inRawText:   sc.inRawText,
		parentEl:    sc.parentEl,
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

func hydrateRoot(ctx context.Context, rt *wasmRuntime, rootEl js.Value, node view.Node) error {
	idx := buildDOMIndex(rt, rootEl)
	sc := &scopeCursor{
		rt:       rt,
		idx:      idx,
		parentEl: rootEl,
	}
	if err := sc.hydrateNode(ctx, node); err != nil {
		reportWasmHydrationFallback(ctx, rt, "", "", "", err)
		return err
	}
	return nil
}

func isRCDATAOrRAWTEXTTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "textarea", "title", "option", "style", "script":
		return true
	default:
		return false
	}
}

func (sc *scopeCursor) hydrateNode(ctx context.Context, node view.Node) error {
	if node == nil {
		return nil
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode,
		view.TextNode, *view.TextNode,
		view.RawHTMLNode, *view.RawHTMLNode:
		return nil

	case *view.FragmentNode:
		if n == nil {
			return nil
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				sc.rt.head.apply(ctx, hd)
				continue
			}
			if child, ok := item.(view.Node); ok {
				if err := sc.hydrateNode(ctx, child); err != nil {
					return err
				}
			}
		}
		return nil

	case *view.BindTextNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindText(ctx, n)

	case *view.BindIntNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindInt(ctx, n)

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return nil
		}
		return sc.hydrateElement(ctx, n)

	case *view.CondNode:
		if n == nil {
			return nil
		}
		return sc.hydrateCond(ctx, n)

	case *view.SwitchNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSwitch(ctx, n)

	case *view.ForNode:
		if n == nil {
			return nil
		}
		return sc.hydrateFor(ctx, n)

	case *view.ErrorBoundaryNode:
		if n == nil {
			return nil
		}
		return sc.hydrateErrorBoundary(ctx, n)

	case *view.SuspenseNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSuspense(ctx, n)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return nil
		}
		return sc.hydrateAwait(ctx, n)

	case *view.PortalNode:
		if n == nil {
			return nil
		}
		sc.nextPortalID++
		scope := sc.nextScope()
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
				sub := &scopeCursor{
					rt:          sc.rt,
					idx:         rangeIdx,
					scopePrefix: scope,
					parentEl:    target,
				}
				if err := sub.hydrateNode(childCtx, n.Child(childCtx)); err != nil {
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

func (sc *scopeCursor) hydrateBindText(ctx context.Context, n *view.BindTextNode) error {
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
	openC, ok1 := sc.idx.openMarkers[scope]
	closeC, ok2 := sc.idx.closeMarkers[scope]
	if !ok1 || !ok2 {
		return newHydrateMismatch(scope, "text-markers", "missing", "missing text hydration markers at scope "+scope)
	}

	var tn js.Value
	sib := openC.Get("nextSibling")
	if sib.Equal(closeC) {
		// Insert empty text slot when open.nextSibling == close.
		tn = sc.rt.js.newText("")
		p := closeC.Get("parentNode")
		if !p.IsUndefined() && !p.IsNull() {
			p.Call("insertBefore", tn, closeC)
		}
	} else if !sib.IsUndefined() && !sib.IsNull() && jsInt(sib.Get("nodeType")) == 3 {
		tn = sib
	} else {
		tn = sc.rt.js.newText("")
		p := closeC.Get("parentNode")
		if !p.IsUndefined() && !p.IsNull() {
			p.Call("insertBefore", tn, closeC)
		}
	}

	first := true
	last := jsString(tn.Get("nodeValue"))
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

func (sc *scopeCursor) hydrateBindInt(ctx context.Context, n *view.BindIntNode) error {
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
	openC, ok1 := sc.idx.openMarkers[scope]
	closeC, ok2 := sc.idx.closeMarkers[scope]
	if !ok1 || !ok2 {
		return newHydrateMismatch(scope, "int-markers", "missing", "missing int hydration markers at scope "+scope)
	}

	var tn js.Value
	sib := openC.Get("nextSibling")
	if sib.Equal(closeC) {
		tn = sc.rt.js.newText("")
		p := closeC.Get("parentNode")
		if !p.IsUndefined() && !p.IsNull() {
			p.Call("insertBefore", tn, closeC)
		}
	} else if !sib.IsUndefined() && !sib.IsNull() && jsInt(sib.Get("nodeType")) == 3 {
		tn = sib
	} else {
		tn = sc.rt.js.newText("")
		p := closeC.Get("parentNode")
		if !p.IsUndefined() && !p.IsNull() {
			p.Call("insertBefore", tn, closeC)
		}
	}

	first := true
	lastStr := jsString(tn.Get("nodeValue"))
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

func (sc *scopeCursor) hydrateElement(ctx context.Context, el *view.ElementNode) error {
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
		children     []view.Node
	)

	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if strings.EqualFold(it.Name, "class") && it.Set && it.Value != "" {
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
			if strings.EqualFold(it.Name, "class") {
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
			children = append(children, it)
		}
	}

	if !isDynamic && isRCDATAOrRAWTEXTTag(el.Tag) {
		for _, child := range children {
			if containsBindTextOrInt(child) {
				isDynamic = true
				break
			}
		}
	}

	var domEl js.Value
	if isDynamic {
		elScope := sc.nextScope()
		var ok bool
		domEl, ok = sc.idx.elements[elScope]
		if !ok || domEl.IsUndefined() || domEl.IsNull() {
			return newHydrateMismatch(elScope, el.Tag, "missing", "missing element at scope "+elScope)
		}
		actualTag := jsString(domEl.Get("tagName"))
		if !strings.EqualFold(actualTag, el.Tag) {
			return newHydrateMismatch(
				elScope,
				el.Tag,
				actualTag,
				"tag mismatch at scope "+elScope+": got "+actualTag+", want "+el.Tag,
			)
		}

		// Attach reactive class/attribute/CSS-var bindings without mutating identical SSR DOM.
		var baseClasses []string
		if len(staticStyles) > 0 {
			cls, entries := css.MergeSheets(staticStyles...)
			sc.rt.css.ensureEntries(entries)
			if cls != "" {
				baseClasses = append(baseClasses, cls)
			}
		}
		baseClasses = append(baseClasses, extClasses...)
		if hasStaticCls {
			baseClasses = append(baseClasses, staticClass)
		}
		baseClassStr := strings.Join(baseClasses, " ")

		whenFlags := make([]bool, len(dynStyles))
		whenClasses := make([]string, len(dynStyles))
		for idx, ds := range dynStyles {
			i := idx
			entries := css.WithWhenSublayer(ds.Entries, idx)
			sc.rt.css.ensureEntries(entries)
			cls := ds.ClassName
			whenClasses[i] = cls
			whenFn := ds.When
			first := true
			last := false
			cl := domEl.Get("classList")
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if first {
					first = false
					last = on
					whenFlags[i] = on
					return
				}
				if on == last {
					return
				}
				last = on
				whenFlags[i] = on
				if cls != "" {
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
			styleObj := domEl.Get("style")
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
	}

	// Hydrate child nodes before BindSelect and MountHook run.
	if isRCDATAOrRAWTEXTTag(el.Tag) {
		hasDynText := false
		for _, ch := range children {
			sc.advanceRawTextScopes(ch)
			if !hasDynText && containsBindTextOrInt(ch) {
				hasDynText = true
			}
		}
		if hasDynText && !domEl.IsUndefined() && !domEl.IsNull() {
			hydrateRawTextChildren(ctx, sc.rt, domEl, children)
		}
	} else {
		prevRaw := sc.inRawText
		prevParent := sc.parentEl
		if !domEl.IsUndefined() && !domEl.IsNull() {
			sc.parentEl = domEl
		}
		for _, ch := range children {
			if err := sc.hydrateNode(ctx, ch); err != nil {
				sc.inRawText = prevRaw
				sc.parentEl = prevParent
				return err
			}
		}
		sc.inRawText = prevRaw
		sc.parentEl = prevParent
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

func (sc *scopeCursor) hydrateCond(ctx context.Context, n *view.CondNode) error {
	scope := sc.nextScope()
	openC, ok1 := sc.idx.openMarkers[scope]
	closeC, ok2 := sc.idx.closeMarkers[scope]
	if !ok1 || !ok2 {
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

			sub := sc.fork(scope)
			if err := sub.hydrateNode(branchCtx, node); err != nil {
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

func (sc *scopeCursor) hydrateSwitch(ctx context.Context, n *view.SwitchNode) error {
	if n.Eval == nil {
		return nil
	}
	scope := sc.nextScope()
	openC, ok1 := sc.idx.openMarkers[scope]
	closeC, ok2 := sc.idx.closeMarkers[scope]
	if !ok1 || !ok2 {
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

			sub := sc.fork(scope)
			if err := sub.hydrateNode(branchCtx, node); err != nil {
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

func (sc *scopeCursor) hydrateFor(ctx context.Context, n *view.ForNode) error {
	if n.Rows == nil {
		return nil
	}
	scope := sc.nextScope()
	openC, ok1 := sc.idx.openMarkers[scope]
	closeC, ok2 := sc.idx.closeMarkers[scope]
	if !ok1 || !ok2 {
		return newHydrateMismatch(scope, "for-markers", "missing", "missing ForNode markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		rows     []*mountedForRow
		hydrated bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			for _, r := range rows {
				if r.owner != nil {
					r.owner.Dispose()
				}
			}
			rows = nil
		})
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		p := closeC.Get("parentNode")
		if !hydrated {
			hydrated = true
			next := n.Rows(t)
			rows = hydrateForInitialRows(ctx, sc, parentOwner, p, openC, closeC, scope, n, next)
			return
		}
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		rows = reconcileFor(ctx, sc.rt, parentOwner, p, closeC, false, n, rows, next)
	})

	return nil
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
	specs []view.ForRow,
) []*mountedForRow {
	if len(specs) == 0 {
		removeBetweenMarkers(openC, closeC)
		return nil
	}

	closeMarkerText := "/" + scope + ":K"
	out := make([]*mountedForRow, len(specs))
	prevBoundary := openC
	var prevRowClose js.Value

	for i, spec := range specs {
		escKey := escapeQueryKey(spec.Key)
		rowScope := scope + ":K:" + escKey
		rowOpen, ok := sc.idx.openMarkers[rowScope]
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
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, forRowSlice(specs), true)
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
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, forRowSlice(specs), true)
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
			return batchCreateForRows(ctx, sc.rt, parentOwner, parent, closeC, false, fn, forRowSlice(specs), true)
		}

		// Remove any stale leading or interstitial DOM nodes between prevBoundary and rowOpen.
		removeBetweenMarkers(prevBoundary, rowOpen)
		if !prevRowClose.IsUndefined() && !prevRowClose.IsNull() {
			removeDOMNode(prevRowClose)
			prevRowClose = js.Undefined()
		}

		ro := parentOwner.NewChild()
		rCtx := rx.WithOwner(ctx, ro)
		var rNode view.Node
		if spec.Render != nil {
			rNode = spec.Render(rCtx)
		}

		sub := sc.fork(rowScope)
		if err := sub.hydrateNode(rCtx, rNode); err != nil {
			sc.rt.reportError(rCtx, err)
			reportWasmHydrationFallback(rCtx, sc.rt, rowScope, "", "", err)
			ro.Dispose()
			removeBetweenMarkers(rowOpen, rowClose)
			ro = parentOwner.NewChild()
			rCtx = rx.WithOwner(ctx, ro)
			if spec.Render != nil {
				rNode = spec.Render(rCtx)
			}
			mr, _ := mountNode(rCtx, sc.rt, parent, rowClose, rNode)
			out[i] = &mountedForRow{
				key:   spec.Key,
				owner: ro,
				nodes: mr.nodes,
			}
		} else {
			mr := collectNodesBetween(rowOpen, rowClose)
			out[i] = &mountedForRow{
				key:   spec.Key,
				owner: ro,
				nodes: mr.nodes,
			}
		}

		// Remove rowOpen now and keep rowClose as prevBoundary until the next
		// matched row (or end of loop) so stale interstitial/trailing nodes can be trimmed.
		removeDOMNode(rowOpen)
		prevBoundary = rowClose
		prevRowClose = rowClose

		if fn.OnRowMount != nil {
			fn.OnRowMount(spec.Key, out[i].handle())
		}
	}

	removeBetweenMarkers(prevBoundary, closeC)
	if !prevRowClose.IsUndefined() && !prevRowClose.IsNull() {
		removeDOMNode(prevRowClose)
	}

	return out
}

func (sc *scopeCursor) hydrateErrorBoundary(ctx context.Context, n *view.ErrorBoundaryNode) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}
	openC, ok1 := sc.idx.openMarkers["eb:"+scope]
	closeC, ok2 := sc.idx.closeMarkers["$eb:"+scope]
	if !ok1 || !ok2 {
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

			sub := sc.fork(scope)
			var caught error
			var hErr error
			func() {
				defer func() {
					if r := recover(); r != nil {
						caught = recoverToPanicError(r)
					}
				}()
				hErr = sub.hydrateNode(childCtx, n.Child(childCtx))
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

func (sc *scopeCursor) hydrateAwait(ctx context.Context, n *view.AwaitNode) error {
	if n == nil || n.Poll == nil {
		return nil
	}
	awaitID := sc.nextAwaitIdx
	sc.nextAwaitIdx++
	awKey := "aw:" + sc.scopePrefix + ":" + strconv.Itoa(awaitID)
	openC, ok1 := sc.idx.openMarkers[awKey]
	closeC, ok2 := sc.idx.closeMarkers["$"+awKey]

	if !ok1 || !ok2 {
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
					initialErr = sc.hydrateNode(ctx, resolved)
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
			if hErr := sc.hydrateNode(subCtx, resolved); hErr != nil {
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

func (sc *scopeCursor) hydrateSuspense(ctx context.Context, n *view.SuspenseNode) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}

	openC, hasOpen := sc.idx.openMarkers["sus:"+scope]
	closeC, hasClose := sc.idx.closeMarkers["$sus:"+scope]

	var susID string
	var susEl js.Value
	if hasOpen && hasClose {
		for cur := openC.Get("nextSibling"); !cur.IsUndefined() && !cur.IsNull() && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 1 {
				if attr := cur.Call("getAttribute", "data-fw-suspense"); attr.Type() == js.TypeString {
					if id := attr.String(); id != "" {
						if el, ok := sc.idx.suspense[id]; ok && !el.IsUndefined() && !el.IsNull() {
							susID = id
							susEl = el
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
			sub := &scopeCursor{
				rt:          sc.rt,
				idx:         chunkIdx,
				scopePrefix: scope,
				parentEl:    p,
			}
			if err := sub.hydrateNode(childCtx, n.Child(childCtx)); err != nil {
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

	sub := sc.fork(scope)
	return sub.hydrateNode(ctx, n.Child(ctx))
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
	existing := doc.Call("querySelectorAll", "template[data-fw-chunk], template[data-fw-err], script[data-fw-css-chunk], script[data-fw-res]")
	n := jsInt(existing.Get("length"))
	for i := 0; i < n; i++ {
		applyScript(existing.Index(i))
	}
	for i := 0; i < n; i++ {
		applyTemplate(existing.Index(i))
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
	if !isStillLoading() && !hasPendingSuspense() {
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

// escapeQueryKey matches net/url.QueryEscape encoding for hydration key lookup
// without importing net/url.
func escapeQueryKey(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		if c == ' ' {
			b.WriteByte('+')
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}
