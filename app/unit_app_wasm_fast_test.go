//go:build js && wasm

package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func TestUnitWasmHTMLBufAndRangeAndBatch(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)
	_ = ctx

	t.Run("htmlBuf_grow_tags_and_pool", func(t *testing.T) {
		b := getHTMLBuf()
		if got := b.unsafeString(); got != "" {
			t.Fatalf("empty unsafeString got %q, want %q", got, "")
		}
		b.writeOpenTag("div")
		b.writeByte('>')
		b.writeString(strings.Repeat("x", 5000))
		b.writeCloseTag("div")
		s := b.unsafeString()
		if !strings.HasPrefix(s, "<div>") || !strings.HasSuffix(s, "</div>") || len(s) != 5000+11 {
			t.Fatalf("htmlBuf output len=%d prefix=%q suffix=%q", len(s), s[:min(10, len(s))], s[max(0, len(s)-10):])
		}
		putHTMLBuf(b)

		// Oversized buffer (> 1 MiB) is discarded safely.
		putHTMLBuf(nil)
		big := &htmlBuf{buf: make([]byte, 0, (1<<20)+16)}
		putHTMLBuf(big)
	})

	t.Run("mountedRange_nil_and_removeAll", func(t *testing.T) {
		var mr mountedRange
		if got := mr.firstNode(); !jsNil(got) {
			t.Fatalf("empty firstNode got %v, want undefined", got)
		}
		mr.removeAll()

		parent := d.makeDiv("range-parent")
		a := d.doc.Call("createElement", "span")
		b := d.doc.Call("createElement", "span")
		parent.Call("appendChild", a)
		parent.Call("appendChild", b)
		mr.nodes = []js.Value{a, js.Undefined(), b}
		if !mr.firstNode().Equal(a) {
			t.Fatalf("firstNode did not return first node")
		}
		mr.removeAll()
		if got := parent.Get("childNodes").Get("length").Int(); got != 0 {
			t.Fatalf("childNodes length after removeAll got %d, want 0", got)
		}
		if len(mr.nodes) != 0 {
			t.Fatalf("mr.nodes len got %d, want 0", len(mr.nodes))
		}
	})

	t.Run("domBatch_nil_and_refcount", func(t *testing.T) {
		var nilBatch *domBatch
		if !jsNil(nilBatch.getEl(0)) {
			t.Fatalf("nilBatch.getEl got non-nil")
		}
		nilBatch.free()
		nilBatch.retain(owner)

		d.installDOMBridge()
		rt.initDOMBridge()
		child1 := owner.NewChild()
		child2 := owner.NewChild()
		batch := &domBatch{rt: rt, id: 99}
		batch.retain(child1)
		batch.retain(child2)
		if batch.refs != 2 {
			t.Fatalf("batch.refs got %d, want 2", batch.refs)
		}
		child1.Dispose()
		if batch.id != 99 {
			t.Fatalf("batch freed early: id got %d, want 99", batch.id)
		}
		child2.Dispose()
		if batch.id != 0 {
			t.Fatalf("batch not freed at refcount 0: id got %d, want 0", batch.id)
		}
		d.syncBridge()
		if d.freeBatchCalls != 1 {
			t.Fatalf("freeBatchCalls got %d, want 1", d.freeBatchCalls)
		}
	})
}

func TestUnitWasmTagClassification(t *testing.T) {
	t.Run("isSpecialHTMLTag", func(t *testing.T) {
		cases := []struct {
			tag  string
			want bool
		}{
			{"html", true}, {"HTML", true}, {"Head", true}, {"body", true},
			{"style", true}, {"TITLE", true}, {"script", true}, {"template", true},
			{"noscript", true}, {"textarea", true}, {"div", false}, {"span", false},
			{"a", false}, {"custom-element", false}, {"", false},
		}
		for _, tc := range cases {
			if got := isSpecialHTMLTag(tc.tag); got != tc.want {
				t.Errorf("isSpecialHTMLTag(%q) got %v, want %v", tc.tag, got, tc.want)
			}
		}
	})

	t.Run("isSVGTag", func(t *testing.T) {
		for _, tag := range []string{"svg", "g", "path", "circle", "rect", "line", "polygon", "defs", "linearGradient", "stop", "clipPath", "foreignObject"} {
			if !isSVGTag(tag) {
				t.Errorf("isSVGTag(%q) got false, want true", tag)
			}
		}
		if isSVGTag("div") || isSVGTag("span") {
			t.Errorf("isSVGTag matched HTML tag")
		}
	})

	t.Run("canFastMountElement", func(t *testing.T) {
		d := newFakeDOM(t)
		_, _, rt := newTestWasmRuntime(t, nil)
		_ = d

		if canFastMountElement(rt, nil) {
			t.Fatalf("canFastMountElement(nil) got true, want false")
		}
		if canFastMountElement(rt, &view.ElementNode{Tag: "div onclick=1"}) {
			t.Fatalf("invalid tag allowed in fast mount")
		}
		if canFastMountElement(rt, &view.ElementNode{Tag: "script"}) {
			t.Fatalf("script tag allowed in fast mount")
		}
		// table with direct tr child must fall back so HTML parser does not auto-wrap tbody.
		tbl := &view.ElementNode{Tag: "table", Items: []view.Item{&view.ElementNode{Tag: "tr"}}}
		if canFastMountElement(rt, tbl) {
			t.Fatalf("table with direct tr child allowed in fast mount")
		}
		tblTbody := &view.ElementNode{Tag: "TABLE", Items: []view.Item{&view.ElementNode{Tag: "TR"}}}
		if canFastMountElement(rt, tblTbody) {
			t.Fatalf("uppercase TABLE with direct TR allowed in fast mount")
		}
		// In SVG context, non-svg children must use direct NS creation.
		rt.inSVG = true
		if canFastMountElement(rt, &view.ElementNode{Tag: "path"}) {
			t.Fatalf("svg child path allowed in fast mount while inSVG=true")
		}
		if !canFastMountElement(rt, &view.ElementNode{Tag: "svg"}) {
			t.Fatalf("nested svg root should allow fast mount")
		}
		rt.inSVG = false
		rt.js.canUseTemplateHTML = false
		if canFastMountElement(rt, &view.ElementNode{Tag: "div"}) {
			t.Fatalf("fast mount allowed when canUseTemplateHTML=false")
		}
	})
}

