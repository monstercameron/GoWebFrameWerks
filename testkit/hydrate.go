//go:build !js || !wasm

package testkit

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// SSRResponse holds the result of rendering a route via App.RenderToString.
type SSRResponse struct {
	Status   int
	Headers  http.Header
	HTML     string
	CSS      string
	BootJSON []byte
	Title    string
}

// Mount mounts a standalone component into a fresh headless TestDOM, runs
// post-mount effects, and flushes all reactive updates.
func Mount(t testing.TB, render func(ctx context.Context) h.Node) *TestDOM {
	t.Helper()
	env := New(t)
	dom := newTestDOM(t, env, env.ctx, env.rootOwner)
	env.registerDOM(dom)

	rxinternal.BeginMount(env.rt)
	if render != nil {
		dom.mountNode(env.ctx, dom.root, render(env.ctx))
	}
	rxinternal.EndMount(env.rt)
	env.Flush()
	return dom
}

// RenderSSR executes server-side rendering for path using env's attached *app.App.
func (e *Env) RenderSSR(path string) SSRResponse {
	e.t.Helper()
	if e == nil || e.app == nil {
		if e != nil && e.t != nil {
			e.t.Fatalf("testkit.RenderSSR: no *app.App configured (use testkit.WithApp)")
		}
		return SSRResponse{}
	}
	if path == "" {
		path = "/"
	}

	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, vals := range e.headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("Accept-Language") == "" && e.locale != "" {
		req.Header.Set("Accept-Language", e.locale)
	}

	ssrCtx := e.ctx
	e.mu.Lock()
	hasRPCMocks := len(e.rpcMocks) > 0
	e.mu.Unlock()
	if !hasRPCMocks {
		ssrCtx = rpc.WithTransport(ssrCtx, nil)
	}
	res, err := e.app.RenderToString(ssrCtx, req)
	if err != nil {
		e.t.Fatalf("testkit.RenderSSR(%q): %v", path, err)
	}

	return SSRResponse{
		Status:   res.Status,
		Headers:  res.Headers,
		HTML:     res.HTML,
		CSS:      res.CSS,
		BootJSON: res.BootJSON,
		Title:    extractHTMLTitle(res.HTML),
	}
}

// RenderSSR renders path server-side using a without requiring an explicit Env.
func RenderSSR(t testing.TB, a *app.App, path string) SSRResponse {
	t.Helper()
	env := New(t, WithApp(a))
	return env.RenderSSR(path)
}

// HydrateSSR renders path on the server, parses the resulting HTML into a
// headless TestDOM, and hydrates the client tree. It fails via t.Fatalf if any
// hydration mismatch occurs.
func (e *Env) HydrateSSR(path string) *TestDOM {
	e.t.Helper()
	dom, warns := e.hydrateSSR(path, nil, false)
	if len(warns) > 0 {
		e.t.Fatalf("testkit.HydrateSSR(%q) detected %d hydration mismatch(es):\n%s",
			path, len(warns), strings.Join(warns, "\n"))
	}
	return dom
}

// RoundTripHydrate renders path server-side, parses the HTML, and hydrates it
// into a live TestDOM, failing the test if any mismatch occurs.
func RoundTripHydrate(t testing.TB, a *app.App, path string) *TestDOM {
	t.Helper()
	env := New(t, WithApp(a), InitialURL(path))
	return env.HydrateSSR(path)
}

// RoundTripHydrateMismatch renders path server-side, applies mutateHTML to the
// SSR output, hydrates it with scoped subtree recovery enabled, and returns the
// live recovered TestDOM along with all FW-HYDRATE-MISMATCH warnings.
func RoundTripHydrateMismatch(t testing.TB, a *app.App, path string, mutateHTML func(string) string) (*TestDOM, []string) {
	t.Helper()
	env := New(t, WithApp(a), InitialURL(path))
	return env.hydrateSSR(path, mutateHTML, true)
}

func extractHTMLTitle(htmlStr string) string {
	lower := strings.ToLower(htmlStr)
	start := strings.Index(lower, "<title")
	if start < 0 {
		return ""
	}
	gt := strings.IndexByte(lower[start:], '>')
	if gt < 0 {
		return ""
	}
	start += gt + 1
	end := strings.Index(lower[start:], "</title>")
	if end < 0 {
		return ""
	}
	return html.UnescapeString(htmlStr[start : start+end])
}

type bootJSONPayload struct {
	Locale    string                     `json:"locale"`
	Resources map[string]json.RawMessage `json:"resources"`
	Route     struct {
		Loaders map[string]json.RawMessage `json:"loaders"`
	} `json:"route"`
}

