//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixAppDOMSetup installs the mock DOM and returns a runtime on it.
func bugfixAppDOMSetup(t *testing.T, bridge bool) (*mockDOMHarness, *wasmRuntime) {
	t.Helper()
	m := installMockDOM(t, bridge)
	return m, bugfixAppDOMRuntime(t, m)
}

func bugfixAppDOMRuntime(t *testing.T, m *mockDOMHarness) *wasmRuntime {
	t.Helper()
	_, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	rt := newWasmRuntime(&App{}, owner)
	rt.css.init(nil)
	return rt
}

func bugfixAppDOMMount(t *testing.T, m *mockDOMHarness, rt *wasmRuntime, node view.Node) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	if _, err := mountRootNode(ctx, rt, m.rootEl.jsVal, node); err != nil {
		t.Fatalf("mountRootNode: %v", err)
	}
}

func bugfixAppDOMImg(items ...view.Item) *view.ElementNode {
	return &view.ElementNode{Tag: "img", Items: items}
}

func bugfixAppDOMAttrLog(m *mockDOMHarness, name string) []string {
	var out []string
	for _, kv := range m.setAttrLog {
		if strings.EqualFold(kv[0], name) {
			out = append(out, kv[1])
		}
	}
	return out
}

// TestBugfixAppDOMTrustedTypesThrowIsRecovered proves a Trusted Types
// rejection of template.innerHTML is recovered (the guarded Call path) and the
// pure-DOM fallback is taken instead of crashing the Wasm runtime.
func TestBugfixAppDOMTrustedTypesThrowIsRecovered(t *testing.T) {
	m := installMockDOM(t, false)
	g := js.Global()
	doc := g.Get("document")
	origCreate := doc.Get("createElement")
	// Symbol.prototype.toString throws a TypeError for a non-Symbol receiver,
	// like a Trusted Types violation thrown from the innerHTML setter.
	thrower := g.Get("Symbol").Get("prototype").Get("toString")
	doc.Set("createElement", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].String() == "template" {
			proto := g.Get("Object").New()
			desc := g.Get("Object").New()
			desc.Set("set", thrower)
			desc.Set("configurable", true)
			g.Get("Object").Call("defineProperty", proto, "innerHTML", desc)
			tpl := g.Get("Object").Call("create", proto)
			tpl.Set("content", g.Get("Object").New())
			return tpl
		}
		return origCreate.Call("call", doc, args[0])
	}))

	rt := bugfixAppDOMRuntime(t, m)
	if rt.js.canUseTemplateHTML {
		t.Fatalf("probe: canUseTemplateHTML got true, want false when innerHTML throws")
	}
	rt.js.canUseTemplateHTML = true
	node := &view.ElementNode{Tag: "div", Items: []view.Item{
		view.Attr{Name: "id", Value: "safe", Set: true},
		view.TextNode{Content: "fallback"},
	}}
	bugfixAppDOMMount(t, m, rt, node)
	if rt.js.canUseTemplateHTML {
		t.Fatalf("canUseTemplateHTML got true, want false after the throw")
	}
	if got := bugfixAppDOMAttrLog(m, "id"); len(got) != 1 || got[0] != "safe" {
		t.Fatalf("fallback setAttribute(id) got %v, want [safe]", got)
	}
}

// TestBugfixAppDOMFastPathSingleSetterCall checks the non-Trusted-Types fast
// path performs exactly one innerHTML setter call per mount.
func TestBugfixAppDOMFastPathSingleSetterCall(t *testing.T) {
	m, rt := bugfixAppDOMSetup(t, false)
	if jsNil(js.Global().Get("window").Get("trustedTypes")) == false {
		t.Fatalf("test precondition: mock window must not expose trustedTypes")
	}
	node := &view.ElementNode{Tag: "div", Items: []view.Item{view.TextNode{Content: "x"}}}
	bugfixAppDOMMount(t, m, rt, node)
	if len(m.mountedHTML) != 1 {
		t.Fatalf("innerHTML setter calls got %d, want 1", len(m.mountedHTML))
	}
}

