//go:build js && wasm

package app

import (
	"context"
	"errors"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func waitForPathWasm(t *testing.T, rc *router.Context, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for rc.Path(rx.Untracked()) != want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // fw:realtime polls async wasm navigation under deadline
	}
	if got := rc.Path(rx.Untracked()); got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func mountWasmTestApp(t *testing.T, mux *router.Mux, initialHash string) (*fakeBrowserEnv, *router.Context) {
	t.Helper()
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)

	win := js.Global().Get("window")
	win.Set("scrollX", 0)
	win.Set("scrollY", 0)
	win.Set("scrollTo", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			win.Set("scrollX", args[0])
			win.Set("scrollY", args[1])
		}
		return nil
	}))
	win.Set("history", js.Undefined())
	win.Get("location").Set("hash", initialHash)

	var rc *router.Context
	mountedCh := make(chan struct{})
	a := New(mux, WithOnMount(func(ctx context.Context) {
		rc = router.From(ctx)
		close(mountedCh)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		_ = a.MountContext(ctx, "#app")
	}()
	t.Cleanup(func() {
		cancel()
		<-doneCh
	})
	select {
	case <-mountedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("app did not mount")
	}
	if rc == nil {
		t.Fatal("router.From(ctx) returned nil in WithOnMount")
	}
	return env, rc
}

func fakeFindByAttr(root *fakeDOMNode, key, val string) []*fakeDOMNode {
	var out []*fakeDOMNode
	var walk func(n *fakeDOMNode)
	walk = func(n *fakeDOMNode) {
		if n == nil {
			return
		}
		if n.nodeType == 1 && n.attrs[key] == val {
			out = append(out, n)
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return out
}

func fakeTextContent(n *fakeDOMNode) string {
	if n == nil {
		return ""
	}
	if n.nodeType == 3 {
		return n.text
	}
	var s string
	for _, c := range n.children {
		s += fakeTextContent(c)
	}
	return s
}

// Blocking 1: Hydration binds page content to the layout's DOM when layout has
// scoped nodes before, inside (nested outlet), and after the outlet.
func TestBugfixIssue259HydrateOutletCursorPreservedWasm(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)

	// Exact SSR DOM matching:
	// <div id="shell">
	//   <!--$0--><span>PRE_ON</span><!--/0-->
	//   <!--$o-->
	//     <section id="inner">
	//       <!--$1--><span>IN_PRE_ON</span><!--/1-->
	//       <!--$o-->
	//         <!--$2--><p id="page-cond">PAGE_ON</p><!--/2-->
	//         <!--$3--><!--$3:K:k1--><li>ROW1</li><!--/3:K--><!--/3-->
	//       <!--/$o-->
	//       <!--$4--><span>IN_POST_ON</span><!--/4-->
	//     </section>
	//   <!--/$o-->
	//   <!--$5--><span>POST_ON</span><!--/5-->
	// </div>
	shellEl := env.newNode(1, "div", "").setAttr("id", "shell")
	appendCond := func(parent *fakeDOMNode, scope, tag, id, text string) {
		parent.appendChild(env.newNode(8, "", "$"+scope))
		el := env.newNode(1, tag, "")
		if id != "" {
			el.setAttr("id", id)
		}
		el.appendChild(env.newNode(3, "", text))
		parent.appendChild(el)
		parent.appendChild(env.newNode(8, "", "/"+scope))
	}
	appendCond(shellEl, "0", "span", "pre", "PRE_ON")
	shellEl.appendChild(env.newNode(8, "", "$o"))
	innerEl := env.newNode(1, "section", "").setAttr("id", "inner")
	appendCond(innerEl, "1", "span", "in-pre", "IN_PRE_ON")
	innerEl.appendChild(env.newNode(8, "", "$o"))
	appendCond(innerEl, "2", "p", "page-cond", "PAGE_ON")
	innerEl.appendChild(env.newNode(8, "", "$3"))
	innerEl.appendChild(env.newNode(8, "", "$3:K:k1"))
	rowEl := env.newNode(1, "li", "")
	rowEl.appendChild(env.newNode(3, "", "ROW1"))
	innerEl.appendChild(rowEl)
	innerEl.appendChild(env.newNode(8, "", "/3:K"))
	innerEl.appendChild(env.newNode(8, "", "/3"))
	innerEl.appendChild(env.newNode(8, "", "/$o"))
	appendCond(innerEl, "4", "span", "in-post", "IN_POST_ON")
	shellEl.appendChild(innerEl)
	shellEl.appendChild(env.newNode(8, "", "/$o"))
	appendCond(shellEl, "5", "span", "post", "POST_ON")
	rootEl.appendChild(shellEl)

	preSig := rx.New(true)
	inPreSig := rx.New(true)
	pageSig := rx.New(true)
	inPostSig := rx.New(true)
	postSig := rx.New(true)
	rowsList := rx.NewKeyedList([]string{"k1"}, func(s string) string { return s })

	pageNode := h.Fragment(
		h.If(pageSig.Get, func(_ context.Context) h.Node {
			return h.P(h.ID("page-cond"), h.T("PAGE_ON"))
		}),
		h.For(rowsList, func(_ context.Context, _ rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(h.T("ROW1"))
		}),
	)
	innerOutlet := &view.SwitchNode{
		Outlet: true,
		Eval: func(_ view.TrackToken) (int, func(context.Context) view.Node) {
			return 1, func(context.Context) view.Node { return pageNode }
		},
	}
	innerNode := h.Section(
		h.ID("inner"),
		h.If(inPreSig.Get, func(_ context.Context) h.Node { return h.Span(h.ID("in-pre"), h.T("IN_PRE_ON")) }),
		innerOutlet,
		h.If(inPostSig.Get, func(_ context.Context) h.Node { return h.Span(h.ID("in-post"), h.T("IN_POST_ON")) }),
	)
	outerOutlet := &view.SwitchNode{
		Outlet: true,
		Eval: func(_ view.TrackToken) (int, func(context.Context) view.Node) {
			return 1, func(context.Context) view.Node { return innerNode }
		},
	}
	tree := h.Div(
		h.ID("shell"),
		h.If(preSig.Get, func(_ context.Context) h.Node { return h.Span(h.ID("pre"), h.T("PRE_ON")) }),
		outerOutlet,
		h.If(postSig.Get, func(_ context.Context) h.Node { return h.Span(h.ID("post"), h.T("POST_ON")) }),
	)

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	rt := newWasmRuntime(New(nil), owner)
	if err := hydrateRoot(ctx, rt, rootEl.jsVal, tree); err != nil {
		t.Fatalf("hydrateRoot failed: %v", err)
	}

	// Toggle page's h.If off: ONLY #page-cond must disappear; ALL layout pre/post nodes must remain intact!
	pageSig.Set(false)
	rx.Flush(ctx)
	if got := len(fakeFindByAttr(shellEl, "id", "page-cond")); got != 0 {
		t.Fatalf("after pageSig=false: #page-cond count=%d, want 0", got)
	}
	for _, id := range []string{"pre", "in-pre", "in-post", "post"} {
		if got := len(fakeFindByAttr(shellEl, "id", id)); got != 1 {
			t.Fatalf("after pageSig=false: layout node #%s count=%d, want 1", id, got)
		}
	}

	// Toggle postSig off: ONLY #post must disappear!
	postSig.Set(false)
	rx.Flush(ctx)
	if got := len(fakeFindByAttr(shellEl, "id", "post")); got != 0 {
		t.Fatalf("after postSig=false: #post count=%d, want 0", got)
	}
	for _, id := range []string{"pre", "in-pre", "in-post"} {
		if got := len(fakeFindByAttr(shellEl, "id", id)); got != 1 {
			t.Fatalf("after postSig=false: layout node #%s count=%d, want 1", id, got)
		}
	}
}

// Blocking 2: Page panic, loader error, and TriggerNotFound inside a shared
// layout render the fallback view and commit history so Back works.
func TestBugfixIssue259ErrorPanicLoaderAndNotFoundWasm(t *testing.T) {
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(h.ID("shell"), outlet)
	}
	mux := router.New(router.WithHashMode())
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.Main(h.ID("err-view"), h.T("ERR:"+err.Error()))
	})
	mux.NotFound(func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("nf-view"), h.T("NOT_FOUND"))
	})
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-a"), h.T("A"))
		})
		r.Handle("/panic", func(_ context.Context, _ *router.Context) h.Node {
			panic(errors.New("boom"))
		})
		r.Handle("/loader-err", router.Loaded(
			func(_ context.Context, _ *router.Context) (string, error) {
				return "", errors.New("load-fail")
			},
			func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
				return h.Main(h.ID("never"), h.T("NEVER"))
			},
		))
		r.Handle("/trigger-nf", func(ctx context.Context, _ *router.Context) h.Node {
			router.TriggerNotFound(ctx)
			return h.Main(h.ID("never-nf"), h.T("NEVER_NF"))
		})
	})

	env, rc := mountWasmTestApp(t, mux, "#/a")
	root := fakeFindByAttr(env.body, "id", "app")[0]

	rc.Navigate("/panic")
	waitForPathWasm(t, rc, "/panic")
	if got := fakeFindByAttr(root, "id", "err-view"); len(got) != 1 || fakeTextContent(got[0]) != "ERR:boom" {
		t.Fatalf("after /panic: err-view=%d", len(got))
	}
	rc.Back()
	waitForPathWasm(t, rc, "/a")
	if len(fakeFindByAttr(root, "id", "page-a")) != 1 {
		t.Fatalf("after Back from /panic: #page-a missing")
	}

	rc.Navigate("/loader-err")
	waitForPathWasm(t, rc, "/loader-err")
	if got := fakeFindByAttr(root, "id", "err-view"); len(got) != 1 || fakeTextContent(got[0]) != "ERR:load-fail" {
		t.Fatalf("after /loader-err: err-view=%d", len(got))
	}
	rc.Back()
	waitForPathWasm(t, rc, "/a")

	rc.Navigate("/trigger-nf")
	waitForPathWasm(t, rc, "/trigger-nf")
	if got := fakeFindByAttr(root, "id", "nf-view"); len(got) != 1 || fakeTextContent(got[0]) != "NOT_FOUND" {
		t.Fatalf("after /trigger-nf: nf-view=%d", len(got))
	}
	rc.Back()
	waitForPathWasm(t, rc, "/a")
}