func (e *Env) hydrateSSR(path string, mutateHTML func(string) string, recoverMismatch bool) (*TestDOM, []string) {
	e.t.Helper()
	if e.app == nil {
		e.t.Fatalf("testkit.HydrateSSR: no *app.App configured (use testkit.WithApp)")
	}
	if path == "" {
		path = e.initialURL
	}
	if path == "" {
		path = "/"
	}

	ssr := e.RenderSSR(path)
	htmlStr := ssr.HTML
	if mutateHTML != nil {
		htmlStr = mutateHTML(htmlStr)
	}

	docNodes := parseHTMLFragment(htmlStr)
	docRoot := &domNode{kind: kindRoot, children: docNodes}
	for _, c := range docNodes {
		c.parent = docRoot
	}

	// Seed boot data into runtime if present.
	var routeLoaderBoot map[string][]byte
	bootLocale := ""
	if bootEl := findNodeDFS(docRoot, func(n *domNode) bool {
		return n.kind == kindElement && n.attrs["id"] == "__fw_boot"
	}); bootEl != nil {
		rawBoot := strings.TrimSpace(nodeText(bootEl))
		if rawBoot != "" {
			var bp bootJSONPayload
			if err := json.Unmarshal([]byte(rawBoot), &bp); err == nil {
				bootLocale = bp.Locale
				for k, v := range bp.Resources {
					rxinternal.SetBootData(e.rt, k, v)
				}
				if len(bp.Route.Loaders) > 0 {
					routeLoaderBoot = make(map[string][]byte, len(bp.Route.Loaders))
					for k, v := range bp.Route.Loaders {
						routeLoaderBoot[k] = v
						rxinternal.SetBootData(e.rt, k, v)
					}
				}
			}
		}
	}

	appRoot := findNodeDFS(docRoot, func(n *domNode) bool {
		return n.kind == kindElement && (n.attrs["data-fw-root"] != "" || n.attrs["id"] == "app")
	})

	dom := newTestDOM(e.t, e, e.ctx, e.rootOwner)
	dom.title = extractHTMLTitle(htmlStr)
	e.registerDOM(dom)

	if appRoot == nil {
		warns := []string{fmt.Sprintf("[%s] missing root mount element [data-fw-root] / #app", errcode.HydrateMismatch)}
		return dom, warns
	}

	// Move appRoot children under dom.root so queries operate on the app tree.
	dom.root.children = appRoot.children
	for _, c := range dom.root.children {
		c.parent = dom.root
	}

	// Resolve route and build client view tree.
	reqCtx := e.ctx
	switch {
	case bootLocale != "":
		reqCtx = i18n.WithLocale(reqCtx, bootLocale)
	case e.locale != "":
		reqCtx = i18n.WithLocale(reqCtx, e.locale)
	}
	if bootLocale != "" {
		reqCtx = e.app.BindI18n(reqCtx, bootLocale)
	} else {
		reqCtx = e.app.BindI18n(reqCtx, e.locale)
	}
	reqCtx = e.app.ApplySetup(reqCtx)
	// Bind the router to the app context, as app.MountContext does, so that
	// in-app navigation renders with the app's providers (WithProvide and
	// WithProvideFactory keys). The mounted tree is left as rendered: testkit
	// does not swap the DOM on navigation.
	routerCtx := e.app.Mux().Bind(reqCtx, path, nil)
	if len(routeLoaderBoot) > 0 {
		routerCtx.SetCodec(jsonBootCodec{})
		routerCtx.SetBootData(routeLoaderBoot)
	}
	reqCtx = router.WithContext(reqCtx, routerCtx)
	matchRes, err := e.app.Mux().Resolve(reqCtx, path)
	if err != nil {
		e.t.Fatalf("testkit.HydrateSSR(%q) route resolve: %v", path, err)
	}

	rxinternal.BeginMount(e.rt)
	clientNode, renderErr := matchRes.Render(reqCtx)
	if renderErr != nil && clientNode == nil {
		clientNode = h.None()
	}
	routerCtx.CommitMatch(matchRes)

	idx := buildSSRIndex(dom.root)
	hyd := &hydrator{
		dom:             dom,
		docRoot:         docRoot,
		idx:             idx,
		recoverMismatch: recoverMismatch,
	}
	hyd.hydrateNode(reqCtx, dom.root, newCursor(dom.root), clientNode)
	rxinternal.EndMount(e.rt)
	e.Flush()

	return dom, hyd.warns
}

type ssrIndex struct {
	elements     map[string]*domNode
	openMarkers  map[string]*domNode
	closeMarkers map[string]*domNode
}

func isSSRBoundaryElement(n *domNode) bool {
	if n == nil || n.kind != kindElement || n.attrs["data-fw"] != "" {
		return false
	}
	if n.attrs[app.RenderStaticAttr] == "1" {
		return true
	}
	if name := n.attrs[app.IslandAttrName]; name != "" && app.IsValidIslandName(name) {
		return true
	}
	return false
}