// TestBugfixAppDOMTrustedTypesPolicyShared proves every Go creator reads and
// writes window.__FW_TT__ and the policy is created at most once.
func TestBugfixAppDOMTrustedTypesPolicyShared(t *testing.T) {
	m := installMockDOM(t, false)
	g := js.Global()
	win := g.Get("window")
	creates := 0
	var gotRules js.Value
	tt := g.Get("Object").New()
	policy := g.Get("Object").New()
	tt.Set("createPolicy", m.addFunc(func(_ js.Value, args []js.Value) any {
		creates++
		gotRules = args[1]
		return policy
	}))
	win.Set("trustedTypes", tt)
	t.Cleanup(func() {
		fwTTPolicy = js.Undefined()
		win.Set("trustedTypes", js.Undefined())
		win.Set(fwTTSlot, js.Undefined())
	})

	fwTTPolicy = js.Undefined()
	if got := fwTrustedHTMLPolicy(); !got.Equal(policy) {
		t.Fatalf("first policy got %v, want created policy", got)
	}
	if !win.Get(fwTTSlot).Equal(policy) {
		t.Fatalf("window.%s not published", fwTTSlot)
	}
	if !gotRules.Get("createHTML").Equal(g.Get("String")) {
		t.Fatalf("createHTML rule is not the built-in String identity")
	}
	// A second creator (no Go-side cache, e.g. after a runtime restart) must
	// reuse the slot instead of calling createPolicy("fw") again.
	fwTTPolicy = js.Undefined()
	if got := fwTrustedHTMLPolicy(); !got.Equal(policy) {
		t.Fatalf("second policy got %v, want shared policy", got)
	}
	if creates != 1 {
		t.Fatalf("createPolicy calls got %d, want 1", creates)
	}

	// A slot populated by a script creator (AutoBridge, Boost, loader) wins.
	other := g.Get("Object").New()
	win.Set(fwTTSlot, other)
	fwTTPolicy = js.Undefined()
	if got := fwTrustedHTMLPolicy(); !got.Equal(other) || creates != 1 {
		t.Fatalf("pre-populated slot not reused (creates=%d)", creates)
	}
}

func TestBugfixAppDOMSrcsetSanitized(t *testing.T) {
	const unsafe = "ok.png 1x, javascript:alert(1) 2x"
	for _, bridge := range []bool{false, true} {
		name := "template"
		if bridge {
			name = "bridge"
		}
		t.Run("static_fast_"+name, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, bridge)
			bugfixAppDOMMount(t, m, rt, bugfixAppDOMImg(view.Attr{Name: "srcset", Value: unsafe, Set: true}))
			html := strings.Join(m.mountedHTML, "")
			if strings.Contains(strings.ToLower(html), "javascript:") || !strings.Contains(html, `srcset="ok.png 1x"`) {
				t.Fatalf("fast static srcset html got %q, want only ok.png 1x", html)
			}
		})
		t.Run("static_fast_all_unsafe_omitted_"+name, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, bridge)
			bugfixAppDOMMount(t, m, rt, bugfixAppDOMImg(view.Attr{Name: "SrcSet", Value: "javascript:alert(1) 1x", Set: true}))
			if html := strings.Join(m.mountedHTML, ""); strings.Contains(strings.ToLower(html), "srcset") {
				t.Fatalf("empty sanitized srcset not omitted: %q", html)
			}
		})
		t.Run("dynamic_fast_"+name, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, bridge)
			sig := rx.New(unsafe)
			bugfixAppDOMMount(t, m, rt, bugfixAppDOMImg(view.DynamicAttr{Name: "srcset", Eval: func(tok view.TrackToken) string { return sig.Get(tok.(*rx.Track)) }}))
			html := strings.Join(m.mountedHTML, "")
			if strings.Contains(strings.ToLower(html), "javascript:") || !strings.Contains(html, `srcset="ok.png 1x"`) {
				t.Fatalf("fast dynamic srcset html got %q, want only ok.png 1x", html)
			}
		})
	}
	t.Run("static_direct", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		rt.js.canUseTemplateHTML = false
		bugfixAppDOMMount(t, m, rt, bugfixAppDOMImg(view.Attr{Name: "srcset", Value: unsafe, Set: true}))
		if got := bugfixAppDOMAttrLog(m, "srcset"); len(got) != 1 || got[0] != "ok.png 1x" {
			t.Fatalf("direct srcset got %v, want [ok.png 1x]", got)
		}
	})
	t.Run("dynamic_direct", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		rt.js.canUseTemplateHTML = false
		sig := rx.New(unsafe)
		bugfixAppDOMMount(t, m, rt, bugfixAppDOMImg(view.DynamicAttr{Name: "srcset", Eval: func(tok view.TrackToken) string { return sig.Get(tok.(*rx.Track)) }}))
		sig.Set("javascript:alert(2) 1x, b.png 2x")
		for _, v := range bugfixAppDOMAttrLog(m, "srcset") {
			if strings.Contains(strings.ToLower(v), "javascript:") {
				t.Fatalf("direct dynamic srcset leaked %q", v)
			}
		}
		if got := bugfixAppDOMAttrLog(m, "srcset"); len(got) == 0 || got[0] != "ok.png 1x" {
			t.Fatalf("direct dynamic srcset got %v, want first ok.png 1x", got)
		}
	})
}