// Blocking 3: Modal routes over pages inside a shared layout (including after
// sibling navigation and across 3+ open/dismiss cycles with a modal layout).
func TestBugfixIssue259ModalRouteWithLayoutsWasm(t *testing.T) {
	var (
		liveShell       int
		liveModalLayout int
	)
	shell := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		liveShell++
		rx.OnCleanup(ctx, func() { liveShell-- })
		return h.Div(h.ID("shell"), outlet)
	}
	modalLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		liveModalLayout++
		rx.OnCleanup(ctx, func() { liveModalLayout-- })
		return h.Section(h.ID("modal-layout"), outlet)
	}
	mux := router.New(router.WithHashMode())
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-a"), h.T("A"))
		})
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-b"), h.T("B"))
		})
		r.Handle("/c", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-c"), h.T("C"))
		})
	})
	mux.Layout(modalLayout, func(r *router.Mux) {
		r.Handle("/modal", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.ID("modal-body"), h.T("MODAL"))
		}, router.AsModalFrom("/a", "/b"))
	})

	env, rc := mountWasmTestApp(t, mux, "#/a")
	root := fakeFindByAttr(env.body, "id", "app")[0]

	rc.Navigate("/b")
	waitForPathWasm(t, rc, "/b")
	for i := 0; i < 3; i++ {
		rc.Navigate("/modal")
		waitForPathWasm(t, rc, "/modal")
		if len(fakeFindByAttr(root, "role", "dialog")) != 1 {
			t.Fatalf("cycle %d: dialog overlay missing", i)
		}
		if len(fakeFindByAttr(root, "id", "shell")) != 1 || len(fakeFindByAttr(root, "id", "page-b")) != 1 {
			t.Fatalf("cycle %d: background lost #shell or #page-b", i)
		}
		if liveShell != 1 || liveModalLayout != 1 {
			t.Fatalf("cycle %d open: liveShell=%d liveModalLayout=%d, want 1,1", i, liveShell, liveModalLayout)
		}
		rc.DismissModal()
		waitForPathWasm(t, rc, "/b")
		if len(fakeFindByAttr(root, "role", "dialog")) != 0 {
			t.Fatalf("cycle %d dismiss: dialog overlay remained", i)
		}
		if len(fakeFindByAttr(root, "id", "shell")) != 1 || len(fakeFindByAttr(root, "id", "page-b")) != 1 {
			t.Fatalf("cycle %d dismiss: #shell or #page-b missing", i)
		}
		if liveShell != 1 || liveModalLayout != 0 {
			t.Fatalf("cycle %d dismiss: liveShell=%d liveModalLayout=%d, want 1,0", i, liveShell, liveModalLayout)
		}
	}

	rc.Navigate("/modal")
	waitForPathWasm(t, rc, "/modal")
	rc.Navigate("/c")
	waitForPathWasm(t, rc, "/c")
	if len(fakeFindByAttr(root, "role", "dialog")) != 0 {
		t.Fatalf("after /modal -> /c: dialog overlay remained")
	}
	if len(fakeFindByAttr(root, "id", "shell")) != 1 || len(fakeFindByAttr(root, "id", "page-c")) != 1 {
		t.Fatalf("after /modal -> /c: #shell or #page-c missing")
	}
	if liveShell != 1 || liveModalLayout != 0 {
		t.Fatalf("after /modal -> /c: liveShell=%d liveModalLayout=%d, want 1,0", liveShell, liveModalLayout)
	}
}