func buildSSRIndex(root *domNode) *ssrIndex {
	idx := &ssrIndex{
		elements:     make(map[string]*domNode),
		openMarkers:  make(map[string]*domNode),
		closeMarkers: make(map[string]*domNode),
	}
	var walk func(n *domNode)
	walk = func(n *domNode) {
		if n == nil {
			return
		}
		if n != root && isSSRBoundaryElement(n) {
			return
		}
		if n.kind == kindElement {
			if fw := n.attrs["data-fw"]; fw != "" {
				idx.elements[fw] = n
			}
		} else if n.kind == kindComment {
			if strings.HasPrefix(n.text, "$") {
				idx.openMarkers[n.text[1:]] = n
			} else if strings.HasPrefix(n.text, "/") {
				idx.closeMarkers[n.text[1:]] = n
			}
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return idx
}

type childCursor struct {
	parent *domNode
	pos    int
}

func newCursor(parent *domNode) *childCursor {
	return &childCursor{parent: parent, pos: 0}
}

func (c *childCursor) nextElement(tag string) *domNode {
	if c == nil || c.parent == nil {
		return nil
	}
	for c.pos < len(c.parent.children) {
		n := c.parent.children[c.pos]
		c.pos++
		if n.kind == kindElement && n.tag == tag {
			return n
		}
		if n.kind == kindElement {
			return nil
		}
	}
	return nil
}

func (c *childCursor) advancePast(target *domNode) {
	if c == nil || c.parent == nil || target == nil {
		return
	}
	for i := c.pos; i < len(c.parent.children); i++ {
		if c.parent.children[i] == target {
			c.pos = i + 1
			return
		}
	}
}

// skipRawHTML advances the cursor past the top-level elements that a
// RawHTMLNode produced in the SSR output, so the next static sibling is
// matched against its own element instead of the raw markup's first one.
func (c *childCursor) skipRawHTML(raw string) {
	if c == nil || c.parent == nil {
		return
	}
	want := 0
	for _, n := range parseHTMLFragment(raw) {
		if n.kind == kindElement {
			want++
		}
	}
	for ; want > 0 && c.pos < len(c.parent.children); c.pos++ {
		if c.parent.children[c.pos].kind == kindElement {
			want--
		}
	}
}

type hydrator struct {
	dom             *TestDOM
	docRoot         *domNode
	idx             *ssrIndex
	scopePrefix     string
	nextChildIdx    int
	nextAwaitIdx    int
	inRawText       bool
	recoverMismatch bool
	warns           []string
}

func (hy *hydrator) fork(scope string) *hydrator {
	return &hydrator{
		dom:             hy.dom,
		docRoot:         hy.docRoot,
		idx:             hy.idx,
		scopePrefix:     scope,
		inRawText:       hy.inRawText,
		recoverMismatch: hy.recoverMismatch,
		warns:           hy.warns,
	}
}

func (hy *hydrator) mergeWarns(sub *hydrator) {
	if sub != nil && len(sub.warns) > len(hy.warns) {
		hy.warns = sub.warns
	}
}

func (hy *hydrator) nextScope() string {
	idx := hy.nextChildIdx
	hy.nextChildIdx++
	if hy.scopePrefix == "" {
		return strconv.Itoa(idx)
	}
	return hy.scopePrefix + "." + strconv.Itoa(idx)
}

func (hy *hydrator) mismatch(msg string) {
	hy.warns = append(hy.warns, fmt.Sprintf("[%s] %s", errcode.HydrateMismatch, msg))
}

func (hy *hydrator) hydrateNode(ctx context.Context, parent *domNode, cur *childCursor, node h.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return

	case view.TextNode, *view.TextNode:
		// Static text already rendered in SSR.
		return

	case view.RawHTMLNode:
		cur.skipRawHTML(n.HTML)
		return

	case *view.RawHTMLNode:
		if n != nil {
			cur.skipRawHTML(n.HTML)
		}
		return

	case *view.BindTextNode:
		if n == nil {
			return
		}
		if hy.inRawText {
			if n.Eval != nil {
				expected := n.Eval(rx.Untracked())
				actual := nodeText(parent)
				if actual != expected {
					hy.mismatch(fmt.Sprintf("raw text mismatch in <%s>: ssr=%q client=%q", parent.tag, actual, expected))
					if hy.recoverMismatch {
						hy.dom.setChildren(parent, []*domNode{{kind: kindText, text: expected}})
					}
				}
				rx.WatchSync(ctx, func(t *rx.Track) {
					val := n.Eval(t)
					hy.dom.mu.Lock()
					for _, old := range parent.children {
						old.parent = nil
					}
					parent.children = []*domNode{{kind: kindText, text: val, parent: parent}}
					if parent.tag == "textarea" {
						parent.value = val
						parent.hasValue = true
					}
					hy.dom.mu.Unlock()
				})
			}
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing text hydration markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		tn := hy.ensureTextBetween(openM, closeM)
		if n.Eval != nil {
			expected := n.Eval(rx.Untracked())
			if tn.text != expected {
				hy.mismatch(fmt.Sprintf("text mismatch at scope %s: ssr=%q client=%q", scope, tn.text, expected))
				if hy.recoverMismatch {
					tn.text = expected
				}
			}
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := n.Eval(t)
				hy.dom.mu.Lock()
				tn.text = val
				hy.dom.mu.Unlock()
			})
		}

	case *view.BindIntNode:
		if n == nil {
			return
		}
		if hy.inRawText {
			if n.Eval != nil {
				expected := strconv.Itoa(n.Eval(rx.Untracked()))
				actual := nodeText(parent)
				if actual != expected {
					hy.mismatch(fmt.Sprintf("raw int mismatch in <%s>: ssr=%q client=%q", parent.tag, actual, expected))
					if hy.recoverMismatch {
						hy.dom.setChildren(parent, []*domNode{{kind: kindText, text: expected}})
					}
				}
				rx.WatchSync(ctx, func(t *rx.Track) {
					val := strconv.Itoa(n.Eval(t))
					hy.dom.mu.Lock()
					for _, old := range parent.children {
						old.parent = nil
					}
					parent.children = []*domNode{{kind: kindText, text: val, parent: parent}}
					if parent.tag == "textarea" {
						parent.value = val
						parent.hasValue = true
					}
					hy.dom.mu.Unlock()
				})
			}
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing int hydration markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		tn := hy.ensureTextBetween(openM, closeM)
		if n.Eval != nil {
			expected := strconv.Itoa(n.Eval(rx.Untracked()))
			if tn.text != expected {
				hy.mismatch(fmt.Sprintf("int mismatch at scope %s: ssr=%q client=%q", scope, tn.text, expected))
				if hy.recoverMismatch {
					tn.text = expected
				}
			}
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := strconv.Itoa(n.Eval(t))
				hy.dom.mu.Lock()
				tn.text = val
				hy.dom.mu.Unlock()
			})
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
				hy.dom.applyHeadDirective(hd, ctx)
				continue
			}
			if child, ok := item.(view.Node); ok {
				hy.hydrateNode(ctx, parent, cur, child)
			}
		}

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		hy.hydrateElement(ctx, parent, cur, n)

	case *view.CondNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing CondNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateCond(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.SwitchNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing SwitchNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateSwitch(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.ForNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing ForNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateFor(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.ErrorBoundaryNode:
		if n == nil {
			return
		}
		hy.hydrateErrorBoundary(ctx, parent, cur, n)

	case *view.SuspenseNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers["sus:"+scope]
		closeM := hy.idx.closeMarkers["$sus:"+scope]
		sub := hy.fork(scope)
		if n.Child != nil {
			if openM != nil && closeM != nil && openM.parent == closeM.parent {
				sub.hydrateNode(ctx, openM.parent, newCursorBetween(openM, closeM), n.Child(ctx))
				cur.advancePast(closeM)
			} else {
				sub.hydrateNode(ctx, parent, cur, n.Child(ctx))
			}
		}
		hy.mergeWarns(sub)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		hy.hydrateAwait(ctx, parent, cur, n)

	case *view.PortalNode:
		if n == nil {
			return
		}
		hy.hydratePortal(ctx, n)

	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		if slotEl := hy.dom.findByID(n.ID); slotEl != nil {
			cur.advancePast(slotEl)
		}
	}
}

func (hy *hydrator) hydrateErrorBoundary(ctx context.Context, parent *domNode, cur *childCursor, n *view.ErrorBoundaryNode) {
	scope := hy.nextScope()
	openM := hy.idx.openMarkers["eb:"+scope]
	closeM := hy.idx.closeMarkers["$eb:"+scope]
	hasMarkers := openM != nil && closeM != nil && openM.parent == closeM.parent

	var fallbackHost *domNode
	if !hasMarkers {
		fallbackHost = newAnchorNode()
		hy.dom.appendChild(parent, fallbackHost)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var childOwner *rx.Owner

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
		})
	}

	var mountFreshChild func()
	showFallback := func(err error) {
		if childOwner != nil {
			childOwner.Dispose()
			childOwner = nil
		}
		anchor := newAnchorNode()
		if n.Fallback != nil {
			hy.dom.mountNode(ctx, anchor, n.Fallback(err, func() {
				mountFreshChild()
			}))
		}
		if hasMarkers {
			hy.replaceRange(openM, closeM, anchor)
		} else {
			hy.dom.setChildren(fallbackHost, []*domNode{anchor})
		}
	}

	mountFreshChild = func() {
		if childOwner != nil {
			childOwner.Dispose()
		}
		var childCtx context.Context
		if parentOwner != nil {
			childOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, childOwner)
		} else {
			childCtx, childOwner = rx.NewRootContext(ctx)
		}
		var asyncErr error
		childOwner.SetErrorHandler(func(err error) bool {
			asyncErr = err
			showFallback(err)
			return true
		})

		anchor := newAnchorNode()
		var panicErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					panicErr = &app.PanicError{Value: rec}
				}
			}()
			if n.Child != nil {
				hy.dom.mountNode(childCtx, anchor, n.Child(childCtx))
			}
		}()
		if panicErr != nil && asyncErr == nil {
			showFallback(panicErr)
			return
		}
		if asyncErr == nil {
			if hasMarkers {
				hy.replaceRange(openM, closeM, anchor)
			} else {
				hy.dom.setChildren(fallbackHost, []*domNode{anchor})
			}
		}
	}

	var childCtx context.Context
	if parentOwner != nil {
		childOwner = parentOwner.NewChild()
		childCtx = rx.WithOwner(ctx, childOwner)
	} else {
		childCtx, childOwner = rx.NewRootContext(ctx)
	}
	var asyncErr error
	childOwner.SetErrorHandler(func(err error) bool {
		asyncErr = err
		showFallback(err)
		return true
	})

	sub := hy.fork(scope)
	var panicErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicErr = &app.PanicError{Value: rec}
			}
		}()
		if n.Child != nil {
			if hasMarkers {
				sub.hydrateNode(childCtx, openM.parent, newCursorBetween(openM, closeM), n.Child(childCtx))
				cur.advancePast(closeM)
			} else {
				sub.hydrateNode(childCtx, parent, cur, n.Child(childCtx))
			}
		}
	}()
	hy.mergeWarns(sub)
	if panicErr != nil && asyncErr == nil {
		showFallback(panicErr)
	}
}