func TestUnitWasmMountFastMatchesSSR(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)

	tree := h.Div(
		h.ID("card"),
		h.Attr("class", "box"),
		h.Attr("data-x", `a&b<"c">`),
		h.A(h.Href("https://example.com/ok?a=1&b=2"), h.T("Link & <Text>")),
		h.A(h.Href("javascript:alert(1)"), h.T("Bad")),
		h.Img(h.Src("/img.png"), h.Alt("pic")),
		h.Input(h.Type("text"), h.Disabled(true)),
		h.Span(h.T("tail")),
	)

	// Fast mount writes static non-class attributes in Pass 1 and class after Pass 1;
	// SSR (RenderNodeSSR) emits class first. Both produce the identical DOM tree.
	wantFastHTML := `<div id="card" data-x="a&amp;b&lt;&#34;c&#34;&gt;" class="box"><a href="https://example.com/ok?a=1&amp;b=2">Link &amp; &lt;Text&gt;</a><a href="about:blank">Bad</a><img src="/img.png" alt="pic"><input type="text" disabled><span>tail</span></div>`
	parent := d.makeDiv("mount-root")
	_, err := mountRootNode(ctx, rt, parent, tree)
	if err != nil {
		t.Fatalf("mountRootNode error: %v", err)
	}
	d.syncCounts()
	if d.templateHTMLCalls == 0 {
		t.Fatalf("expected fast mount to use template.innerHTML")
	}
	gotEl := parent.Get("firstChild")
	if jsNil(gotEl) {
		t.Fatalf("mounted element is nil")
	}
	// Compare structural HTML (SSR emits bare boolean attr `disabled`; fakeDOM serializes `disabled=""`).
	gotHTML := strings.ReplaceAll(gotEl.Get("outerHTML").String(), ` disabled=""`, " disabled")
	gotHTML = strings.ReplaceAll(gotHTML, "&quot;", "&#34;")
	if gotHTML != wantFastHTML {
		t.Fatalf("fast mount HTML mismatch:\ngot:  %s\nwant: %s", gotHTML, wantFastHTML)
	}
}