// Blocking 4 & 5: All head directives clean up per owner AND overriding page
// tags restore the still-live layout defaults on disposal.
func TestBugfixIssue259HeadCleanupAndStackRestoreWasm(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	// bugfixIssue21NewDOM omits getAttribute, which upsertManagedLink calls.
	origCreate := d.doc.Get("createElement").Call("bind", d.doc)
	d.doc.Set("createElement", d.fn(func(args []js.Value) any {
		elJS := origCreate.Invoke(args[0])
		if el := d.byJS(elJS); el != nil {
			elJS.Set("getAttribute", d.fn(func(a []js.Value) any {
				if len(a) == 0 {
					return js.Null()
				}
				if v, ok := el.attr(a[0].String()); ok {
					return v
				}
				return js.Null()
			}))
		}
		return elJS
	}))
	hm := newHeadManager(&jsGlobals{doc: d.doc})

	layoutCtx, layoutOwner := rx.NewRootContext(context.Background())
	defer layoutOwner.Dispose()
	pageACtx, pageAOwner := rx.NewRootContext(layoutCtx)

	applyAll := func(ctx context.Context, dirs ...view.Item) {
		for _, it := range dirs {
			if hd, ok := it.(view.HeadDirective); ok {
				hm.apply(ctx, hd)
			}
		}
	}

	// Layout sets defaults.
	applyAll(layoutCtx,
		head.Title("Default"),
		head.Meta("description", "Layout desc"),
		head.Canonical("https://example.com/layout"),
	)
	if got := d.doc.Get("title").String(); got != "Default" {
		t.Fatalf("layout title = %q, want Default", got)
	}

	// Page A overrides defaults AND sets Canonical, JSONLD, Alternate, Link, MetaMedia, Preload.
	applyAll(pageACtx,
		head.Title("Page A"),
		head.Meta("description", "Desc A"),
		head.Property("og:title", "OG A"),
		head.Canonical("https://example.com/a"),
		head.JSONLD(`{"@type":"WebPage","name":"A"}`),
		head.Alternate("fr", "https://example.com/fr/a"),
		head.Link("icon", "/favicon-a.ico"),
		head.MetaMedia("theme-color", "(prefers-color-scheme: dark)", "#111111"),
		head.Preload("/a.js", "script"),
	)
	if got := d.doc.Get("title").String(); got != "Page A" {
		t.Fatalf("page A title = %q, want Page A", got)
	}

	// Dispose Page A (sibling navigation to Page B which sets none).
	pageAOwner.Dispose()

	if got := d.doc.Get("title").String(); got != "Default" {
		t.Fatalf("after Page A disposed: title = %q, want layout default %q", got, "Default")
	}

	// Only <title>, layout's description meta, and layout's canonical link must remain!
	var gotDesc, gotCanon string
	for _, el := range d.head.kids {
		if el.tag == "title" {
			continue
		}
		rel, _ := el.attr("rel")
		name, _ := el.attr("name")
		media, hasMedia := el.attr("media")
		content, _ := el.attr("content")
		href, _ := el.attr("href")
		prop, _ := el.attr("property")
		if name == "description" && !hasMedia {
			gotDesc = content
		} else if rel == "canonical" {
			gotCanon = href
		} else {
			t.Fatalf("leaked head element after Page A disposed: tag=%s rel=%q name=%q media=%q prop=%q href=%q",
				el.tag, rel, name, media, prop, href)
		}
	}
	if gotDesc != "Layout desc" {
		t.Fatalf("restored meta description = %q, want %q", gotDesc, "Layout desc")
	}
	if gotCanon != "https://example.com/layout" {
		t.Fatalf("restored canonical = %q, want %q", gotCanon, "https://example.com/layout")
	}
}

