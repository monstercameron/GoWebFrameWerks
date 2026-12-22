//go:build js && wasm

package app

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Mount mounts or hydrates the application into the DOM element matching selector
// (e.g. "#app"), blocking until disposed by hot-swap or context cancellation.
//
// Mount BLOCKS: it does not return while the app is alive, so any statement
// after it in main (including app.MountIslands) is never reached. Call
// app.MountIslands before Mount, or from a WithOnMount hook:
//
//	dispose := app.MountIslands(ctx, reg) // before Mount
//	defer dispose()
//	if err := a.Mount("#app"); err != nil { panic(err) }
//
// When invoked inside a Web Worker scope, it delegates directly to ParallelRunner.ServeWorker.
func (a *App) Mount(selector string) error {
	return a.MountContext(context.Background(), selector)
}

// MountContext mounts or hydrates the application into selector bound to ctx,
// blocking until ctx is cancelled or __FW_HOTSWAP__.teardown() executes.
//
// Hand-off ordering: window.__FW_WASM_READY__ is set to true once after initial
// mount/hydration and the first synchronous rx.Effect flush (EndMount) complete,
// in the same synchronous JS/Wasm turn and before yielding to the browser event
// loop or running WithOnMount callbacks (such as OnMountReplayBootEvents). This
// guarantees AutoBridgeScript and BoostScript neither drop clicks (Wasm event
// handlers and initial effect state are already ready) nor double-handle clicks
// (no user event can interleave before the flag flips, and replayed boot events
// see the flag set). If mounting fails or ctx is already cancelled, the flag is
// never set; when all active mounts dispose, the flag is cleared to false.
func (a *App) MountContext(ctx context.Context, selector string) error {
	if a == nil {
		return errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Detect Web Worker scope FIRST before touching DOM or router.
	if isWorkerScope() {
		if a.parallel != nil {
			return a.parallel.ServeWorker(ctx)
		}
		g := js.Global()
		if postFn := g.Get("postMessage"); postFn.Type() == js.TypeFunction {
			msg := g.Get("Object").New()
			msg.Set("ready", false)
			msg.Set("code", string(errcode.ParallelNoPool))
			g.Call("postMessage", msg)
		}
		return errcode.New(errcode.ParallelNoPool, "worker booted without an app.ParallelRunner", nil)
	}

	rootCtx, rootOwner := rx.NewRootContext(jsutil.WithDispatchScope(ctx))
	defer rootOwner.Dispose()

	rt := newWasmRuntime(a, rootOwner)
	if jsNil(rt.js.doc) {
		return errcode.New(errcode.HydrateMissingRoot, "document is unavailable", nil)
	}

	mountEl := rt.js.query(selector)
	if jsNil(mountEl) {
		return errcode.New(errcode.HydrateMissingRoot, "mount target not found: "+selector, nil)
	}

	if devhook.Enabled {
		installDevtools(rootCtx)
		devhook.RegisterOwnerDOM(mountEl, devhook.OwnerMeta{
			ID:   1,
			Name: "AppRoot(" + selector + ")",
		})
		rx.OnCleanup(rootCtx, func() {
			devhook.UnregisterOwnerDOM(mountEl)
		})
	}

	rootOwner.SetErrorHandler(func(err error) bool {
		recordDevtoolsError(err)
		showDevPanicOverlay(err)
		if a.onClientCrash != nil {
			a.onClientCrash(err)
		}
		if a.onError != nil {
			a.onError(rootCtx, err)
			return true
		}
		return false
	})

	if a.parallel != nil {
		rootCtx = a.parallel.BindRuntime(rootCtx)
		rootOwner.OnCleanup(func() {
			_ = a.parallel.Close()
		})
	}

	boot, hasBoot := parseBootPayload(rt)
	versionSkew := false
	clientBuild := effectiveClientBuildHash(rt, a.buildHash)
	if hasBoot && boot.build != "" && boot.build != "dev" && clientBuild != "" && clientBuild != "dev" && boot.build != clientBuild {
		versionSkew = true
		rt.reportError(rootCtx, errcode.New(
			errcode.HydrateVersionSkew,
			"SSR build "+boot.build+" differs from Wasm build "+clientBuild,
			nil,
		))
	}

	if hasBoot && !versionSkew {
		rt.css.seedHashes(boot.css)
		for k, raw := range boot.resources {
			rxinternal.SetBootData(rt.rxRT, k, raw)
		}
	}

	if a.bindI18n != nil {
		bootLocale := ""
		if hasBoot {
			bootLocale = boot.locale
		}
		rootCtx = a.bindI18n(rootCtx, bootLocale)
	}
	if a.bindFlags != nil {
		var bootFlags map[string]bool
		if hasBoot {
			bootFlags = boot.flags
		}
		rootCtx = a.bindFlags(rootCtx, bootFlags)
	}
	rootCtx = withDOMPersistBag(rootCtx, rt)
	if a.setupFn != nil {
		if next := a.setupFn(rootCtx); next != nil {
			rootCtx = next
		}
	}
	if a.onClientStart != nil {
		a.onClientStart(rootCtx, clientBuild)
	}

	rt.css.init(a.globalCSS)
	if !versionSkew {
		applyExistingStreamScripts(rt)
	}
	rt.events.install()

	initialURL := currentWindowURL(rt.js.win, a.mux != nil && a.mux.HashMode())

	var (
		pageMu    sync.Mutex
		pageOwner *rx.Owner
	)

	swapPage := func(node h.Node, res *router.MatchResult, hydrate bool) {
		var po *rx.Owner
		if res != nil {
			po = res.PageOwner()
		}
		if po == nil {
			po = rootOwner.NewChild()
		}

		pageMu.Lock()
		prev := pageOwner
		pageOwner = po
		pageMu.Unlock()
		if prev != nil && prev != po {
			prev.Dispose()
		}

		pageCtx := rx.WithOwner(rootCtx, po)
		if res != nil && res.Context != nil {
			pageCtx = router.WithContext(pageCtx, res.Context)
		}

		rxinternal.BeginMount(rt.rxRT)
		defer rxinternal.EndMount(rt.rxRT)

		if hydrate {
			if err := hydrateRoot(pageCtx, rt, mountEl, node); err != nil {
				rt.reportError(pageCtx, err)
				// Clean scoped fallback to CSR mount.
				po.Dispose()
				pageMu.Lock()
				po = rootOwner.NewChild()
				pageOwner = po
				pageMu.Unlock()
				pageCtx = rx.WithOwner(rootCtx, po)
				if res != nil && res.Context != nil {
					pageCtx = router.WithContext(pageCtx, res.Context)
				}
				rt.head.reset()
				mountEl.Set("textContent", "")
				mountEl.Call("removeAttribute", "data-fw-root")
				// Render again under the new owner: nodes built under the
				// disposed owner would leave render-time effects dead.
				if res != nil {
					if fresh, rerr := res.Render(pageCtx); rerr == nil {
						node = fresh
					} else {
						rt.reportError(pageCtx, rerr)
					}
				}
				_, _ = mountRootNode(pageCtx, rt, mountEl, node)
			}
			return
		}

		rt.head.reset()
		mountEl.Set("textContent", "")
		_, _ = mountRootNode(pageCtx, rt, mountEl, node)
	}

	rootOwner.OnCleanup(func() {
		pageMu.Lock()
		po := pageOwner
		pageOwner = nil
		pageMu.Unlock()
		if po != nil {
			po.Dispose()
		}
	})

	onCommit := func(res *router.MatchResult, node h.Node) {
		swapPage(node, res, false)
		if a.mux != nil && a.mux.A11yFocus() {
			moveFocusOnRoute(rt)
		}
	}

	var rc *router.Context
	if a.mux != nil {
		rc = a.mux.Bind(rootCtx, initialURL, onCommit)
		if hasBoot && !versionSkew && len(boot.routeLoaders) > 0 {
			if a.bootCodec != nil {
				rc.SetCodec(a.bootCodec)
			} else if devhook.Enabled {
				a.bootCodecMsg.Do(func() {
					emitIslandDevWarn(js.Global(), errcode.AppInvalidConfig,
						"loader data present but WithBootCodec unset; loaders re-run on hydration")
				})
			}
			rc.SetBootData(boot.routeLoaders)
		}
		rootCtx = router.WithContext(rootCtx, rc)
	}

	var initialNode h.Node = h.None()
	var matchRes *router.MatchResult
	if a.mux != nil {
		res, err := a.mux.Resolve(rootCtx, initialURL)
		if err != nil {
			return err
		}
		matchRes = res
		if res.Redirect != nil && res.Redirect.External {
			rt.js.win.Get("location").Call("replace", res.Redirect.Target)
			return nil
		}
		// Before the render, so that page code reads the target's address.
		rc.ReplaceRedirect(res)
		po := rootOwner.NewChild()
		pageCtx := rx.WithOwner(rootCtx, po)
		var renderErr error
		initialNode, renderErr = res.Render(pageCtx)
		if renderErr != nil {
			rt.reportError(pageCtx, renderErr)
		}
		res.SetPageOwner(po)
		rc.CommitMatch(res)
	}

	hasSSRRoot := !versionSkew && mountEl.Call("hasAttribute", "data-fw-root").Bool()
	var mountStartMs float64
	if devhook.Enabled {
		mountStartMs = devhook.NowMs()
	}
	swapPage(initialNode, matchRes, hasSSRRoot)
	if devhook.Enabled {
		label := "app.Mount"
		if hasSSRRoot {
			label = "app.Hydrate"
		}
		devhook.TraceSpan("DOM", label, "secondary", mountStartMs, selector)
	}

	startStreamObserver(rootCtx, rt)
	restoreHotSwapSignals(rt)

	if ctx.Err() != nil || rootOwner.Disposed() {
		return nil
	}
	// Expose dev hot-swap handle strictly after DOM hydration/mount, event
	// handler attachment, and first effect flush complete — matching the exact
	// readiness boundary of window.__FW_WASM_READY__.
	installHotSwap(rt, rootOwner, mountEl)
	acquireWasmReady(rt, rootOwner)

	if a.onMount != nil {
		a.onMount(rootCtx)
	}
	if devhook.Enabled {
		checkDuplicateIDs(js.Global().Get("document"))
		scheduleUnmountedIslandCheck(rt, rootOwner, mountEl)
	}

	select {
	case <-rt.shutdownCh:
		return nil
	case <-ctx.Done():
		return nil
	}
}

func scheduleUnmountedIslandCheck(rt *wasmRuntime, rootOwner *rx.Owner, mountEl js.Value) {
	if rt == nil || rt.js == nil || jsNil(mountEl) || jsNil(rt.js.win) {
		return
	}
	if !hasUnmountedIslandEl(mountEl) {
		return
	}
	setTimeout := rt.js.win.Get("setTimeout")
	if setTimeout.Type() != js.TypeFunction {
		return
	}
	var (
		done      atomic.Bool
		timerID   js.Value
		cb        js.Func
		releaseMu sync.Mutex
		released  bool
	)
	release := func() {
		releaseMu.Lock()
		defer releaseMu.Unlock()
		if released {
			return
		}
		released = true
		cb.Release()
	}
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		defer release()
		if done.Swap(true) || (rootOwner != nil && rootOwner.Disposed()) {
			return nil
		}
		reportUnmountedIslands(rt.js.global, rootOwner, mountEl)
		return nil
	})
	timerID = rt.js.win.Call("setTimeout", cb, 0)
	if rootOwner != nil {
		rootOwner.OnCleanup(func() {
			if !done.Swap(true) {
				if clearFn := rt.js.win.Get("clearTimeout"); clearFn.Type() == js.TypeFunction && !jsNil(timerID) {
					rt.js.win.Call("clearTimeout", timerID)
				}
				release()
			}
		})
	}
}

