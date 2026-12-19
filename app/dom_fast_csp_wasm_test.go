//go:build js && wasm

package app

import (
	"context"
	"encoding/binary"
	"strconv"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

type mockDOMEl struct {
	tag        string
	jsVal      js.Value
	styleProps map[string]string
	attrs      map[string]string
	children   []*mockDOMEl
}

type mockDOMHarness struct {
	tb          testing.TB
	funcs       []js.Func
	prevDoc     js.Value
	prevWin     js.Value
	prevBridge  js.Value
	mountedHTML []string
	needElsLog  []bool
	setAttrLog  [][2]string
	styleOps    []struct {
		elemIdx int32
		varName string
		val     string
	}
	flushCount int
	batches    map[int][]*mockDOMEl
	nextBatch  int
	allEls     []*mockDOMEl
	rootEl     *mockDOMEl
}

func (m *mockDOMHarness) addFunc(fn func(this js.Value, args []js.Value) any) js.Func {
	f := js.FuncOf(fn)
	m.funcs = append(m.funcs, f)
	return f
}

func (m *mockDOMHarness) newEl(tag string) *mockDOMEl {
	objCtor := js.Global().Get("Object")
	arrCtor := js.Global().Get("Array")

	el := &mockDOMEl{
		tag:        strings.ToUpper(tag),
		jsVal:      objCtor.New(),
		styleProps: make(map[string]string),
		attrs:      make(map[string]string),
	}
	styleObj := objCtor.New()
	styleObj.Set("setProperty", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			k := args[0].String()
			v := args[1].String()
			el.styleProps[k] = v
			m.styleOps = append(m.styleOps, struct {
				elemIdx int32
				varName string
				val     string
			}{elemIdx: -1, varName: k, val: v})
		}
		return nil
	}))
	styleObj.Set("getPropertyValue", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			return el.styleProps[args[0].String()]
		}
		return ""
	}))

	classList := objCtor.New()
	classList.Set("toggle", m.addFunc(func(_ js.Value, _ []js.Value) any { return true }))

	childNodes := arrCtor.New()
	childrenArr := arrCtor.New()

	el.jsVal.Set("nodeType", 1)
	el.jsVal.Set("tagName", el.tag)
	el.jsVal.Set("style", styleObj)
	el.jsVal.Set("classList", classList)
	el.jsVal.Set("childNodes", childNodes)
	el.jsVal.Set("children", childrenArr)
	el.jsVal.Set("clientHeight", 480)
	el.jsVal.Set("scrollTop", 0)
	el.jsVal.Set("setAttribute", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			k, v := args[0].String(), args[1].String()
			el.attrs[k] = v
			m.setAttrLog = append(m.setAttrLog, [2]string{k, v})
		}
		return nil
	}))
	el.jsVal.Set("removeAttribute", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			delete(el.attrs, args[0].String())
		}
		return nil
	}))
	el.jsVal.Set("getAttribute", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			if v, ok := el.attrs[args[0].String()]; ok {
				return v
			}
		}
		return js.Null()
	}))
	el.jsVal.Set("hasAttribute", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			_, ok := el.attrs[args[0].String()]
			return ok
		}
		return false
	}))
	el.jsVal.Set("appendChild", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && !args[0].IsUndefined() && !args[0].IsNull() {
			ch := args[0]
			childNodes.Call("push", ch)
			el.jsVal.Set("lastChild", ch)
			if el.jsVal.Get("firstChild").IsUndefined() {
				el.jsVal.Set("firstChild", ch)
			}
			return ch
		}
		return js.Null()
	}))
	el.jsVal.Set("insertBefore", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 && !args[0].IsUndefined() && !args[0].IsNull() {
			ch := args[0]
			childNodes.Call("push", ch)
			el.jsVal.Set("lastChild", ch)
			if el.jsVal.Get("firstChild").IsUndefined() {
				el.jsVal.Set("firstChild", ch)
			}
			return ch
		}
		return js.Null()
	}))
	el.jsVal.Set("removeChild", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			return args[0]
		}
		return js.Null()
	}))
	el.jsVal.Set("addEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	el.jsVal.Set("removeEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))

	m.allEls = append(m.allEls, el)
	return el
}

