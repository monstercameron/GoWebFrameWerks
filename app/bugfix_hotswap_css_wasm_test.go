//go:build js && wasm && !production

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// bugfixHotswapCSSMount mounts the app at #app and returns the cancel func and
// the MountContext result channel once the first mount has completed.
func bugfixHotswapCSSMount(t *testing.T, a *App) (context.CancelFunc, chan error) {
	t.Helper()
	mounted := make(chan struct{})
	a.onMount = func(context.Context) { close(mounted) }
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- a.MountContext(ctx, "#app") }()
	<-mounted
	return cancel, errCh
}

// bugfixHotswapCSSNewApp builds the app whose root uses a typed CSS class and
// a head title and meta description, as a fresh Wasm instance would.
func bugfixHotswapCSSNewApp(sheet css.Sheet) *App {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			head.Title("Hot swap"),
			head.Meta("description", "hot"),
			sheet,
			h.ID("out"),
			h.T("styled"),
		)
	})
	return New(mux, WithGlobalCSS(bugfixHotswapCSSGlobals()...))
}

// bugfixHotswapCSSGlobals is the global stylesheet the app declares; the
// server render and the restored sheet must both carry it.
func bugfixHotswapCSSGlobals() []css.GlobalRule {
	return []css.GlobalRule{css.RootVars(css.VarDecl{Name: "--fw-bugfix-hotswap", Value: "1px"})}
}

func TestBugfixHotswapRestoresServerRenderedCSSAndHead(t *testing.T) {
	env := installFakeBrowserDOM(t)
	sheet := css.Style(css.Color("red"))
	cls := sheet.ClassName()

	// Server render: prelude plus the rule, boot payload listing its hash,
	// and a root marked as server rendered.
	var styleText strings.Builder
	styleText.WriteString(css.LayerPrelude + css.RenderGlobalCSS(bugfixHotswapCSSGlobals()))
	var hashes []string
	for _, e := range sheet.StyleEntries() {
		styleText.WriteString("@layer " + e.Layer + "{" + e.CSS + "}")
		hashes = append(hashes, `"`+e.Hash+`"`)
	}
	styleEl := env.newNode(1, "style", "").setAttr("data-fw-css", "")
	styleEl.jsVal.Set("textContent", styleText.String())
	env.head.appendChild(styleEl)

	bootScript := env.newNode(1, "script", "").setAttr("id", "__fw_boot")
	bootScript.appendChild(env.newNode(3, "", `{"v":1,"css":[`+strings.Join(hashes, ",")+`]}`))
	env.body.appendChild(bootScript)

	root := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "app")
	root.appendChild(env.newNode(1, "div", "").setAttr("id", "out").setAttr("class", cls))
	env.body.appendChild(root)

	// Instance one hydrates the server render, then hot-swap tears it down.
	cancel1, err1 := bugfixHotswapCSSMount(t, bugfixHotswapCSSNewApp(sheet))
	defer cancel1()
	env.win.Get("__FW_HOTSWAP__").Call("teardown")
	cancel1()
	if err := <-err1; err != nil {
		t.Fatalf("first instance MountContext = %v, want nil", err)
	}

	// Instance two runs in the same document, as the dev client hot-swap does.
	cancel2, err2 := bugfixHotswapCSSMount(t, bugfixHotswapCSSNewApp(sheet))
	defer cancel2()

	got := styleEl.jsVal.Get("textContent").String()
	if !strings.Contains(got, css.LayerPrelude) {
		t.Errorf("style text lacks the layer prelude after hot swap: %q", got)
	}
	if !strings.Contains(got, css.RenderGlobalCSS(bugfixHotswapCSSGlobals())) {
		t.Errorf("style text lacks the global rules after hot swap: %q", got)
	}
	for _, e := range sheet.StyleEntries() {
		if !strings.Contains(got, e.CSS) {
			t.Errorf("style text lacks rule %q after hot swap: %q", e.CSS, got)
		}
	}
	if title := env.doc.Get("title").String(); title != "Hot swap" {
		t.Errorf("document.title = %q, want %q", title, "Hot swap")
	}
	if meta := env.findFirst(func(n *fakeDOMNode) bool {
		return n.nodeType == 1 && n.tag == "meta" && n.attrs["name"] == "description" && n.attrs["content"] == "hot"
	}); meta == nil {
		t.Errorf("description meta missing after hot swap")
	}
	out := env.findFirst(func(n *fakeDOMNode) bool { return n.nodeType == 1 && n.attrs["id"] == "out" })
	if out == nil {
		t.Fatalf("rendered #out missing after hot swap")
	}
	// The client mount assigns className as a property, not an attribute.
	if got := out.jsVal.Get("className").String(); !strings.Contains(got, cls) {
		t.Errorf("#out className = %q, want it to contain %q", got, cls)
	}
	cancel2()
	if err := <-err2; err != nil {
		t.Fatalf("second instance MountContext = %v, want nil", err)
	}
}