func hasUnmountedIslandEl(root js.Value) bool {
	if jsNil(root) {
		return false
	}
	qsa := root.Get("querySelectorAll")
	if qsa.Type() != js.TypeFunction {
		return false
	}
	list := root.Call("querySelectorAll", "["+IslandAttrName+"]")
	if jsNil(list) {
		return false
	}
	n := islandJSInt(list.Get("length"))
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if !jsNil(el) && !el.Get("__fwIslandMounted").Truthy() {
			return true
		}
	}
	return false
}

func reportUnmountedIslands(g js.Value, owner *rx.Owner, root js.Value) {
	if jsNil(root) {
		return
	}
	list := root.Call("querySelectorAll", "["+IslandAttrName+"]")
	if jsNil(list) {
		return
	}
	n := islandJSInt(list.Get("length"))
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if jsNil(el) || el.Get("__fwIslandMounted").Truthy() {
			continue
		}
		name := islandJSString(el.Call("getAttribute", IslandAttrName))
		emitIslandDiagnostic(g, owner, errcode.AppInvalidConfig,
			`island "`+name+`" did not mount after app.Mount: app.Mount blocks until shutdown, so call app.MountIslands before app.Mount or inside app.WithOnMount`,
			nil,
		)
	}
}

func moveFocusOnRoute(rt *wasmRuntime) {
	doc := rt.js.doc
	if jsNil(doc) {
		return
	}
	el := doc.Call("querySelector", "main, [role='main'], h1")
	if !jsNil(el) {
		if !el.Call("hasAttribute", "tabindex").Bool() {
			el.Call("setAttribute", "tabindex", "-1")
		}
		el.Call("focus")
	}
	if title := jsString(doc.Get("title")); title != "" {
		if live := doc.Call("querySelector", `[data-fw-a11y-live="polite"]`); !jsNil(live) {
			live.Set("textContent", title)
		}
	}
}