// Blocking 6: Layout ErrorBoundary recovers on healthy sibling navigation.
func TestBugfixIssue259LayoutErrorBoundaryRecoversWasm(t *testing.T) {
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("shell"),
			h.ErrorBoundary(
				func(_ error, _ func()) h.Node {
					return h.Div(h.ID("eb-fallback"), h.T("FALLBACK"))
				},
				func(_ context.Context) h.Node {
					return outlet
				},
			),
		)
	}
	mux := router.New(router.WithHashMode())
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/ok", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("ok-page"), h.T("OK"))
		})
		r.Handle("/mount-panic", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.If(func(_ *rx.Track) bool { return true }, func(_ context.Context) h.Node {
				panic("mount-boom")
			}))
		})
		r.Handle("/healthy", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("healthy-page"), h.T("HEALTHY"))
		})
	})

	env, rc := mountWasmTestApp(t, mux, "#/ok")
	root := fakeFindByAttr(env.body, "id", "app")[0]

	rc.Navigate("/mount-panic")
	waitForPathWasm(t, rc, "/mount-panic")
	if got := fakeFindByAttr(root, "id", "eb-fallback"); len(got) != 1 || fakeTextContent(got[0]) != "FALLBACK" {
		t.Fatalf("after /mount-panic: #eb-fallback missing")
	}

	rc.Navigate("/healthy")
	waitForPathWasm(t, rc, "/healthy")
	if len(fakeFindByAttr(root, "id", "eb-fallback")) != 0 {
		t.Fatalf("after /healthy: stuck on ErrorBoundary FALLBACK")
	}
	if got := fakeFindByAttr(root, "id", "healthy-page"); len(got) != 1 || fakeTextContent(got[0]) != "HEALTHY" {
		t.Fatalf("after /healthy: #healthy-page missing")
	}
}