func (hy *hydrator) hydrateAwait(ctx context.Context, parent *domNode, cur *childCursor, n *view.AwaitNode) {
	awaitIdx := hy.nextAwaitIdx
	hy.nextAwaitIdx++
	awKey := "aw:" + hy.scopePrefix + ":" + strconv.Itoa(awaitIdx)
	openM := hy.idx.openMarkers[awKey]
	closeM := hy.idx.closeMarkers["$"+awKey]
	hasMarkers := openM != nil && closeM != nil && openM.parent == closeM.parent

	var fallbackAnchor *domNode
	if !hasMarkers {
		fallbackAnchor = newAnchorNode()
		hy.dom.appendChild(parent, fallbackAnchor)
	}

	awaitID := hy.dom.nextID.Add(1)
	tracker, _ := ctx.Value(suspenseCtxKey{}).(*suspenseTracker)
	owner, _ := rx.OwnerFromContext(ctx)
	if owner != nil && tracker != nil {
		owner.OnCleanup(func() {
			tracker.setPending(awaitID, false)
		})
	}

	var hydrated bool
	var lastReady bool
	rx.WatchSync(ctx, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			hydrated = true
			if tracker != nil {
				tracker.setPending(awaitID, false)
			}
			if owner != nil {
				owner.ReportError(err)
			}
			return
		}
		if !hydrated {
			hydrated = true
			if ready {
				lastReady = true
				if hasMarkers {
					hy.hydrateNode(ctx, openM.parent, newCursorBetween(openM, closeM), resolved)
					cur.advancePast(closeM)
				} else {
					hy.hydrateNode(ctx, parent, cur, resolved)
				}
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				return
			}
			lastReady = false
			if hasMarkers {
				hy.replaceRange(openM, closeM, nil)
			} else {
				hy.dom.clearChildren(fallbackAnchor)
			}
			if tracker != nil {
				tracker.setPending(awaitID, true)
			}
			return
		}

		if ready {
			if !lastReady {
				lastReady = true
				if hasMarkers {
					anchor := newAnchorNode()
					hy.dom.mountNode(ctx, anchor, resolved)
					hy.replaceRange(openM, closeM, anchor)
				} else {
					hy.dom.clearChildren(fallbackAnchor)
					hy.dom.mountNode(ctx, fallbackAnchor, resolved)
				}
			}
			if tracker != nil {
				tracker.setPending(awaitID, false)
			}
			return
		}
		lastReady = false
		if hasMarkers {
			hy.replaceRange(openM, closeM, nil)
		} else {
			hy.dom.clearChildren(fallbackAnchor)
		}
		if tracker != nil {
			tracker.setPending(awaitID, true)
		}
	})
}