func currentWindowURL(win js.Value, hashMode bool) string {
	if jsNil(win) {
		return "/"
	}
	loc := win.Get("location")
	if jsNil(loc) {
		return "/"
	}
	if hashMode {
		hash := strings.TrimPrefix(loc.Get("hash").String(), "#")
		if hash == "" {
			return "/"
		}
		return hash
	}
	path := normalizeIndexPath(loc.Get("pathname").String())
	u := path + loc.Get("search").String() + loc.Get("hash").String()
	if u == "" {
		return "/"
	}
	return u
}

func effectiveClientBuildHash(rt *wasmRuntime, explicit string) string {
	if rt != nil && rt.js != nil {
		// When loaded via fw build's hashed Wasm artifact (app.<hash>[.simd].wasm),
		// prefer the loaded artifact's hash to match the server's manifest-first
		// precedence (assets.buildHash overrides App.WithBuildHash). Real version
		// skew between a stale cached Wasm binary and newer SSR HTML is still
		// detected because wasmURL reflects the binary actually instantiated.
		if h := readLoaderWasmHash(rt.js.win); h != "" && h != "dev" {
			return h
		}
		if h := readLoaderWasmHash(rt.js.global); h != "" && h != "dev" {
			return h
		}
	}
	if explicit != "" && explicit != "dev" {
		return explicit
	}
	if rt == nil || rt.js == nil {
		return ""
	}
	if h := readLoaderBuildHash(rt.js.win); h != "" && h != "dev" {
		return h
	}
	if h := readLoaderBuildHash(rt.js.global); h != "" && h != "dev" {
		return h
	}
	if !jsNil(rt.js.doc) {
		if el := rt.js.query("script[data-fw-build]"); !jsNil(el) {
			if v := strings.TrimSpace(jsString(el.Call("getAttribute", "data-fw-build"))); v != "" && v != "dev" {
				return v
			}
		}
		if links := rt.js.doc.Call("querySelectorAll", `link[rel="preload"][as="fetch"][href*="app."]`); !jsNil(links) {
			n := jsInt(links.Get("length"))
			for i := 0; i < n; i++ {
				href := jsString(links.Index(i).Call("getAttribute", "href"))
				if h := extractWasmBuildHash(href); h != "" && h != "dev" {
					return h
				}
			}
		}
	}
	return ""
}