// Blocking 7: Layout shortcut stays active across KeepAlive sibling navigation
// and stops after leaving the layout; KeepAlive page shortcut pauses when inactive.
func TestBugfixIssue259LayoutShortcutAcrossKeepAliveWasm(t *testing.T) {
	var (
		layoutCtrlK int
		pageACtrlJ  int
	)
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("shell"),
			h.Shortcut("Control+k", func(h.Event) { layoutCtrlK++ }),
			outlet,
		)
	}
	mux := router.New(router.WithHashMode())
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(
				h.ID("ka-a"),
				h.Shortcut("Control+j", func(h.Event) { pageACtrlJ++ }),
				h.T("A"),
			)
		}, router.KeepAlive())
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-b"), h.T("B"))
		})
	})
	mux.Handle("/bare", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("bare"), h.T("BARE"))
	})

	env, rc := mountWasmTestApp(t, mux, "#/a")

	fireDocKey := func(key string, ctrl bool) {
		ev := js.Global().Get("Object").New()
		ev.Set("type", "keydown")
		ev.Set("key", key)
		ev.Set("ctrlKey", ctrl)
		ev.Set("shiftKey", false)
		ev.Set("altKey", false)
		ev.Set("metaKey", false)
		ev.Set("defaultPrevented", false)
		ev.Set("preventDefault", env.trackFunc(func(this js.Value, _ []js.Value) any {
			this.Set("defaultPrevented", true)
			return nil
		}))
		ev.Set("stopPropagation", env.trackFunc(func(js.Value, []js.Value) any { return nil }))
		env.mu.Lock()
		list := append([]fakeDocListener(nil), env.listeners["keydown"]...)
		env.mu.Unlock()
		for _, l := range list {
			l.fn.Invoke(ev)
		}
	}

	fireDocKey("k", true)
	fireDocKey("j", true)
	if layoutCtrlK != 1 || pageACtrlJ != 1 {
		t.Fatalf("on /a: layoutCtrlK=%d pageACtrlJ=%d, want 1,1", layoutCtrlK, pageACtrlJ)
	}

	rc.Navigate("/b")
	waitForPathWasm(t, rc, "/b")
	fireDocKey("k", true)
	fireDocKey("j", true)
	if layoutCtrlK != 2 || pageACtrlJ != 1 {
		t.Fatalf("on /b: layoutCtrlK=%d pageACtrlJ=%d, want 2,1", layoutCtrlK, pageACtrlJ)
	}

	rc.Navigate("/bare")
	waitForPathWasm(t, rc, "/bare")
	fireDocKey("k", true)
	if layoutCtrlK != 2 {
		t.Fatalf("on /bare: layoutCtrlK=%d, want 2", layoutCtrlK)
	}
}

func wasmReviewPage(id string) router.PageFunc {
	return func(context.Context, *router.Context) h.Node {
		return h.Main(h.ID(id), h.T(id))
	}
}