func (hy *hydrator) hydratePortal(ctx context.Context, n *view.PortalNode) {
	scope := hy.nextScope()
	if n.Child == nil {
		return
	}
	target := hy.dom.root
	if n.TargetSelector != "" && n.TargetSelector != "body" {
		hy.dom.requireSupportedPortalSelector(n.TargetSelector)
		if found := hy.dom.findSelectorFrom(nil, n.TargetSelector); found != nil {
			target = found
		} else if hy.docRoot != nil {
			if found := findSelectorNode(hy.docRoot, n.TargetSelector); found != nil {
				// Attach sibling portal target (e.g. DocumentShell's #modal-root) into dom.root so TestDOM queries find it too.
				hy.dom.appendChild(hy.dom.root, found)
				target = found
			}
		}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var childOwner *rx.Owner
	var childCtx context.Context
	if parentOwner != nil {
		childOwner = parentOwner.NewChild()
		childCtx = rx.WithOwner(ctx, childOwner)
	} else {
		childCtx, childOwner = rx.NewRootContext(ctx)
	}

	portalIdx := buildSSRIndex(target)
	sub := &hydrator{
		dom:             hy.dom,
		docRoot:         hy.docRoot,
		idx:             portalIdx,
		scopePrefix:     scope,
		recoverMismatch: hy.recoverMismatch,
	}
	openP := portalIdx.openMarkers["p:"+scope]
	closeP := portalIdx.closeMarkers["$p:"+scope]
	var portalCur *childCursor
	if openP != nil && closeP != nil && openP.parent == closeP.parent {
		portalCur = newCursorBetween(openP, closeP)
	} else {
		portalCur = newCursor(target)
	}
	startPos := portalCur.pos
	sub.hydrateNode(childCtx, target, portalCur, n.Child(childCtx))

	var cleanupNodes []*domNode
	if len(sub.warns) > 0 && hy.recoverMismatch {
		hy.warns = append(hy.warns, sub.warns...)
		childOwner.Dispose()
		if parentOwner != nil {
			childOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, childOwner)
		} else {
			childCtx, childOwner = rx.NewRootContext(ctx)
		}
		if target != hy.dom.root {
			hy.dom.clearChildren(target)
		}
		anchor := newAnchorNode()
		hy.dom.appendChild(target, anchor)
		hy.dom.mountNode(childCtx, anchor, n.Child(childCtx))
		cleanupNodes = []*domNode{anchor}
	} else {
		hy.warns = append(hy.warns, sub.warns...)
		if target != hy.dom.root {
			hy.dom.mu.RLock()
			if portalCur.pos > startPos && portalCur.pos <= len(target.children) {
				cleanupNodes = append([]*domNode(nil), target.children[startPos:portalCur.pos]...)
			} else if target.attrs["data-fw-portal-slot"] != "" {
				cleanupNodes = append([]*domNode(nil), target.children...)
			}
			hy.dom.mu.RUnlock()
		}
	}

	if parentOwner != nil {
		ownerRef := childOwner
		nodesRef := cleanupNodes
		parentOwner.OnCleanup(func() {
			if ownerRef != nil {
				ownerRef.Dispose()
			}
			for _, cn := range nodesRef {
				hy.dom.removeNode(cn)
			}
		})
	}
}

func (h *hydrator) ensureTextBetween(openM, closeM *domNode) *domNode {
	p := openM.parent
	for i := 0; i < len(p.children); i++ {
		if p.children[i] == openM {
			if i+1 < len(p.children) && p.children[i+1] != closeM && p.children[i+1].kind == kindText {
				return p.children[i+1]
			}
			tn := &domNode{kind: kindText, parent: p}
			p.children = append(p.children[:i+1], append([]*domNode{tn}, p.children[i+1:]...)...)
			return tn
		}
	}
	return &domNode{kind: kindText}
}

func (h *hydrator) replaceRange(openM, closeM *domNode, replacement *domNode) {
	p := openM.parent
	if p == nil {
		return
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	oi, ci := -1, -1
	for i, c := range p.children {
		if c == openM {
			oi = i
		} else if c == closeM {
			ci = i
			break
		}
	}
	if oi < 0 || ci <= oi {
		return
	}
	for i := oi + 1; i < ci; i++ {
		p.children[i].parent = nil
	}
	var mid []*domNode
	if replacement != nil {
		replacement.parent = p
		mid = []*domNode{replacement}
	}
	next := make([]*domNode, 0, len(p.children)-(ci-oi-1)+len(mid))
	next = append(next, p.children[:oi+1]...)
	next = append(next, mid...)
	next = append(next, p.children[ci:]...)
	p.children = next
}

func (h *hydrator) hydrateCond(ctx context.Context, scope string, openM, closeM *domNode, n *view.CondNode) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hasBranch   bool
		lastCond    bool
	)

	// Initial hydration pass.
	initCond := false
	if n.When != nil {
		initCond = n.When(rx.Untracked())
	}
	if parentOwner != nil {
		branchOwner = parentOwner.NewChild()
	} else {
		_, branchOwner = rx.NewRootContext(ctx)
	}
	branchCtx := rx.WithOwner(ctx, branchOwner)
	lastCond = initCond
	hasBranch = true

	var initNode view.Node
	if initCond && n.Then != nil {
		initNode = n.Then(branchCtx)
	} else if !initCond && n.Otherwise != nil {
		initNode = n.Otherwise(branchCtx)
	}
	sub := h.fork(scope)
	sub.hydrateNode(branchCtx, openM.parent, newCursorBetween(openM, closeM), initNode)
	h.mergeWarns(sub)

	rx.WatchSync(ctx, func(t *rx.Track) {
		cond := false
		if n.When != nil {
			cond = n.When(t)
		}
		if hasBranch && cond == lastCond {
			return
		}
		if branchOwner != nil {
			branchOwner.Dispose()
		}
		lastCond = cond
		hasBranch = true

		if parentOwner != nil {
			branchOwner = parentOwner.NewChild()
			branchCtx = rx.WithOwner(ctx, branchOwner)
		} else {
			branchCtx, branchOwner = rx.NewRootContext(ctx)
		}
		anchor := newAnchorNode()
		if cond && n.Then != nil {
			h.dom.mountNode(branchCtx, anchor, n.Then(branchCtx))
		} else if !cond && n.Otherwise != nil {
			h.dom.mountNode(branchCtx, anchor, n.Otherwise(branchCtx))
		}
		h.replaceRange(openM, closeM, anchor)
	})
}

