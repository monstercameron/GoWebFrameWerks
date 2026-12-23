//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixIssue259PersistentLayoutWasmAndScroll(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)

	// Extend fakeBrowserEnv's simple querySelector to resolve the polite live
	// region selector used by moveFocusOnRoute.
	origQS := env.doc.Get("querySelector").Call("bind", env.doc)
	env.doc.Set("querySelector", env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeString {
			switch args[0].String() {
			case `[data-fw-a11y-live="polite"]`:
				return origQS.Invoke("#live")
			case "main, [role='main'], h1":
				return origQS.Invoke("main")
			}
		}
		return origQS.Invoke(args[0])
	}))

	// Install scroll tracking on window without eval.
	win := js.Global().Get("window")
	win.Set("scrollX", 0)
	win.Set("scrollY", 0)
	scrollToFn := env.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			win.Set("scrollX", args[0])
			win.Set("scrollY", args[1])
		}
		return nil
	})
	win.Set("scrollTo", scrollToFn)

	var (
		shellBuilds int
		rcCh        = make(chan *router.Context, 4)
		mountedCh   = make(chan struct{})
	)
	shell := func(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
		shellBuilds++
		select {
		case rcCh <- rc:
		default:
		}
		return h.Div(
			h.ID("shell"),
			head.TitleTemplate("%s | WasmApp"),
			h.Div(h.Attr("data-fw-a11y-live", "polite"), h.ID("live")),
			outlet,
		)
	}

	mux := router.New(router.WithHashMode(), router.WithA11yFocus())
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(head.Title("Page A"), h.H1(h.T("A")))
		})
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(head.Title("Page B"), h.H1(h.T("B")))
		})
		r.Handle("/p/{slug}", func(_ context.Context, rc *router.Context) h.Node {
			return h.Main(head.Title("Param"), h.H1(h.ID("slug"), h.Text(func(tr *rx.Track) string { return rc.PathValue(tr, "slug") })))
		})
	})
	mux.Handle("/bare", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(head.Title("Bare"), h.H1(h.T("Bare")))
	})

	// Use in-memory history fallback so Back() runs synchronously and restores saved scrollY.
	win.Set("history", js.Undefined())
	win.Get("location").Set("hash", "#/a")
	a := New(mux, WithOnMount(func(context.Context) { close(mountedCh) }))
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
	rc := <-rcCh

	shellBefore := env.doc.Call("querySelector", "#shell")
	if shellBefore.IsNull() || shellBefore.IsUndefined() {
		t.Fatal("missing #shell element after mount")
	}

	// Scroll down on /a, navigate to /b.
	win.Set("scrollY", 420)
	rc.Navigate("/b")
	deadline := time.Now().Add(5 * time.Second)
	for rc.Path(rx.Untracked()) != "/b" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // fw:realtime polls async wasm navigation under deadline
	}
	rx.Flush(ctx)

	if shellBuilds != 1 {
		t.Fatalf("shellBuilds after /b = %d, want 1", shellBuilds)
	}
	shellAfter := env.doc.Call("querySelector", "#shell")
	if !shellBefore.Equal(shellAfter) {
		t.Fatalf("shell DOM node identity changed on sibling navigation")
	}
	if got := env.doc.Get("title").String(); got != "Page B | WasmApp" {
		t.Fatalf("document.title = %q, want %q", got, "Page B | WasmApp")
	}
	if got := env.doc.Call("querySelector", "#live").Get("textContent").String(); got != "Page B | WasmApp" {
		t.Fatalf("live region = %q, want %q", got, "Page B | WasmApp")
	}
	if got := win.Get("scrollY").Float(); got != 0 {
		t.Fatalf("scrollY after forward nav to /b = %v, want 0", got)
	}

	// Navigating back keeps the shell mounted, restores Page A's title, and restores saved scrollY.
	rc.Back()
	deadline = time.Now().Add(5 * time.Second)
	for rc.Path(rx.Untracked()) != "/a" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // fw:realtime polls async wasm navigation under deadline
	}
	rx.Flush(ctx)
	if shellBuilds != 1 {
		t.Fatalf("shellBuilds after Back = %d, want 1", shellBuilds)
	}
	if got := env.doc.Get("title").String(); got != "Page A | WasmApp" {
		t.Fatalf("document.title after Back = %q, want %q", got, "Page A | WasmApp")
	}
	if got := win.Get("scrollY").Float(); got != 420 {
		t.Fatalf("scrollY after Back = %v, want 420", got)
	}

	// Leaving layout to /bare clears shell and titleTemplate.
	rc.Navigate("/bare")
	deadline = time.Now().Add(5 * time.Second)
	for rc.Path(rx.Untracked()) != "/bare" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond) // fw:realtime polls async wasm navigation under deadline
	}
	rx.Flush(ctx)
	if got := env.doc.Get("title").String(); got != "Bare" {
		t.Fatalf("document.title on /bare = %q, want %q", got, "Bare")
	}
}