// parseOpenTags scans an HTML fragment in DFS preorder and builds mock elements
// matching querySelectorAll("*") order.
func (m *mockDOMHarness) parseOpenTags(html string) []*mockDOMEl {
	var els []*mockDOMEl
	for i := 0; i < len(html); i++ {
		if html[i] != '<' || i+1 >= len(html) {
			continue
		}
		next := html[i+1]
		if next == '/' || next == '!' {
			continue
		}
		j := i + 1
		for j < len(html) && html[j] != ' ' && html[j] != '>' && html[j] != '/' {
			j++
		}
		if j > i+1 {
			tag := html[i+1 : j]
			els = append(els, m.newEl(tag))
		}
	}
	return els
}

func installMockDOM(tb testing.TB, withBridge bool) *mockDOMHarness {
	tb.Helper()
	g := js.Global()
	objCtor := g.Get("Object")
	arrCtor := g.Get("Array")

	m := &mockDOMHarness{
		tb:         tb,
		prevDoc:    g.Get("document"),
		prevWin:    g.Get("window"),
		prevBridge: g.Get("__FW_DOM__"),
		batches:    make(map[int][]*mockDOMEl),
		nextBatch:  1,
	}

	head := m.newEl("head")
	styleEl := m.newEl("style")
	sheet := objCtor.New()
	cssRules := arrCtor.New()
	sheet.Set("cssRules", cssRules)
	sheet.Set("insertRule", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			cssRules.Call("push", args[0].String())
		}
		return cssRules.Get("length").Int() - 1
	}))
	styleEl.jsVal.Set("sheet", sheet)
	m.rootEl = m.newEl("div")

	doc := objCtor.New()
	doc.Set("head", head.jsVal)
	doc.Set("addEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	doc.Set("removeEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	doc.Set("querySelector", m.addFunc(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].String() == "style[data-fw-css]" {
			return styleEl.jsVal
		}
		return js.Null()
	}))
	doc.Set("querySelectorAll", m.addFunc(func(_ js.Value, _ []js.Value) any {
		return arrCtor.New()
	}))
	doc.Set("createTextNode", m.addFunc(func(_ js.Value, args []js.Value) any {
		tn := objCtor.New()
		tn.Set("nodeType", 3)
		if len(args) > 0 {
			tn.Set("nodeValue", args[0].String())
		}
		return tn
	}))
	doc.Set("createComment", m.addFunc(func(_ js.Value, args []js.Value) any {
		cn := objCtor.New()
		cn.Set("nodeType", 8)
		if len(args) > 0 {
			cn.Set("nodeValue", args[0].String())
		}
		return cn
	}))
	doc.Set("createDocumentFragment", m.addFunc(func(_ js.Value, _ []js.Value) any {
		return m.newEl("fragment").jsVal
	}))
	doc.Set("createElement", m.addFunc(func(_ js.Value, args []js.Value) any {
		tag := "div"
		if len(args) > 0 {
			tag = args[0].String()
		}
		if tag == "template" {
			tpl := objCtor.New()
			var contentEls []*mockDOMEl
			frag := objCtor.New()
			frag.Set("querySelectorAll", m.addFunc(func(_ js.Value, _ []js.Value) any {
				arr := arrCtor.New()
				for _, e := range contentEls {
					arr.Call("push", e.jsVal)
				}
				return arr
			}))
			frag.Set("children", arrCtor.New())
			frag.Set("childNodes", arrCtor.New())
			tpl.Set("content", frag)
			objCtor.Call("defineProperty", tpl, "innerHTML", func() js.Value {
				desc := objCtor.New()
				desc.Set("set", m.addFunc(func(_ js.Value, sArgs []js.Value) any {
					htmlStr := ""
					if len(sArgs) > 0 {
						htmlStr = sArgs[0].String()
					}
					// Ignore the probeTemplateHTML("<span></span>") call during init.
					if htmlStr != "<span></span>" {
						m.mountedHTML = append(m.mountedHTML, htmlStr)
					}
					contentEls = m.parseOpenTags(htmlStr)
					chArr := arrCtor.New()
					for _, e := range contentEls {
						chArr.Call("push", e.jsVal)
					}
					frag.Set("children", chArr)
					frag.Set("childNodes", chArr)
					if len(contentEls) > 0 {
						frag.Set("firstChild", contentEls[0].jsVal)
					}
					return nil
				}))
				desc.Set("configurable", true)
				return desc
			}())
			return tpl
		}
		return m.newEl(tag).jsVal
	}))
	doc.Set("createElementNS", m.addFunc(func(_ js.Value, args []js.Value) any {
		tag := "svg"
		if len(args) > 1 {
			tag = args[1].String()
		}
		return m.newEl(tag).jsVal
	}))

	win := objCtor.New()
	win.Set("document", doc)
	win.Set("addEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
	win.Set("removeEventListener", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))

	g.Set("document", doc)
	g.Set("window", win)

	if withBridge {
		bridge := objCtor.New()
		bridge.Set("mountHTML", m.addFunc(func(_ js.Value, args []js.Value) any {
			htmlStr := args[2].String()
			needEls := args[3].Bool()
			captureChildren := args[4].Bool()
			m.mountedHTML = append(m.mountedHTML, htmlStr)
			m.needElsLog = append(m.needElsLog, needEls)
			if !needEls && !captureChildren {
				return 0
			}
			els := m.parseOpenTags(htmlStr)
			id := m.nextBatch
			m.nextBatch++
			m.batches[id] = els
			return id
		}))
		bridge.Set("getEl", m.addFunc(func(_ js.Value, args []js.Value) any {
			id := args[0].Int()
			idx := args[1].Int()
			els := m.batches[id]
			if idx >= 0 && idx < len(els) {
				return els[idx].jsVal
			}
			return js.Undefined()
		}))
		bridge.Set("freeBatch", m.addFunc(func(_ js.Value, args []js.Value) any {
			delete(m.batches, args[0].Int())
			return nil
		}))
		bridge.Set("clearParent", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
		bridge.Set("removeRow", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
		bridge.Set("swapRows", m.addFunc(func(_ js.Value, _ []js.Value) any { return nil }))
		bridge.Set("flushOps", m.addFunc(func(_ js.Value, args []js.Value) any {
			m.flushCount++
			jsBuf := args[0]
			opCount := args[1].Int()
			strData := args[2].String()
			raw := make([]byte, opCount*20)
			js.CopyBytesToGo(raw, jsBuf)
			for i := 0; i < opCount; i++ {
				base := i * 20
				op := int32(binary.LittleEndian.Uint32(raw[base : base+4]))
				bid := int(int32(binary.LittleEndian.Uint32(raw[base+4 : base+8])))
				elemIdx := int32(binary.LittleEndian.Uint32(raw[base+8 : base+12]))
				off := int(int32(binary.LittleEndian.Uint32(raw[base+12 : base+16])))
				uLen := int(int32(binary.LittleEndian.Uint32(raw[base+16 : base+20])))
				if op == opFreeBatch {
					delete(m.batches, bid)
					continue
				}
				els := m.batches[bid]
				if int(elemIdx) < 0 || int(elemIdx) >= len(els) {
					continue
				}
				s := ""
				if uLen > 0 && off >= 0 && off+uLen <= len(strData) {
					s = strData[off : off+uLen]
				}
				if op == opSetProp {
					if sep := strings.IndexByte(s, 0); sep > 0 {
						k, v := s[:sep], s[sep+1:]
						els[elemIdx].styleProps[k] = v
						m.styleOps = append(m.styleOps, struct {
							elemIdx int32
							varName string
							val     string
						}{elemIdx: elemIdx, varName: k, val: v})
					}
				}
			}
			return nil
		}))
		g.Set("__FW_DOM__", bridge)
	} else {
		g.Set("__FW_DOM__", js.Undefined())
	}

	tb.Cleanup(func() {
		g.Set("document", m.prevDoc)
		g.Set("window", m.prevWin)
		g.Set("__FW_DOM__", m.prevBridge)
		for _, f := range m.funcs {
			f.Release()
		}
	})
	return m
}

func TestMountElementFastCSSVarBindingsUseCSSOMNotInlineStyle(t *testing.T) {
	for _, withBridge := range []bool{true, false} {
		name := "fallback"
		if withBridge {
			name = "bridge"
		}
		t.Run(name, func(t *testing.T) {
			m := installMockDOM(t, withBridge)
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)

			rt := newWasmRuntime(&App{}, owner)
			rt.css.init(nil)

			totalPx := rx.New(96000.0)
			offsetPx := rx.New(0.0)
			accent := rx.New("#2563eb")

			node := h.Div(
				h.Div(
					css.BindPx("--fw-virt-total", totalPx.Get),
					css.BindProp("--fw-accent", accent.Get),
					h.Div(
						css.BindPx("--fw-virt-offset", offsetPx.Get),
						h.Span(h.T("row-0")),
					),
				),
				&view.ElementNode{
					Tag: "div",
					Items: []view.Item{
						view.Attr{Name: "style", Value: "color:red", Set: true},
						view.DynamicAttr{Name: "style", Eval: func(view.TrackToken) string { return "background:red" }},
					},
				},
			)

			_, err := mountRootNode(ctx, rt, m.rootEl.jsVal, node)
			if err != nil {
				t.Fatalf("mountRootNode failed: %v", err)
			}

			if len(m.mountedHTML) != 1 {
				t.Fatalf("got %d HTML mount calls, want 1", len(m.mountedHTML))
			}
			if strings.Contains(strings.ToLower(m.mountedHTML[0]), " style=") {
				t.Errorf("mount HTML contains forbidden inline style attribute:\ngot: %s", m.mountedHTML[0])
			}
			for _, kv := range m.setAttrLog {
				if strings.EqualFold(kv[0], "style") {
					t.Errorf("setAttribute called for forbidden style attr: %v", kv)
				}
			}

			gotProps := make(map[string]string)
			for _, op := range m.styleOps {
				gotProps[op.varName] = op.val
			}
			for k, want := range map[string]string{
				"--fw-virt-total":  "96000px",
				"--fw-accent":      "#2563eb",
				"--fw-virt-offset": "0px",
			} {
				if got := gotProps[k]; got != want {
					t.Errorf("initial CSSOM prop %s: got %q, want %q", k, got, want)
				}
			}
			if withBridge && m.flushCount != 1 {
				t.Errorf("initial bridge flushOps count: got %d, want 1", m.flushCount)
			}

			// Reactive update must also route through CSSOM without touching HTML/setAttribute.
			offsetPx.Set(24000.0)
			if withBridge {
				rt.flushDOMOps()
			}
			var latestOffset string
			for _, op := range m.styleOps {
				if op.varName == "--fw-virt-offset" {
					latestOffset = op.val
				}
			}
			if latestOffset != "24000px" {
				t.Errorf("updated --fw-virt-offset: got %q, want %q", latestOffset, "24000px")
			}
		})
	}
}