func (h *hydrator) hydrateSwitch(ctx context.Context, scope string, openM, closeM *domNode, n *view.SwitchNode) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		hasBranch   bool
		lastIdx     int
	)
	if n.Eval == nil {
		return
	}
	initIdx, initFn := n.Eval(rx.Untracked())
	if parentOwner != nil {
		branchOwner = parentOwner.NewChild()
	} else {
		_, branchOwner = rx.NewRootContext(ctx)
	}
	branchCtx := rx.WithOwner(ctx, branchOwner)
	lastIdx = initIdx
	hasBranch = true
	if initFn != nil {
		sub := h.fork(scope)
		sub.hydrateNode(branchCtx, openM.parent, newCursorBetween(openM, closeM), initFn(branchCtx))
		h.mergeWarns(sub)
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		idx, fn := n.Eval(t)
		if hasBranch && idx == lastIdx {
			return
		}
		if branchOwner != nil {
			branchOwner.Dispose()
		}
		lastIdx = idx
		hasBranch = true
		if parentOwner != nil {
			branchOwner = parentOwner.NewChild()
			branchCtx = rx.WithOwner(ctx, branchOwner)
		} else {
			branchCtx, branchOwner = rx.NewRootContext(ctx)
		}
		anchor := newAnchorNode()
		if fn != nil {
			h.dom.mountNode(branchCtx, anchor, fn(branchCtx))
		}
		h.replaceRange(openM, closeM, anchor)
	})
}
func (h *hydrator) hydrateFor(ctx context.Context, scope string, openM, closeM *domNode, n *view.ForNode) {
	if n.Rows == nil {
		return
	}
	parentOwner, _ := rx.OwnerFromContext(ctx)
	rows := n.Rows(rx.Untracked())
	rec := newForReconciler(h.dom, ctx, n)
	rowOpens := make([]*domNode, 0, len(rows))

	for _, row := range rows {
		escKey := url.QueryEscape(row.Key)
		rowScope := scope + ":K:" + escKey
		rOpen := h.idx.openMarkers[rowScope]
		if rOpen == nil {
			h.mismatch("missing ForRow marker " + rowScope)
			if h.recoverMismatch {
				anchor := newAnchorNode()
				h.dom.mountNode(ctx, anchor, n)
				h.replaceRange(openM, closeM, anchor)
			}
			return
		}
		var rowOwner *rx.Owner
		var rowCtx context.Context
		if parentOwner != nil {
			rowOwner = parentOwner.NewChild()
			rowCtx = rx.WithOwner(ctx, rowOwner)
		} else {
			rowCtx, rowOwner = rx.NewRootContext(ctx)
		}
		sub := h.fork(rowScope)
		if row.Render != nil {
			sub.hydrateNode(rowCtx, rOpen.parent, newCursorAfter(rOpen), row.Render(rowCtx))
		}
		h.mergeWarns(sub)
		rec.active = append(rec.active, &forRowState{key: row.Key, owner: rowOwner, anchor: newAnchorNode()})
		rowOpens = append(rowOpens, rOpen)
	}

	// Watch for subsequent reactive list updates. The server-rendered row
	// nodes are adopted into per-row anchors on the first update so unchanged
	// keys keep both their owner and their DOM nodes, like the real client.
	var (
		initialized bool
		container   *domNode
	)
	rowEnd := "/" + scope + ":K"
	rx.WatchSync(ctx, func(t *rx.Track) {
		curRows := n.Rows(t)
		if !initialized {
			initialized = true
			return
		}
		if container == nil {
			container = h.adoptForRows(openM, closeM, rowEnd, rowOpens, rec.active)
		}
		rec.reconcile(curRows, func(children []*domNode) {
			h.dom.setChildren(container, children)
		})
	})
}