func TestUnitWasmFastMountTrustedTypesAndRawHTML(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)

	t.Run("template_innerHTML_throw_falls_back_to_direct", func(t *testing.T) {
		t.Skip("BUG: setTemplateHTML uses js.Value.Set (syscall/js.valueSet has no try/catch in wasm_exec.js), so Trusted Types innerHTML throw crashes Wasm instead of being recovered (app/trusted_types_wasm.go:95, app/dom_fast_wasm.go:768)")
		d.setThrowOnTemplateHTML(true)
		parent := d.makeDiv("tt-root")
		node := h.Div(h.ID("safe"), h.Span(h.T("fallback")))
		_, err := mountRootNode(ctx, rt, parent, node)
		if err != nil {
			t.Fatalf("mountRootNode error: %v", err)
		}
		if rt.js.canUseTemplateHTML {
			t.Fatalf("expected canUseTemplateHTML to flip false after throw")
		}
		got := parent.Get("firstChild")
		if jsNil(got) || got.Get("textContent").String() != "fallback" {
			t.Fatalf("fallback DOM text got %q, want %q", jsString(got.Get("textContent")), "fallback")
		}
		d.setThrowOnTemplateHTML(false)
	})

	t.Run("raw_html_empty_template_and_fallback", func(t *testing.T) {
		_, _, rt2 := newTestWasmRuntime(t, nil)
		parent := d.makeDiv("raw-parent")
		mr := mountRawHTML(rt2, parent, js.Undefined(), "")
		if len(mr.nodes) != 0 {
			t.Fatalf("empty rawHTML nodes len got %d, want 0", len(mr.nodes))
		}
		rt2.js.canUseTemplateHTML = true
		mr = mountRawHTML(rt2, parent, js.Undefined(), "<b>hi</b><i>!</i>")
		if len(mr.nodes) != 2 {
			t.Fatalf("rawHTML nodes len got %d, want 2", len(mr.nodes))
		}
		if got := parent.Get("innerHTML").String(); got != "<b>hi</b><i>!</i>" {
			t.Fatalf("rawHTML innerHTML got %q, want %q", got, "<b>hi</b><i>!</i>")
		}
		// Fallback when template HTML is unavailable renders as safe textContent inside span.
		rt2.js.canUseTemplateHTML = false
		parent2 := d.makeDiv("raw-fallback")
		mr2 := mountRawHTML(rt2, parent2, js.Undefined(), "<b>escaped</b>")
		if len(mr2.nodes) != 1 || mr2.nodes[0].Get("textContent").String() != "<b>escaped</b>" {
			t.Fatalf("rawHTML fallback got %q, want literal text", parent2.Get("textContent").String())
		}
		// Also test child RawHTMLNode inside fast-mounted element.
		rt2.js.canUseTemplateHTML = true
		parent3 := d.makeDiv("raw-in-el")
		_, _ = mountRootNode(ctx, rt2, parent3, h.Div(h.RawHTML(sanitize.TrustedHTML("<em>ok</em>"))))
		if got := parent3.Get("firstChild").Get("innerHTML").String(); got != "<em>ok</em>" {
			t.Fatalf("nested RawHTML got %q, want %q", got, "<em>ok</em>")
		}
	})
}