func TestMountVirtualListAndForBatchCSSOM(t *testing.T) {
	for _, withBridge := range []bool{true, false} {
		name := "fallback"
		if withBridge {
			name = "bridge"
		}
		t.Run(name, func(t *testing.T) {
			m := installMockDOM(t, withBridge)
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)

			rt := newWasmRuntime(&App{}, owner)
			rt.css.init(nil)

			items := make([]int, 2000)
			for i := range items {
				items[i] = i + 1
			}
			list := rx.NewKeyedList(items, func(v int) int { return v })

			rowPad := rx.New(12.0)
			vnode := virtual.List(
				ctx,
				list,
				virtual.Options{
					ItemHeight:     48,
					ViewportHeight: 480,
					Overscan:       6,
					Height:         css.Px(480),
				},
				func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
					return h.Div(
						css.BindPx("--fw-row-pad", rowPad.Get),
						h.BindText(func(tr *rx.Track) string {
							return "Row " + strconv.Itoa(item.Get(tr))
						}),
					)
				},
			)

			if _, err := mountRootNode(ctx, rt, m.rootEl.jsVal, vnode); err != nil {
				t.Fatalf("mountRootNode failed: %v", err)
			}

			for i, htmlStr := range m.mountedHTML {
				if strings.Contains(strings.ToLower(htmlStr), " style=") {
					t.Errorf("mountedHTML[%d] contains forbidden inline style attribute:\ngot: %s", i, htmlStr)
				}
			}
			for _, kv := range m.setAttrLog {
				if strings.EqualFold(kv[0], "style") {
					t.Errorf("setAttribute called for forbidden style attr: %v", kv)
				}
			}

			gotProps := make(map[string]string)
			rowPadCount := 0
			for _, op := range m.styleOps {
				gotProps[op.varName] = op.val
				if op.varName == "--fw-row-pad" && op.val == "12px" {
					rowPadCount++
				}
			}
			if gotProps["--fw-virt-total"] != "96000px" {
				t.Errorf("--fw-virt-total: got %q, want %q", gotProps["--fw-virt-total"], "96000px")
			}
			if gotProps["--fw-virt-offset"] != "0px" {
				t.Errorf("--fw-virt-offset: got %q, want %q", gotProps["--fw-virt-offset"], "0px")
			}
			if rowPadCount == 0 {
				t.Errorf("expected h.For rows to apply --fw-row-pad via CSSOM, got 0")
			}
		})
	}
}