func wasmReviewDump(root *fakeDOMNode) string {
	var out string
	for _, id := range []string{"home", "about", "gallery", "photo", "x", "y", "L0"} {
		if len(fakeFindByAttr(root, "id", id)) > 0 {
			if out != "" {
				out += ","
			}
			out += id
		}
	}
	return out
}

func TestBugfixIssue259KeepAliveReturnDisposesStaleLayoutWasm(t *testing.T) {
	mux := router.New(router.WithHashMode())
	mux.Handle("/home", wasmReviewPage("home"), router.KeepAlive())
	mux.Layout(func(_ context.Context, _ *router.Context, o h.Node) h.Node {
		return h.Div(h.ID("L0"), o)
	}, func(r *router.Mux) {
		r.Handle("/x", wasmReviewPage("x"))
		r.Handle("/y", wasmReviewPage("y"))
	})

	env, rc := mountWasmTestApp(t, mux, "#/home")
	root := fakeFindByAttr(env.body, "id", "app")[0]
	for _, step := range []struct {
		url  string
		want string
	}{
		{"/x", "x,L0"},
		{"/home", "home"},
		{"/y", "y,L0"},
	} {
		rc.Navigate(step.url)
		waitForPathWasm(t, rc, step.url)
		if got := wasmReviewDump(root); got != step.want {
			t.Fatalf("at %s: dom=[%s], want [%s]", step.url, got, step.want)
		}
	}
}

func TestBugfixIssue259KeepAliveModalLeakAndBackgroundWasm(t *testing.T) {
	sig := rx.New(0)
	runs := 0
	mux := router.New(router.WithHashMode())
	mux.Handle("/gallery", func(context.Context, *router.Context) h.Node {
		return h.Main(h.ID("gallery"), h.Text(func(tr *rx.Track) string {
			_ = sig.Get(tr)
			runs++
			return "g"
		}))
	}, router.KeepAlive())
	mux.Handle("/about", wasmReviewPage("about"))
	mux.Handle("/photo", wasmReviewPage("photo"), router.AsModalFrom("/gallery"))

	env, rc := mountWasmTestApp(t, mux, "#/gallery")
	root := fakeFindByAttr(env.body, "id", "app")[0]
	for i := 0; i < 3; i++ {
		rc.Navigate("/photo")
		waitForPathWasm(t, rc, "/photo")
		rc.DismissModal()
		waitForPathWasm(t, rc, "/gallery")
	}
	runs = 0
	sig.Set(1)
	if runs != 1 {
		t.Fatalf("text binding runs per signal write after 3 modal cycles: %d, want 1", runs)
	}
	for _, step := range []struct {
		url  string
		want string
	}{
		{"/about", "about"},
		{"/gallery", "gallery"},
		{"/photo", "gallery,photo"},
	} {
		rc.Navigate(step.url)
		waitForPathWasm(t, rc, step.url)
		if got := wasmReviewDump(root); got != step.want {
			t.Fatalf("at %s: dom=[%s], want [%s]", step.url, got, step.want)
		}
	}
}

func TestBugfixIssue259KeepAliveNestedLayoutPrefersInnerNodeWasm(t *testing.T) {
	var aBuilds, bBuilds, listBuilds int
	count := rx.New("v1")
	layoutA := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		aBuilds++
		return h.Div(h.ID("layout-a"), outlet)
	}
	layoutB := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		bBuilds++
		return h.Section(h.ID("layout-b"), outlet)
	}

	mux := router.New(router.WithHashMode())
	mux.Layout(layoutA, func(r *router.Mux) {
		r.Handle("/home", wasmReviewPage("home"))
		r.Layout(layoutB, func(r *router.Mux) {
			r.Handle("/s/list", func(_ context.Context, _ *router.Context) h.Node {
				listBuilds++
				return h.Main(h.ID("s-list"), h.Span(h.ID("s-list-val"), h.Text(count.Get)))
			}, router.KeepAlive())
			r.Handle("/s/item", wasmReviewPage("s-item"))
		})
	})

	env, rc := mountWasmTestApp(t, mux, "#/home")
	root := fakeFindByAttr(env.body, "id", "app")[0]

	for _, u := range []string{"/s/list", "/s/item", "/s/list"} {
		rc.Navigate(u)
		waitForPathWasm(t, rc, u)
	}

	if aBuilds != 1 || bBuilds != 1 || listBuilds != 1 {
		t.Fatalf("builds: a=%d b=%d list=%d, want 1,1,1", aBuilds, bBuilds, listBuilds)
	}
	if got := len(fakeFindByAttr(root, "id", "layout-a")); got != 1 {
		t.Fatalf("#layout-a count = %d, want 1", got)
	}
	if got := len(fakeFindByAttr(root, "id", "layout-b")); got != 1 {
		t.Fatalf("#layout-b count = %d, want 1", got)
	}
	if got := len(fakeFindByAttr(root, "id", "s-list")); got != 1 {
		t.Fatalf("#s-list count = %d, want 1", got)
	}
	if len(fakeFindByAttr(root, "id", "home")) != 0 || len(fakeFindByAttr(root, "id", "s-item")) != 0 {
		t.Fatalf("unexpected sibling DOM present")
	}
	valEls := fakeFindByAttr(root, "id", "s-list-val")
	if len(valEls) != 1 || fakeTextContent(valEls[0]) != "v1" {
		t.Fatalf("#s-list-val = %v, want v1", valEls)
	}
	count.Set("v2")
	if got := fakeTextContent(fakeFindByAttr(root, "id", "s-list-val")[0]); got != "v2" {
		t.Fatalf("after signal update #s-list-val = %q, want v2", got)
	}
}