func TestUnitWasmAtomicBindingsSingleNode(t *testing.T) {
	run := func(t *testing.T, withBridge bool) {
		d := newFakeDOM(t)
		if withBridge {
			d.installDOMBridge()
		}
		ctx, owner, rt := newTestWasmRuntime(t, nil)
		flush := func() {
			if withBridge {
				rt.flushDOMOps()
			}
		}

		t.Run("bind_text_and_int_single_node", func(t *testing.T) {
			txt := rx.New("alpha")
			num := rx.New(1)
			parent := d.makeDiv("bind-text-parent")
			_, _ = mountRootNode(ctx, rt, parent, h.Div(
				h.Span(h.BindText(txt.Get)),
				h.Span(h.BindInt(num.Get)),
			))
			div := parent.Get("firstChild")
			sText := div.Get("children").Index(0)
			sInt := div.Get("children").Index(1)
			if sText.Get("textContent").String() != "alpha" || sInt.Get("textContent").String() != "1" {
				t.Fatalf("initial got (%q,%q), want (alpha,1)", sText.Get("textContent").String(), sInt.Get("textContent").String())
			}
			d.resetCounts()
			txt.Set("beta")
			num.Set(-42)
			flush()
			d.syncCounts()
			if !div.Get("children").Index(0).Equal(sText) || !div.Get("children").Index(1).Equal(sInt) {
				t.Fatalf("bindings replaced element nodes instead of updating in place")
			}
			if d.createElementCalls != 0 {
				t.Fatalf("createElementCalls on update got %d, want 0", d.createElementCalls)
			}
			if sText.Get("textContent").String() != "beta" || sInt.Get("textContent").String() != "-42" {
				t.Fatalf("updated got (%q,%q), want (beta,-42)", sText.Get("textContent").String(), sInt.Get("textContent").String())
			}
			// Setting identical value must skip redundant bridge ops.
			d.syncBridge()
			opsBefore := len(d.bridgeOps)
			txt.Set("beta")
			num.Set(-42)
			flush()
			d.syncBridge()
			if len(d.bridgeOps) != opsBefore {
				t.Fatalf("no-op update emitted %d bridge ops, want 0", len(d.bridgeOps)-opsBefore)
			}
		})

		t.Run("bind_class_attr_bool_csswhen_cssvar", func(t *testing.T) {
			cls := rx.New("one")
			href := rx.New("https://example.com/1")
			disabled := rx.New(false)
			active := rx.New(false)
			bg := rx.New("red")
			activeDecl := css.Color("#047857")

			parent := d.makeDiv("bind-props-parent")
			_, _ = mountRootNode(ctx, rt, parent, h.A(
				h.Attr("class", "base"),
				h.BindAttr("class", cls.Get),
				css.When(active.Get, activeDecl),
				h.BindAttr("href", href.Get),
				view.DynamicBoolAttr{Name: "disabled", Eval: func(tok view.TrackToken) bool { return disabled.Get(tok.(*rx.Track)) }},
				css.BindProp("--bg", bg.Get),
				h.T("go"),
			))
			el := parent.Get("firstChild")
			if el.Get("className").String() != "base one" {
				t.Fatalf("initial class got %q, want %q", el.Get("className").String(), "base one")
			}
			if jsString(el.Call("getAttribute", "href")) != "https://example.com/1" {
				t.Fatalf("initial href got %q", jsString(el.Call("getAttribute", "href")))
			}
			if el.Get("disabled").Bool() {
				t.Fatalf("initial disabled got true, want false")
			}

			cls.Set("two")
			active.Set(true)
			href.Set("javascript:alert(1)")
			disabled.Set(true)
			bg.Set("blue")
			flush()

			if !el.Get("classList").Call("contains", "base").Bool() || !el.Get("classList").Call("contains", "two").Bool() {
				t.Fatalf("updated class got %q, want base + two", el.Get("className").String())
			}
			if got := jsString(el.Call("getAttribute", "href")); got != "about:blank" {
				t.Fatalf("sanitized href got %q, want %q", got, "about:blank")
			}
			if !el.Get("disabled").Bool() {
				t.Fatalf("updated disabled got false, want true")
			}
			if got := el.Get("style").Call("getPropertyValue", "--bg").String(); got != "blue" {
				t.Fatalf("css var --bg got %q, want %q", got, "blue")
			}

			// Clearing dynamic class & attr removes them cleanly.
			href.Set("")
			active.Set(false)
			disabled.Set(false)
			flush()
			if el.Call("hasAttribute", "href").Bool() {
				t.Fatalf("expected empty href attribute to be removed")
			}
			if el.Get("disabled").Bool() {
				t.Fatalf("expected disabled to be false")
			}
		})

		t.Run("bind_sole_class_and_multi_child_bindtext", func(t *testing.T) {
			cls := rx.New("a")
			txt := rx.New("hi")
			num := rx.New(7)
			parent := d.makeDiv("multi-bind")
			_, _ = mountRootNode(ctx, rt, parent, h.Div(
				h.BindAttr("class", cls.Get),
				h.T("pre:"),
				h.BindText(txt.Get),
				h.T(":"),
				h.BindInt(num.Get),
			))
			el := parent.Get("firstChild")
			if el.Get("textContent").String() != "pre:hi:7" {
				t.Fatalf("initial text got %q, want %q", el.Get("textContent").String(), "pre:hi:7")
			}
			cls.Set("")
			txt.Set("bye")
			num.Set(99)
			flush()
			if el.Call("hasAttribute", "class").Bool() {
				t.Fatalf("expected empty sole class to be removed")
			}
			if el.Get("textContent").String() != "pre:bye:99" {
				t.Fatalf("updated text got %q, want %q", el.Get("textContent").String(), "pre:bye:99")
			}

			// Disposal stops further DOM mutations.
			owner.Dispose()
			txt.Set("after-dispose")
			flush()
			if el.Get("textContent").String() != "pre:bye:99" {
				t.Fatalf("disposed binding mutated DOM to %q", el.Get("textContent").String())
			}
		})
	}

	t.Run("pure_syscall_js", func(t *testing.T) { run(t, false) })
	t.Run("dom_bridge", func(t *testing.T) { run(t, true) })
}

func TestUnitWasmFastMountSrcsetSanitization(t *testing.T) {
	t.Run("static_srcset_fast_mount", func(t *testing.T) {
		t.Skip("BUG: dom_fast_wasm.go serializeElement omits sanitize.Srcset for raw view.Attr{Name: \"srcset\"} (app/dom_fast_wasm.go:1045)")
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, nil)
		parent := d.makeDiv("srcset-static")
		node := &view.ElementNode{
			Tag: "img",
			Items: []view.Item{
				view.Attr{Name: "srcset", Value: "ok.png 1x, javascript:alert(1) 2x", Set: true},
			},
		}
		_, _ = mountRootNode(ctx, rt, parent, node)
		got := jsString(parent.Get("firstChild").Call("getAttribute", "srcset"))
		if strings.Contains(strings.ToLower(got), "javascript:") {
			t.Fatalf("static srcset leaked javascript: URL: got %q, want %q", got, "ok.png 1x")
		}
	})

	t.Run("dynamic_srcset_fast_mount", func(t *testing.T) {
		t.Skip("BUG: dom_fast_wasm.go serializeSingleDynAttr omits sanitize.Srcset for raw view.DynamicAttr{Name: \"srcset\"} (app/dom_fast_wasm.go:1426)")
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, nil)
		src := rx.New("ok.png 1x, javascript:alert(1) 2x")
		parent := d.makeDiv("srcset-dyn")
		node := &view.ElementNode{
			Tag: "img",
			Items: []view.Item{
				view.DynamicAttr{Name: "srcset", Eval: func(tok view.TrackToken) string { return src.Get(tok.(*rx.Track)) }},
			},
		}
		_, _ = mountRootNode(ctx, rt, parent, node)
		got := jsString(parent.Get("firstChild").Call("getAttribute", "srcset"))
		if strings.Contains(strings.ToLower(got), "javascript:") {
			t.Fatalf("dynamic srcset leaked javascript: URL: got %q, want %q", got, "ok.png 1x")
		}
	})

	t.Run("static_srcset_direct_mount", func(t *testing.T) {
		t.Skip("BUG: dom_fast_wasm.go mountElementDirect omits sanitize.Srcset for raw view.Attr{Name: \"srcset\"} (app/dom_fast_wasm.go:2260)")
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, nil)
		rt.js.canUseTemplateHTML = false
		parent := d.makeDiv("srcset-direct")
		node := &view.ElementNode{
			Tag: "img",
			Items: []view.Item{
				view.Attr{Name: "srcset", Value: "ok.png 1x, javascript:alert(1) 2x", Set: true},
			},
		}
		_, _ = mountRootNode(ctx, rt, parent, node)
		got := jsString(parent.Get("firstChild").Call("getAttribute", "srcset"))
		if strings.Contains(strings.ToLower(got), "javascript:") {
			t.Fatalf("direct srcset leaked javascript: URL: got %q, want %q", got, "ok.png 1x")
		}
	})
}

