//go:build !js || !wasm

package testkit

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"

	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"

	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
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

// jsonBootCodec decodes route-loader boot payloads the way the server encodes
// them (JSON), so router.Loaded consumes seeded data instead of refetching.
type jsonBootCodec struct{}

func (jsonBootCodec) Marshal(v any) ([]byte, error)        { return json.Marshal(v) }
func (jsonBootCodec) Unmarshal(data []byte, dst any) error { return json.Unmarshal(data, dst) }