func TestBugfixIssue259HydrateFallbackClearsStaleLayoutFieldsWasm(t *testing.T) {
	cases := []struct {
		name     string
		wantID   string
		onSecond func(ctx context.Context)
	}{
		{
			name:   "trigger-not-found",
			wantID: "nf-fallback",
			onSecond: func(ctx context.Context) {
				router.TriggerNotFound(ctx)
			},
		},
		{
			name:   "panic",
			wantID: "err-fallback",
			onSecond: func(_ context.Context) {
				panic(errors.New("second-render-boom"))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := installFakeBrowserDOM(t)
			rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "1")
			// Intentionally mismatched SSR markup so hydrateRoot fails and falls back to CSR re-render.
			rootEl.appendChild(env.newNode(1, "span", "").setAttr("id", "ssr-mismatch"))
			env.body.appendChild(rootEl)

			win := js.Global().Get("window")
			win.Set("scrollX", 0)
			win.Set("scrollY", 0)
			win.Set("scrollTo", env.trackFunc(func(js.Value, []js.Value) any { return nil }))
			win.Set("history", js.Undefined())
			win.Get("location").Set("hash", "#/page")

			sig := rx.New("initial")
			attempts := 0

			mux := router.New(router.WithHashMode())
			mux.NotFound(func(_ context.Context, _ *router.Context) h.Node {
				return h.Main(h.ID("nf-fallback"), h.Span(h.ID("fb-val"), h.Text(sig.Get)))
			})
			mux.ErrorPage(func(_ context.Context, _ *router.Context, _ error) h.Node {
				return h.Main(h.ID("err-fallback"), h.Span(h.ID("fb-val"), h.Text(sig.Get)))
			})
			mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
				return h.Div(h.ID("layout-shell"), outlet)
			}, func(r *router.Mux) {
				r.Handle("/page", func(ctx context.Context, _ *router.Context) h.Node {
					attempts++
					if attempts == 2 {
						tc.onSecond(ctx)
					}
					return h.Main(h.ID("normal-page"), h.T("normal"))
				})
			})

			mountedCh := make(chan struct{})
			a := New(mux, WithOnMount(func(context.Context) {
				close(mountedCh)
			}), WithOnError(func(context.Context, error) {}))
			ctx, cancel := context.WithCancel(context.Background())
			doneCh := make(chan struct{})
			go func() {
				defer close(doneCh)
				_ = a.MountContext(ctx, "#app")
			}()
			t.Cleanup(func() {
				cancel()
				<-doneCh
			})
			select {
			case <-mountedCh:
			case <-time.After(10 * time.Second):
				t.Fatal("app did not mount")
			}

			if attempts != 2 {
				t.Fatalf("attempts = %d, want 2", attempts)
			}
			root := fakeFindByAttr(env.body, "id", "app")[0]
			if len(fakeFindByAttr(root, "id", tc.wantID)) != 1 {
				t.Fatalf("fallback element #%s missing", tc.wantID)
			}
			if len(fakeFindByAttr(root, "id", "normal-page")) != 0 {
				t.Fatalf("stale #normal-page remained mounted")
			}
			if len(fakeFindByAttr(root, "id", "layout-shell")) != 0 {
				t.Fatalf("stale #layout-shell remained mounted")
			}
			fbVal := fakeFindByAttr(root, "id", "fb-val")
			if len(fbVal) != 1 || fakeTextContent(fbVal[0]) != "initial" {
				t.Fatalf("#fb-val initial = %v, want initial", fbVal)
			}
			sig.Set("updated")
			if got := fakeTextContent(fakeFindByAttr(root, "id", "fb-val")[0]); got != "updated" {
				t.Fatalf("after sig.Set: #fb-val = %q, want updated (fallback mounted under disposed owner?)", got)
			}
		})
	}
}