func TestMountFastPathNoBindingsZeroExtraCrossings(t *testing.T) {
	m := installMockDOM(t, true)
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	rt := newWasmRuntime(&App{}, owner)
	rt.css.init(nil)

	rows := make([]h.Item, 0, 100)
	for i := 0; i < 100; i++ {
		rows = append(rows, h.Div(h.Span(h.T("item-"+strconv.Itoa(i)))))
	}
	node := h.Div(rows...)

	if _, err := mountRootNode(ctx, rt, m.rootEl.jsVal, node); err != nil {
		t.Fatalf("mountRootNode failed: %v", err)
	}
	if len(m.mountedHTML) != 1 {
		t.Errorf("mountHTML call count: got %d, want 1", len(m.mountedHTML))
	}
	if len(m.needElsLog) != 1 || m.needElsLog[0] {
		t.Errorf("needEls for static subtree: got %v, want [false]", m.needElsLog)
	}
	if m.flushCount != 0 {
		t.Errorf("flushOps call count for static subtree: got %d, want 0", m.flushCount)
	}
	if len(m.styleOps) != 0 {
		t.Errorf("CSSOM style ops for static subtree: got %d, want 0", len(m.styleOps))
	}
}

func TestMountElementDirectBlocksInlineStyleAndUsesCSSOM(t *testing.T) {
	m := installMockDOM(t, false)
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	rt := newWasmRuntime(&App{}, owner)
	rt.css.init(nil)
	rt.js.canUseTemplateHTML = false

	valSig := rx.New("48px")
	node := &view.ElementNode{
		Tag: "div",
		Items: []view.Item{
			view.Attr{Name: "style", Value: "color:red", Set: true},
			view.DynamicAttr{Name: "style", Eval: func(view.TrackToken) string { return "background:red" }},
			css.BindProp("--fw-direct", valSig.Get),
		},
	}

	if _, err := mountRootNode(ctx, rt, m.rootEl.jsVal, node); err != nil {
		t.Fatalf("mountRootNode failed: %v", err)
	}
	for _, kv := range m.setAttrLog {
		if strings.EqualFold(kv[0], "style") {
			t.Errorf("mountElementDirect called setAttribute(style, %q)", kv[1])
		}
	}
	found := false
	for _, op := range m.styleOps {
		if op.varName == "--fw-direct" && op.val == "48px" {
			found = true
		}
	}
	if !found {
		t.Errorf("mountElementDirect did not apply --fw-direct via CSSOM; ops=%v", m.styleOps)
	}
}