func TestBugfixAppDOMAttrNameDedupe(t *testing.T) {
	items := []view.Item{
		view.Attr{Name: "title", Value: "first", Set: true},
		view.Attr{Name: "TITLE", Value: "last", Set: true},
	}
	t.Run("fast", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "div", Items: items})
		html := strings.ToLower(strings.Join(m.mountedHTML, ""))
		if strings.Count(html, "title=") != 1 || !strings.Contains(html, `title="last"`) {
			t.Fatalf("fast html got %q, want exactly one title=last", html)
		}
	})
	t.Run("direct", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		rt.js.canUseTemplateHTML = false
		bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "div", Items: items})
		if got := bugfixAppDOMAttrLog(m, "title"); len(got) != 1 || got[0] != "last" {
			t.Fatalf("direct setAttribute(title) got %v, want [last]", got)
		}
	})
	t.Run("dynamic_overrides_static", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		dyn := []view.Item{
			view.Attr{Name: "title", Value: "static", Set: true},
			view.DynamicAttr{Name: "Title", Eval: func(view.TrackToken) string { return "dynamic" }},
		}
		bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "div", Items: dyn})
		html := strings.ToLower(strings.Join(m.mountedHTML, ""))
		if strings.Count(html, "title=") != 1 || !strings.Contains(html, `title="dynamic"`) {
			t.Fatalf("fast html got %q, want exactly one title=dynamic", html)
		}
	})
}

func TestBugfixAppDOMRawStyleAttrDropped(t *testing.T) {
	items := []view.Item{
		view.Attr{Name: "style", Value: "color:red", Set: true},
		view.Attr{Name: "STYLE", Value: "color:red", Set: true},
		view.DynamicAttr{Name: "style", Eval: func(view.TrackToken) string { return "color:blue" }},
		view.DynamicBoolAttr{Name: "Style", Eval: func(view.TrackToken) bool { return true }},
	}
	t.Run("fast", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "div", Items: items})
		if html := strings.ToLower(strings.Join(m.mountedHTML, "")); strings.Contains(html, "style") {
			t.Fatalf("fast html kept raw style: %q", html)
		}
	})
	t.Run("direct", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		rt.js.canUseTemplateHTML = false
		bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "div", Items: items})
		if got := bugfixAppDOMAttrLog(m, "style"); len(got) != 0 {
			t.Fatalf("direct setAttribute(style) got %v, want none", got)
		}
	})
}

func TestBugfixAppDOMSVGAnimationValuesBlocked(t *testing.T) {
	tests := []struct {
		name, attr, val string
		bypass          bool
		keep            bool
	}{
		{"values_javascript", "values", "javascript:alert(1)", false, false},
		{"values_mixed_case_tab", "VALUES", "Java\tScript:alert(1)", false, false},
		{"to_data", "to", "data:text/html,x", false, false},
		{"from_vbscript", "from", "  vbscript:msgbox", false, false},
		{"by_bypass_still_blocked", "by", "javascript:alert(1)", true, false},
		{"values_numeric", "values", "0;5;10", false, true},
		{"to_plain", "to", "https://example.com/a", false, true},
	}
	for _, tc := range tests {
		for _, direct := range []bool{false, true} {
			mode := "fast"
			if direct {
				mode = "direct"
			}
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				m, rt := bugfixAppDOMSetup(t, false)
				rt.js.canUseTemplateHTML = !direct
				node := &view.ElementNode{Tag: "animate", Items: []view.Item{
					view.Attr{Name: "attributeName", Value: "href", Set: true},
					view.Attr{Name: tc.attr, Value: tc.val, Set: true, BypassURLSanitize: tc.bypass},
				}}
				bugfixAppDOMMount(t, m, rt, node)
				var got string
				if direct {
					if vals := bugfixAppDOMAttrLog(m, tc.attr); len(vals) > 0 {
						got = vals[len(vals)-1]
					}
				} else {
					got, _ = bugfixAttrParity2Extract(strings.Join(m.mountedHTML, ""), tc.attr)
				}
				// Unsafe values are replaced by about:blank (SSR parity), never dropped.
				if tc.keep && got != tc.val {
					t.Fatalf("attribute %s got %q, want %q", tc.attr, got, tc.val)
				}
				if !tc.keep && got != "about:blank" {
					t.Fatalf("attribute %s got %q, want about:blank", tc.attr, got)
				}
			})
		}
	}
	t.Run("dynamic_direct", func(t *testing.T) {
		m, rt := bugfixAppDOMSetup(t, false)
		rt.js.canUseTemplateHTML = false
		node := &view.ElementNode{Tag: "set", Items: []view.Item{
			view.DynamicAttr{Name: "to", Eval: func(view.TrackToken) string { return "javascript:alert(1)" }},
		}}
		bugfixAppDOMMount(t, m, rt, node)
		if got := bugfixAppDOMAttrLog(m, "to"); len(got) != 1 || got[0] != "about:blank" {
			t.Fatalf("dynamic animation value got %v, want [about:blank]", got)
		}
	})
}