// adoptForRows moves the server-rendered nodes of each hydrated row into its
// row anchor and replaces the region between openM and closeM (row markers
// included) with one container anchor holding those row anchors in order.
func (h *hydrator) adoptForRows(openM, closeM *domNode, rowEnd string, rowOpens []*domNode, active []*forRowState) *domNode {
	container := newAnchorNode()
	p := openM.parent
	if p == nil {
		return container
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	for i, rOpen := range rowOpens {
		start := -1
		for j, c := range p.children {
			if c == rOpen {
				start = j + 1
				break
			}
		}
		if start < 0 {
			continue
		}
		anchor := active[i].anchor
		for j := start; j < len(p.children); j++ {
			c := p.children[j]
			if c.kind == kindComment && c.text == rowEnd {
				break
			}
			c.parent = anchor
			anchor.children = append(anchor.children, c)
		}
		anchor.parent = container
		container.children = append(container.children, anchor)
	}
	oi, ci := -1, -1
	for i, c := range p.children {
		if c == openM {
			oi = i
		} else if c == closeM {
			ci = i
			break
		}
	}
	if oi < 0 || ci <= oi {
		return container
	}
	for i := oi + 1; i < ci; i++ {
		if p.children[i].parent == p {
			p.children[i].parent = nil
		}
	}
	container.parent = p
	next := make([]*domNode, 0, len(p.children)-(ci-oi-1)+1)
	next = append(next, p.children[:oi+1]...)
	next = append(next, container)
	next = append(next, p.children[ci:]...)
	p.children = next
	return container
}

func newCursorBetween(openM, closeM *domNode) *childCursor {
	p := openM.parent
	if p == nil {
		return nil
	}
	for i, c := range p.children {
		if c == openM {
			return &childCursor{parent: p, pos: i + 1}
		}
	}
	return newCursor(p)
}

func newCursorAfter(openM *domNode) *childCursor {
	p := openM.parent
	if p == nil {
		return nil
	}
	for i, c := range p.children {
		if c == openM {
			return &childCursor{parent: p, pos: i + 1}
		}
	}
	return newCursor(p)
}

func isRCDATAOrRAWTEXTTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "textarea", "title", "option", "style", "script":
		return true
	default:
		return false
	}
}

func containsBindTextOrInt(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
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

func isDynamicElement(el *view.ElementNode) bool {
	isRaw := isRCDATAOrRAWTEXTTag(el.Tag)
	for _, item := range el.Items {
		switch it := item.(type) {
		case view.DynamicAttr, view.DynamicBoolAttr,
			view.BindValueItem, view.BindCheckedItem, view.BindSelectItem,
			view.BindFilesItem, view.EventHandler, view.RefBinding,
			view.MountHook, view.DynamicStyleItem, view.DynamicCSSVarItem:
			return true
		case view.Node:
			if isRaw && containsBindTextOrInt(it) {
				return true
			}
		}
	}
	return false
}

func hasHydrationBoundaryMarker(el *view.ElementNode) bool {
	if el == nil {
		return false
	}
	marked := false
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && len(it.Name) == 14 {
				if (it.Name == app.RenderStaticAttr && it.Value == "1") ||
					(it.Name == app.IslandAttrName && app.IsValidIslandName(it.Value)) {
					marked = true
				}
			}
		case view.StyleItem, view.ExternalClassItem, view.Node:
			// Static metadata or child node (skipped when marked).
		default:
			// DynamicAttr, DynamicBoolAttr, Bind*, EventHandler,
			// GlobalEventHandler, RefBinding, MountHook, DynamicStyleItem,
			// DynamicCSSVarItem, HeadDirective.
			return false
		}
	}
	return marked
}

func containsBindOrControl(node view.Node) bool {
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
			if child, ok := item.(view.Node); ok && containsBindOrControl(child) {
				return true
			}
		}
	}
	return false
}

func (hy *hydrator) advanceSkippedScopes(node view.Node) {
	hy.advanceSkippedScopesRaw(node, hy.inRawText)
}

func (hy *hydrator) advanceSkippedScopesRaw(node view.Node, inRawText bool) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *view.BindTextNode:
		if n != nil && !inRawText {
			hy.nextChildIdx++
		}
	case *view.BindIntNode:
		if n != nil && !inRawText {
			hy.nextChildIdx++
		}
	case *view.CondNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.SwitchNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.ForNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.ErrorBoundaryNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.SuspenseNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.PortalNode:
		if n != nil {
			hy.nextChildIdx++
		}
	case *view.AwaitNode:
		if n != nil && n.Poll != nil {
			hy.nextAwaitIdx++
		}
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				hy.advanceSkippedScopesRaw(child, inRawText)
			}
		}
	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		isRaw := isRCDATAOrRAWTEXTTag(n.Tag)
		isDynamic := false
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.DynamicAttr, view.DynamicBoolAttr,
				view.BindValueItem, view.BindCheckedItem, view.BindSelectItem,
				view.BindFilesItem, view.EventHandler, view.RefBinding,
				view.MountHook, view.DynamicStyleItem, view.DynamicCSSVarItem:
				isDynamic = true
			case view.Node:
				if isRaw && !isDynamic && containsBindOrControl(it) {
					isDynamic = true
				}
			}
			if isDynamic {
				break
			}
		}
		if isDynamic {
			hy.nextChildIdx++
		}
		if isVoidHTMLTag(n.Tag) {
			return
		}
		childRaw := inRawText || isRaw
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				hy.advanceSkippedScopesRaw(child, childRaw)
			}
		}
	}
}