func readLoaderWasmHash(scope js.Value) string {
	if jsNil(scope) {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if jsNil(loader) || loader.Type() != js.TypeObject {
		return ""
	}
	u := loader.Get("wasmURL")
	if u.Type() != js.TypeString {
		return ""
	}
	return extractWasmBuildHash(strings.TrimSpace(u.String()))
}

func readLoaderBuildHash(scope js.Value) string {
	if jsNil(scope) {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if jsNil(loader) || loader.Type() != js.TypeObject {
		return ""
	}
	bh := loader.Get("buildHash")
	if bh.Type() != js.TypeString {
		return ""
	}
	return strings.TrimSpace(bh.String())
}

func extractWasmBuildHash(href string) string {
	if href == "" {
		return ""
	}
	if q := strings.IndexByte(href, '?'); q >= 0 {
		href = href[:q]
	}
	if f := strings.IndexByte(href, '#'); f >= 0 {
		href = href[:f]
	}
	if slash := strings.LastIndexByte(href, '/'); slash >= 0 {
		href = href[slash+1:]
	}
	const prefix = "app."
	const suffix = ".wasm"
	if len(href) <= len(prefix)+len(suffix) {
		return ""
	}
	if !strings.HasPrefix(href, prefix) || !strings.HasSuffix(href, suffix) {
		return ""
	}
	hash := href[len(prefix) : len(href)-len(suffix)]
	hash = strings.TrimSuffix(hash, ".simd")
	if hash == "" {
		return ""
	}
	return hash
}