func TestBugfixAppDOMNestedRawTextElementsNotSerialized(t *testing.T) {
	for _, tag := range []string{"script", "STYLE", "iframe", "Xmp", "noembed", "noframes", "plaintext", "PLAINTEXT"} {
		if !isSpecialHTMLTag(tag) {
			t.Fatalf("isSpecialHTMLTag(%q) got false, want true", tag)
		}
	}
	m, rt := bugfixAppDOMSetup(t, false)
	inner := &view.ElementNode{Tag: "script", Items: []view.Item{view.TextNode{Content: "inner"}}}
	outer := &view.ElementNode{Tag: "style", Items: []view.Item{inner}}
	if canFastMountElement(rt, outer) || canFastMountElement(rt, inner) {
		t.Fatalf("raw-text elements must not take the innerHTML fast path")
	}
	bugfixAppDOMMount(t, m, rt, outer)
	html := strings.ToLower(strings.Join(m.mountedHTML, ""))
	if strings.Contains(html, "<script") || strings.Contains(html, "</style") || strings.Contains(html, "<style") {
		t.Fatalf("raw-text elements were serialized into innerHTML: %q", html)
	}
}

func TestBugfixAppDOMHotSwapSurvivesTeardown(t *testing.T) {
	m := installMockDOM(t, false)
	rt := bugfixAppDOMRuntime(t, m)
	_, owner := rx.NewRootContext(context.Background())
	cleanups := 0
	owner.OnCleanup(func() { cleanups++ })
	installHotSwap(rt, owner, m.rootEl.jsVal)
	hs := js.Global().Get("window").Get("__FW_HOTSWAP__")
	if !hotswapHookInstalled {
		// Production builds never expose the hot-swap hook, so installHotSwap
		// must leave the window untouched.
		if !jsNil(hs) {
			t.Fatalf("__FW_HOTSWAP__ installed in production build")
		}
		return
	}
	if jsNil(hs) {
		t.Fatalf("__FW_HOTSWAP__ not installed")
	}
	sentinel := js.Global().Get("Object").New()
	hs.Call("setRunPromise", sentinel)
	if !hs.Call("teardown").Equal(sentinel) || cleanups != 1 {
		t.Fatalf("first teardown: cleanups=%d", cleanups)
	}
	if !hs.Call("teardown").Equal(sentinel) || cleanups != 1 {
		t.Fatalf("second teardown not idempotent: cleanups=%d", cleanups)
	}
	hs.Call("setRunPromise")
	if !hs.Call("teardown").IsNull() {
		t.Fatalf("teardown after clearing run promise want null")
	}
}

func TestBugfixAppDOMDisposedOwnerSkipsPreventAndStop(t *testing.T) {
	m := installMockDOM(t, false)
	rt := bugfixAppDOMRuntime(t, m)
	em := newEventManager(rt)
	g := js.Global()
	ev := g.Get("Object").New()
	prevented, stopped := 0, 0
	ev.Set("preventDefault", m.addFunc(func(js.Value, []js.Value) any { prevented++; return nil }))
	ev.Set("stopPropagation", m.addFunc(func(js.Value, []js.Value) any { stopped++; return nil }))
	target := g.Get("Object").New()

	run := func(dispose bool) (ran bool) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		if dispose {
			owner.Dispose()
		}
		e := &eventEntry{
			owner: owner,
			ctx:   ctx,
			handler: view.EventHandler{
				Event: "click", Prevent: true, Stop: true,
				Fn: func(view.EventData) { ran = true },
			},
		}
		var halted bool
		em.invokeEntry(e, ev, target, &halted)
		return ran
	}
	if !run(false) || prevented != 1 || stopped != 1 {
		t.Fatalf("live owner: prevented=%d stopped=%d, want 1/1", prevented, stopped)
	}
	if run(true) || prevented != 1 || stopped != 1 {
		t.Fatalf("disposed owner: prevented=%d stopped=%d, want unchanged 1/1", prevented, stopped)
	}
}