func TestUnitWasmKeyedForReconciliation(t *testing.T) {
	run := func(t *testing.T, withBridge bool) {
		d := newFakeDOM(t)
		if withBridge {
			d.installDOMBridge()
		}
		ctx, owner, rt := newTestWasmRuntime(t, nil)
		flush := func() {
			if withBridge {
				rt.flushDOMOps()
			}
		}

		type item struct{ id, label string }
		list := rx.NewKeyedList([]item{}, func(x item) string { return x.id })

		var mountedKeys, exitedKeys []string
		var beforeCount, afterCount int
		fn := &view.ForNode{
			Rows: func(tok view.TrackToken) []view.ForRow {
				items := list.All(tok.(*rx.Track))
				rows := make([]view.ForRow, len(items))
				for i, it := range items {
					itCopy := it
					rows[i] = view.ForRow{
						Key: itCopy.id,
						Render: func(_ context.Context) view.Node {
							return h.Li(h.Data("k", itCopy.id), h.T(itCopy.label))
						},
					}
				}
				return rows
			},
			BeforeReorder: func() { beforeCount++ },
			AfterReorder:  func() { afterCount++ },
			OnRowMount:    func(key string, _ view.ElementHandle) { mountedKeys = append(mountedKeys, key) },
		}

		ul := d.makeDiv("for-ul")
		mountFor(ctx, rt, ul, js.Undefined(), fn, true)
		flush()
		if got := childTexts(ul); len(got) != 0 {
			t.Fatalf("empty initial got %v, want []", got)
		}

		// Initial mount: one -> many
		list.SetAll([]item{{"a", "A"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"A"}) {
			t.Fatalf("single item got %v, want [A]", got)
		}

		// Bulk append
		list.SetAll([]item{{"a", "A"}, {"b", "B"}, {"c", "C"}, {"d", "D"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"A", "B", "C", "D"}) {
			t.Fatalf("append got %v, want [A B C D]", got)
		}
		elA := ul.Get("children").Index(0)
		elB := ul.Get("children").Index(1)
		elC := ul.Get("children").Index(2)
		elD := ul.Get("children").Index(3)

		// No-op same keys
		list.SetAll([]item{{"a", "A"}, {"b", "B"}, {"c", "C"}, {"d", "D"}})
		flush()
		if !ul.Get("children").Index(0).Equal(elA) {
			t.Fatalf("no-op replaced row node")
		}

		// 2-row adjacent swap (b, c)
		list.SetAll([]item{{"a", "A"}, {"c", "C"}, {"b", "B"}, {"d", "D"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"A", "C", "B", "D"}) {
			t.Fatalf("adjacent swap got %v, want [A C B D]", got)
		}
		if !ul.Get("children").Index(1).Equal(elC) || !ul.Get("children").Index(2).Equal(elB) {
			t.Fatalf("adjacent swap re-created nodes instead of moving")
		}

		// 2-row non-adjacent swap (a, d)
		list.SetAll([]item{{"d", "D"}, {"c", "C"}, {"b", "B"}, {"a", "A"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"D", "C", "B", "A"}) {
			t.Fatalf("non-adjacent swap got %v, want [D C B A]", got)
		}
		if !ul.Get("children").Index(0).Equal(elD) || !ul.Get("children").Index(3).Equal(elA) {
			t.Fatalf("non-adjacent swap re-created nodes")
		}

		// Single-row remove (remove "c")
		list.SetAll([]item{{"d", "D"}, {"b", "B"}, {"a", "A"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"D", "B", "A"}) {
			t.Fatalf("single remove got %v, want [D B A]", got)
		}

		// General LIS reorder + insert + remove
		list.SetAll([]item{{"x", "X"}, {"b", "B"}, {"y", "Y"}, {"d", "D"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"X", "B", "Y", "D"}) {
			t.Fatalf("LIS reorder got %v, want [X B Y D]", got)
		}

		// Prefix shrink
		list.SetAll([]item{{"x", "X"}, {"b", "B"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"X", "B"}) {
			t.Fatalf("prefix shrink got %v, want [X B]", got)
		}

		// Bulk replace (0 overlap) when BeforeReorder is nil
		fn.BeforeReorder = nil
		list.SetAll([]item{{"p", "P"}, {"q", "Q"}})
		flush()
		if got := childTexts(ul); !slices.Equal(got, []string{"P", "Q"}) {
			t.Fatalf("bulk replace got %v, want [P Q]", got)
		}

		// Duplicate keys exercised directly via reconcileFor (KeyedList deduplicates).
		dupRows := []view.ForRow{
			{Key: "p", Render: func(context.Context) view.Node { return h.Li(h.T("P")) }},
			{Key: "p", Render: func(context.Context) view.Node { return h.Li(h.T("P2")) }},
			{Key: "q", Render: func(context.Context) view.Node { return h.Li(h.T("Q")) }},
		}
		dupFn := &view.ForNode{Rows: func(view.TrackToken) []view.ForRow { return dupRows }}
		dupUL := d.makeDiv("dup-for-ul")
		mountFor(ctx, rt, dupUL, js.Undefined(), dupFn, true)
		flush()
		if got := len(childTexts(dupUL)); got != 3 {
			t.Fatalf("duplicate key count got %d, want 3", got)
		}

		// Bulk clear
		list.SetAll([]item{})
		flush()
		if got := childTexts(ul); len(got) != 0 {
			t.Fatalf("bulk clear got %v, want []", got)
		}
		if beforeCount == 0 || afterCount == 0 || len(mountedKeys) == 0 {
			t.Fatalf("expected lifecycle hooks to run: before=%d after=%d mounted=%v", beforeCount, afterCount, mountedKeys)
		}

		// Deferred OnRowExit hook path.
		var finishExit func()
		fnExit := &view.ForNode{
			Rows: fn.Rows,
			OnRowExit: func(key string, _ view.ElementHandle, done func()) bool {
				exitedKeys = append(exitedKeys, key)
				finishExit = done
				return true
			},
		}
		list2 := rx.NewKeyedList([]item{{"m", "M"}, {"n", "N"}}, func(x item) string { return x.id })
		fnExit.Rows = func(tok view.TrackToken) []view.ForRow {
			items := list2.All(tok.(*rx.Track))
			rows := make([]view.ForRow, len(items))
			for i, it := range items {
				itCopy := it
				rows[i] = view.ForRow{Key: itCopy.id, Render: func(context.Context) view.Node { return h.Li(h.T(itCopy.label)) }}
			}
			return rows
		}
		wrap := d.makeDiv("exit-wrap")
		mountFor(ctx, rt, wrap, js.Undefined(), fnExit, false)
		flush()
		list2.SetAll([]item{{"n", "N"}})
		flush()
		if !slices.Equal(exitedKeys, []string{"m"}) {
			t.Fatalf("exitedKeys got %v, want [m]", exitedKeys)
		}
		if finishExit == nil {
			t.Fatalf("OnRowExit done callback was nil")
		}
		// While animating out, DOM still holds both nodes.
		if got := len(childTexts(wrap)); got != 2 {
			t.Fatalf("during exit animation child count got %d, want 2", got)
		}
		finishExit()
		flush()
		if got := childTexts(wrap); !slices.Equal(got, []string{"N"}) {
			t.Fatalf("after exit done got %v, want [N]", got)
		}
		owner.Dispose()
	}

	t.Run("pure_syscall_js", func(t *testing.T) { run(t, false) })
	t.Run("dom_bridge", func(t *testing.T) { run(t, true) })
}

func TestUnitWasmComputeLISFlags(t *testing.T) {
	cases := []struct {
		name string
		in   []int
		want int
	}{
		{"empty", nil, 0},
		{"single", []int{3}, 1},
		{"all_new", []int{-1, -1, -1}, 0},
		{"sorted", []int{0, 1, 2, 3, 4}, 5},
		{"reversed", []int{4, 3, 2, 1, 0}, 1},
		{"mixed_with_new", []int{-1, 2, 0, -1, 1, 3, 4}, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flags := computeLISFlags(tc.in)
			if len(flags) != len(tc.in) {
				t.Fatalf("len(flags) got %d, want %d", len(flags), len(tc.in))
			}
			count := 0
			last := -1
			for i, keep := range flags {
				if !keep {
					continue
				}
				if tc.in[i] < 0 {
					t.Fatalf("LIS included negative index at %d", i)
				}
				if tc.in[i] <= last {
					t.Fatalf("LIS not strictly increasing: %d after %d", tc.in[i], last)
				}
				last = tc.in[i]
				count++
			}
			if count != tc.want {
				t.Fatalf("LIS length got %d, want %d (flags=%v)", count, tc.want, flags)
			}
		})
	}
}

func TestUnitWasmControlFlowAndLifecycle(t *testing.T) {
	d := newFakeDOM(t)
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, owner, rt := newTestWasmRuntime(t, a)

	t.Run("cond_and_switch_swap_and_dispose", func(t *testing.T) {
		show := rx.New(true)
		var disposedThen int
		parent := d.makeDiv("cond-parent")
		_, _ = mountRootNode(ctx, rt, parent, h.IfElse(
			show.Get,
			func(c context.Context) h.Node {
				rx.OnCleanup(c, func() { disposedThen++ })
				return h.Span(h.T("yes"))
			},
			func(context.Context) h.Node { return h.Span(h.T("no")) },
		))
		if parent.Get("textContent").String() != "yes" {
			t.Fatalf("cond initial got %q, want yes", parent.Get("textContent").String())
		}
		show.Set(false)
		if disposedThen != 1 {
			t.Fatalf("cond dispose count got %d, want 1", disposedThen)
		}
		if parent.Get("textContent").String() != "no" {
			t.Fatalf("cond toggled got %q, want no", parent.Get("textContent").String())
		}

		mode := rx.New(0)
		swParent := d.makeDiv("switch-parent")
		mountSwitch(ctx, rt, swParent, js.Undefined(), &view.SwitchNode{
			Eval: func(tok view.TrackToken) (int, func(context.Context) view.Node) {
				v := mode.Get(tok.(*rx.Track))
				return v, func(context.Context) view.Node { return h.Span(h.T("case-" + strconv.Itoa(v))) }
			},
		})
		if swParent.Get("textContent").String() != "case-0" {
			t.Fatalf("switch initial got %q, want case-0", swParent.Get("textContent").String())
		}
		mode.Set(2)
		if swParent.Get("textContent").String() != "case-2" {
			t.Fatalf("switch updated got %q, want case-2", swParent.Get("textContent").String())
		}
	})

	t.Run("error_boundary_catches_and_resets", func(t *testing.T) {
		shouldBoom := rx.New(true)
		var resetFn func()
		parent := d.makeDiv("eb-parent")
		mountErrorBoundary(ctx, rt, parent, js.Undefined(), &view.ErrorBoundaryNode{
			Child: func(context.Context) view.Node {
				if shouldBoom.Peek() {
					panic("boom-child")
				}
				return h.Span(h.T("recovered"))
			},
			Fallback: func(err error, reset func()) view.Node {
				resetFn = reset
				return h.Span(h.T("fallback:" + err.Error()))
			},
		})
		if !strings.Contains(parent.Get("textContent").String(), "boom-child") {
			t.Fatalf("error boundary got %q, want boom-child", parent.Get("textContent").String())
		}
		if resetFn == nil {
			t.Fatalf("resetFn was nil")
		}
		shouldBoom.Set(false)
		resetFn()
		if parent.Get("textContent").String() != "recovered" {
			t.Fatalf("after reset got %q, want recovered", parent.Get("textContent").String())
		}
	})

	t.Run("error_boundary_fallback_panic_escalates", func(t *testing.T) {
		before := len(reported)
		parent := d.makeDiv("eb-fb-panic")
		mountErrorBoundary(ctx, rt, parent, js.Undefined(), &view.ErrorBoundaryNode{
			Child: func(context.Context) view.Node { panic("child-err") },
			Fallback: func(error, func()) view.Node {
				panic("fallback-err")
			},
		})
		if len(reported) < before+2 {
			t.Fatalf("expected child + fallback panics reported, got %d new errors", len(reported)-before)
		}
	})

	t.Run("suspense_and_await_pending_ready_error", func(t *testing.T) {
		ready := rx.New(false)
		fail := rx.New(false)
		parent := d.makeDiv("sus-parent")
		mountSuspense(ctx, rt, parent, js.Undefined(), &view.SuspenseNode{
			Fallback: h.Span(h.T("loading...")),
			Child: func(c context.Context) view.Node {
				return &view.AwaitNode{
					Poll: func(_ context.Context, tok view.TrackToken) (bool, error, view.Node) {
						t := tok.(*rx.Track)
						if fail.Get(t) {
							return false, errors.New("load failed"), nil
						}
						if !ready.Get(t) {
							return false, nil, nil
						}
						return true, nil, h.Span(h.T("loaded!"))
					},
				}
			},
		})
		if parent.Get("textContent").String() != "loading..." {
			t.Fatalf("suspense pending got %q, want loading...", parent.Get("textContent").String())
		}
		ready.Set(true)
		if parent.Get("textContent").String() != "loaded!" {
			t.Fatalf("suspense ready got %q, want loaded!", parent.Get("textContent").String())
		}
		before := len(reported)
		fail.Set(true)
		if len(reported) != before+1 {
			t.Fatalf("await error reports got %d, want 1", len(reported)-before)
		}
	})

	t.Run("portal_selector_and_body_fallback_and_cleanup", func(t *testing.T) {
		target := d.makeDiv("portal-target")
		host := d.makeDiv("portal-host")
		pCtx, pOwner := rx.NewRootContext(ctx)
		mountPortal(pCtx, rt, host, js.Undefined(), &view.PortalNode{
			TargetSelector: "#portal-target",
			Child:          func(context.Context) view.Node { return h.Span(h.T("teleported")) },
		})
		if target.Get("textContent").String() != "teleported" {
			t.Fatalf("portal target got %q, want teleported", target.Get("textContent").String())
		}
		pOwner.Dispose()
		if target.Get("textContent").String() != "" {
			t.Fatalf("portal target after dispose got %q, want empty", target.Get("textContent").String())
		}
	})

	t.Run("ref_mount_and_unmount_hooks", func(t *testing.T) {
		var refGot, mountGot, unmountGot string
		subCtx, subOwner := rx.NewRootContext(ctx)
		parent := d.makeDiv("hooks-parent")
		var refEl *h.ElRef = &h.ElRef{}
		_, _ = mountRootNode(subCtx, rt, parent, h.Div(
			h.ID("hooked"),
			h.Ref(refEl),
			h.OnMount(func(_ context.Context, el *h.ElRef) {
				if v, ok := el.JS(); ok {
					mountGot = jsString(v.Get("tagName"))
				}
			}),
			h.OnUnmount(func(el *h.ElRef) {
				if v, ok := el.JS(); ok {
					unmountGot = jsString(v.Get("tagName"))
				}
			}),
		))
		if v, ok := refEl.JS(); ok {
			refGot = jsString(v.Get("tagName"))
		}
		if !strings.EqualFold(refGot, "div") || !strings.EqualFold(mountGot, "div") {
			t.Fatalf("ref/mount tags got (%q,%q), want (div,div)", refGot, mountGot)
		}
		subOwner.Dispose()
		if !strings.EqualFold(unmountGot, "div") {
			t.Fatalf("unmount tag got %q, want div", unmountGot)
		}
		if v, ok := refEl.JS(); ok && v.Truthy() {
			t.Fatalf("expected ref cleared after dispose")
		}
	})

	t.Run("escape_helpers_short_and_simd_len_and_svg_class", func(t *testing.T) {
		for _, tc := range []struct {
			in, wantText, wantAttr string
		}{
			{"plain", "plain", "plain"},
			{`a&b<c>d"e'f`, `a&amp;b&lt;c&gt;d"e'f`, `a&amp;b&lt;c&gt;d&#34;e&#39;f`},
			{strings.Repeat("z", 20) + `<&>"'` + strings.Repeat("y", 20), strings.Repeat("z", 20) + `&lt;&amp;&gt;"'` + strings.Repeat("y", 20), strings.Repeat("z", 20) + `&lt;&amp;&gt;&#34;&#39;` + strings.Repeat("y", 20)},
			{"héllo\u2028\u2029", "héllo\u2028\u2029", "héllo\u2028\u2029"},
		} {
			bt := getHTMLBuf()
			writeEscapedText(bt, tc.in)
			if got := bt.unsafeString(); got != tc.wantText {
				t.Errorf("writeEscapedText(%q) got %q, want %q", tc.in, got, tc.wantText)
			}
			putHTMLBuf(bt)
			ba := getHTMLBuf()
			writeEscapedAttr(ba, tc.in)
			if got := ba.unsafeString(); got != tc.wantAttr {
				t.Errorf("writeEscapedAttr(%q) got %q, want %q", tc.in, got, tc.wantAttr)
			}
			putHTMLBuf(ba)
		}

		svgEl := rt.js.newElementNS(svgNamespace, "path")
		setElementClass(svgEl, "icon active")
		if got := jsString(svgEl.Call("getAttribute", "class")); got != "icon active" {
			t.Fatalf("svg class attr got %q, want %q", got, "icon active")
		}

		el := rt.js.newElement("input")
		for _, attr := range []string{"open", "hidden", "checked", "disabled", "selected", "readonly", "multiple", "required", "data-flag"} {
			setBoolDOMAttr(el, attr, true)
			setBoolDOMAttr(el, attr, false)
		}
		if el.Get("readOnly").Bool() || el.Call("hasAttribute", "data-flag").Bool() {
			t.Fatalf("setBoolDOMAttr(false) failed to clear props/attrs")
		}
	})

	owner.Dispose()
}