func (h *hydrator) hydrateElement(ctx context.Context, parent *domNode, cur *childCursor, el *view.ElementNode) {
	wantTag := strings.ToLower(el.Tag)
	// SSR omits a script/style nested in a script/style, so there is no DOM
	// node to adopt; skipping it keeps the cursor aligned with the server HTML.
	if isScriptOrStyleTag(wantTag) && insideRawTextScript(parent) {
		return
	}
	if hasHydrationBoundaryMarker(el) {
		node := cur.nextElement(wantTag)
		if node == nil {
			h.mismatch(fmt.Sprintf("static element <%s> missing or mismatched", wantTag))
			if h.recoverMismatch {
				h.dom.mountNode(ctx, parent, el)
			}
			return
		}
		h.advanceSkippedScopes(el)
		return
	}
	dynamic := isDynamicElement(el)

	var node *domNode
	if dynamic {
		elScope := h.nextScope()
		node = h.idx.elements[elScope]
		if node == nil || node.tag != wantTag {
			h.mismatch(fmt.Sprintf("element mismatch at scope %s (want <%s>)", elScope, wantTag))
			cur.advancePast(node)
			if h.recoverMismatch {
				h.recoverElement(ctx, parent, node, el)
			}
			return
		}
		cur.advancePast(node)
	} else {
		node = cur.nextElement(wantTag)
		if node == nil {
			h.mismatch(fmt.Sprintf("static element <%s> missing or mismatched", wantTag))
			if h.recoverMismatch {
				h.dom.mountNode(ctx, parent, el)
			}
			return
		}
	}

	var (
		children   []view.Node
		refs       []view.RefBinding
		mountHooks []view.MountHook
	)

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.DynamicAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			kind := attrKindOf(name)
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := eval(t)
				if kind != attrKindPlain {
					val, _ = sanitizeAttrValue(kind, name, val, false)
				}
				h.dom.mu.Lock()
				if strings.EqualFold(name, "class") {
					node.classes = nil
					for _, c := range strings.Fields(val) {
						if c != "" && !containsStr(node.classes, c) {
							node.classes = append(node.classes, c)
						}
					}
				} else if val == "" {
					node.dropAttr(name)
					if name == "value" {
						node.value = ""
						node.hasValue = false
					}
				} else {
					node.putAttr(name, val)
					if name == "value" {
						node.value = val
						node.hasValue = true
					}
				}
				h.dom.mu.Unlock()
			})

		case view.DynamicBoolAttr:
			if isBlockedHarnessAttr(it.Name) || it.Eval == nil || laterAttrShadows(el.Items, i, it.Name) {
				continue
			}
			name := it.Name
			eval := it.Eval
			rx.WatchSync(ctx, func(t *rx.Track) {
				on := eval(t)
				h.dom.mu.Lock()
				node.putBool(name, on)
				h.dom.mu.Unlock()
			})

		case view.BindValueItem:
			cp := it
			node.bindVal = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					h.dom.mu.Lock()
					node.value = v
					node.hasValue = true
					node.attrs["value"] = v
					h.dom.mu.Unlock()
				})
			}

		case view.BindCheckedItem:
			cp := it
			node.bindChk = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					chk := cp.Read(t)
					h.dom.mu.Lock()
					node.checked = chk
					if chk {
						node.bools["checked"] = true
					} else {
						delete(node.bools, "checked")
					}
					h.dom.mu.Unlock()
				})
			}

		case view.BindSelectItem:
			cp := it
			node.bindSel = &cp
			if cp.Read != nil {
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := cp.Read(t)
					h.dom.mu.Lock()
					node.value = v
					node.hasValue = true
					h.dom.mu.Unlock()
				})
			}

		case view.BindFilesItem:
			cp := it
			node.bindFile = &cp

		case view.DynamicStyleItem:
			if it.When != nil && it.ClassName != "" {
				cls := it.ClassName
				when := it.When
				rx.WatchSync(ctx, func(t *rx.Track) {
					on := when(t)
					h.dom.mu.Lock()
					if on {
						if !containsStr(node.classes, cls) {
							node.classes = append(node.classes, cls)
						}
					} else {
						node.classes = removeStr(node.classes, cls)
					}
					h.dom.mu.Unlock()
				})
			}

		case view.DynamicCSSVarItem:
			if it.Eval != nil && it.VarName != "" {
				name := it.VarName
				eval := it.Eval
				rx.WatchSync(ctx, func(t *rx.Track) {
					v := eval(t)
					h.dom.mu.Lock()
					node.cssVars[name] = v
					h.dom.mu.Unlock()
				})
			}

		case view.EventHandler:
			ev := strings.ToLower(it.Event)
			node.events[ev] = append(node.events[ev], h.dom.bindEventHandler(ctx, it))

		case view.RefBinding:
			refs = append(refs, it)

		case view.MountHook:
			mountHooks = append(mountHooks, it)

		case view.HeadDirective:
			h.dom.applyHeadDirective(it, ctx)

		case view.Node:
			children = append(children, it)
		}
	}

	prevRaw := h.inRawText
	if isRCDATAOrRAWTEXTTag(el.Tag) {
		h.inRawText = true
	}
	childCur := newCursor(node)
	for _, child := range children {
		h.hydrateNode(ctx, node, childCur, child)
	}
	h.inRawText = prevRaw

	for _, ref := range refs {
		if ref.Bind != nil {
			if node.handle == nil {
				node.handle = &headlessHandle{dom: h.dom, el: node}
			}
			ref.Bind(node.handle)
		}
	}
	for _, mh := range mountHooks {
		if mh.Fn != nil {
			if node.handle == nil {
				node.handle = &headlessHandle{dom: h.dom, el: node}
			}
			fn := mh.Fn
			handle := node.handle
			rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
				fn(effCtx, handle)
			})
		}
	}
}

func (h *hydrator) recoverElement(ctx context.Context, parent, badNode *domNode, el *view.ElementNode) {
	anchor := newAnchorNode()
	h.dom.mountNode(ctx, anchor, el)

	targetParent := parent
	if badNode != nil && badNode.parent != nil {
		targetParent = badNode.parent
	}
	if targetParent == nil {
		return
	}

	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	if badNode != nil {
		for i, c := range targetParent.children {
			if c == badNode {
				anchor.parent = targetParent
				targetParent.children[i] = anchor
				badNode.parent = nil
				return
			}
		}
	}
	anchor.parent = targetParent
	targetParent.children = append(targetParent.children, anchor)
}

func containsStr(s []string, target string) bool {
	for _, x := range s {
		if x == target {
			return true
		}
	}
	return false
}

func removeStr(s []string, target string) []string {
	out := s[:0]
	for _, x := range s {
		if x != target {
			out = append(out, x)
		}
	}
	return out
}

// jsonBootCodec decodes route-loader boot payloads the way the server encodes
// them (JSON), so router.Loaded consumes seeded data instead of refetching.
type jsonBootCodec struct{}

func (jsonBootCodec) Marshal(v any) ([]byte, error)        { return json.Marshal(v) }
func (jsonBootCodec) Unmarshal(data []byte, dst any) error { return json.Unmarshal(data, dst) }