func TestEffectiveClientBuildHashPrefersLoadedWasmArtifact(t *testing.T) {
	cases := []struct {
		name      string
		explicit  string
		wasmURL   string
		loaderBH  string
		wantBuild string
	}{
		{
			name:      "fw_build_overrides_explicit_app_hash",
			explicit:  "ex14-islands-auto-v1",
			wasmURL:   "/_fw/assets/app.abc123def456.wasm",
			loaderBH:  "abc123def456",
			wantBuild: "abc123def456",
		},
		{
			name:      "fw_build_simd_wasm_overrides_explicit",
			explicit:  "ex14-islands-auto-v1",
			wasmURL:   "/_fw/assets/app.deadbeef1234.simd.wasm?v=1",
			loaderBH:  "deadbeef1234",
			wantBuild: "deadbeef1234",
		},
		{
			name:      "stale_wasm_still_reports_loaded_hash_for_real_skew",
			explicit:  "ex14-islands-auto-v1",
			wasmURL:   "/_fw/assets/app.oldbuild0001.wasm",
			loaderBH:  "newbuild0002",
			wantBuild: "oldbuild0001",
		},
		{
			name:      "unhashed_wasm_falls_back_to_explicit",
			explicit:  "custom-v2",
			wasmURL:   "/_fw/assets/app.wasm",
			loaderBH:  "",
			wantBuild: "custom-v2",
		},
		{
			name:      "no_loader_falls_back_to_explicit",
			explicit:  "custom-v3",
			wasmURL:   "",
			loaderBH:  "",
			wantBuild: "custom-v3",
		},
		{
			name:      "dev_explicit_uses_loader_build_hash",
			explicit:  "dev",
			wasmURL:   "/_fw/assets/app.wasm",
			loaderBH:  "manifest9999",
			wantBuild: "manifest9999",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installMockDOM(t, false)
			if tc.wasmURL != "" || tc.loaderBH != "" {
				loader := js.Global().Get("Object").New()
				if tc.wasmURL != "" {
					loader.Set("wasmURL", tc.wasmURL)
				}
				if tc.loaderBH != "" {
					loader.Set("buildHash", tc.loaderBH)
				}
				js.Global().Get("window").Set("__FW_LOADER__", loader)
			}
			_, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)
			rt := newWasmRuntime(&App{}, owner)

			got := effectiveClientBuildHash(rt, tc.explicit)
			if got != tc.wantBuild {
				t.Errorf("effectiveClientBuildHash(explicit=%q, wasmURL=%q): got %q, want %q",
					tc.explicit, tc.wasmURL, got, tc.wantBuild)
			}
		})
	}
}