func TestBugfixIssue259HydrateFallbackSupersededDisposesLayoutsWasm(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "1")
	// Intentionally mismatched SSR markup so hydrateRoot fails and triggers the fallback render.
	rootEl.appendChild(env.newNode(1, "span", "").setAttr("id", "ssr-mismatch"))
	env.body.appendChild(rootEl)

	win := js.Global().Get("window")
	win.Set("scrollX", 0)
	win.Set("scrollY", 0)
	win.Set("scrollTo", env.trackFunc(func(js.Value, []js.Value) any { return nil }))
	win.Set("history", js.Undefined())
	win.Get("location").Set("hash", "#/page")

	var (
		pageAttempts    int
		outerBuilds     int
		innerBuilds     int
		outerDisposed   []int
		innerDisposed   []int
		liveOuter       int
		liveInner       int
		otherLayoutLive int
	)

	outerLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		outerBuilds++
		idx := outerBuilds
		liveOuter++
		rx.OnCleanup(ctx, func() {
			liveOuter--
			outerDisposed = append(outerDisposed, idx)
		})
		return h.Div(h.ID("outer-layout"), outlet)
	}
	innerLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		innerBuilds++
		idx := innerBuilds
		liveInner++
		rx.OnCleanup(ctx, func() {
			liveInner--
			innerDisposed = append(innerDisposed, idx)
		})
		return h.Section(h.ID("inner-layout"), outlet)
	}

	mux := router.New(router.WithHashMode())
	mux.Layout(outerLayout, func(r *router.Mux) {
		r.Layout(innerLayout, func(r *router.Mux) {
			r.Handle("/page", func(ctx context.Context, rc *router.Context) h.Node {
				pageAttempts++
				if pageAttempts == 2 {
					// Supersede the hydration fallback render mid-flight by navigating away.
					rc.Navigate("/other")
				}
				return h.Main(h.ID("page-content"), h.T("page"))
			})
		})
	})
	mux.Layout(func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		otherLayoutLive++
		rx.OnCleanup(ctx, func() { otherLayoutLive-- })
		return h.Div(h.ID("other-layout"), outlet)
	}, func(r *router.Mux) {
		r.Handle("/other", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("other-page"), h.T("other"))
		})
	})

	mountedCh := make(chan struct{})
	a := New(mux, WithOnMount(func(context.Context) {
		close(mountedCh)
	}), WithOnError(func(context.Context, error) {}))
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		_ = a.MountContext(ctx, "#app")
	}()
	t.Cleanup(func() {
		cancel()
		<-doneCh
	})
	select {
	case <-mountedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("app did not mount")
	}

	if pageAttempts != 2 {
		t.Fatalf("pageAttempts = %d, want 2", pageAttempts)
	}
	if outerBuilds != 2 || innerBuilds != 2 {
		t.Fatalf("layout builds: outer=%d inner=%d, want 2,2", outerBuilds, innerBuilds)
	}
	if liveOuter != 0 || liveInner != 0 {
		t.Fatalf("leaked superseded layout frames: liveOuter=%d liveInner=%d, want 0,0 (outerDisposed=%v innerDisposed=%v)",
			liveOuter, liveInner, outerDisposed, innerDisposed)
	}
	if len(outerDisposed) != 2 || len(innerDisposed) != 2 {
		t.Fatalf("disposed counts: outer=%v inner=%v, want 2 each", outerDisposed, innerDisposed)
	}
	if otherLayoutLive != 1 {
		t.Fatalf("otherLayoutLive = %d, want 1", otherLayoutLive)
	}
	root := fakeFindByAttr(env.body, "id", "app")[0]
	if len(fakeFindByAttr(root, "id", "other-page")) != 1 {
		t.Fatalf("#other-page missing after superseded hydration fallback")
	}
	if len(fakeFindByAttr(root, "id", "page-content")) != 0 || len(fakeFindByAttr(root, "id", "outer-layout")) != 0 || len(fakeFindByAttr(root, "id", "inner-layout")) != 0 {
		t.Fatalf("stale DOM from superseded /page render remained mounted")
	}
}
