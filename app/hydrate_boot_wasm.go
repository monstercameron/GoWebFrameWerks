//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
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