func BenchmarkMountFastPath100StaticRows(b *testing.B) {
	m := installMockDOM(b, true)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	rt := newWasmRuntime(&App{}, owner)
	rt.css.init(nil)

	rows := make([]h.Item, 0, 100)
	for i := 0; i < 100; i++ {
		rows = append(rows, h.Div(h.Span(h.T("row-"+strconv.Itoa(i)))))
	}
	node := h.Div(rows...)

	b.ReportAllocs()
	for b.Loop() {
		m.mountedHTML = m.mountedHTML[:0]
		m.needElsLog = m.needElsLog[:0]
		m.allEls = m.allEls[:0]
		_, _ = mountRootNode(ctx, rt, m.rootEl.jsVal, node)
	}
}

func BenchmarkMountFastPathWithCSSVarBindings(b *testing.B) {
	m := installMockDOM(b, true)
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	rt := newWasmRuntime(&App{}, owner)
	rt.css.init(nil)

	totalPx := rx.New(96000.0)
	offsetPx := rx.New(0.0)
	node := h.Div(
		h.Div(
			css.BindPx("--fw-virt-total", totalPx.Get),
			h.Div(
				css.BindPx("--fw-virt-offset", offsetPx.Get),
				h.Span(h.T("row-0")),
			),
		),
	)

	b.ReportAllocs()
	for b.Loop() {
		m.mountedHTML = m.mountedHTML[:0]
		m.needElsLog = m.needElsLog[:0]
		m.styleOps = m.styleOps[:0]
		m.allEls = m.allEls[:0]
		childOwner := owner.NewChild()
		childCtx := rx.WithOwner(ctx, childOwner)
		_, _ = mountRootNode(childCtx, rt, m.rootEl.jsVal, node)
		childOwner.Dispose()
	}
}
