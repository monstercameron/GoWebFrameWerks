//go:build js && wasm

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitWasmHydrateMismatchDetailAndBootPayload(t *testing.T) {
	t.Run("findHydrateMismatchDetail", func(t *testing.T) {
		if d := findHydrateMismatchDetail(nil); d != nil {
			t.Fatalf("nil err got %v, want nil", d)
		}
		if d := findHydrateMismatchDetail(errors.New("plain")); d != nil {
			t.Fatalf("plain err got %v, want nil", d)
		}
		base := newHydrateMismatch("0.1", "div", "span", "tag mismatch")
		if errCodeOf(base) != errcode.HydrateMismatch {
			t.Fatalf("code got %q, want %q", errCodeOf(base), errcode.HydrateMismatch)
		}
		wrapped := fmt.Errorf("wrap: %w", base)
		got := findHydrateMismatchDetail(wrapped)
		if got == nil || got.nodePath != "0.1" || got.expected != "div" || got.actual != "span" {
			t.Fatalf("wrapped detail got %+v, want 0.1/div/span", got)
		}
		joined := errors.Join(errors.New("other"), base)
		if got := findHydrateMismatchDetail(joined); got == nil || got.reason != "tag mismatch" {
			t.Fatalf("joined detail got %+v, want reason=tag mismatch", got)
		}
	})

	t.Run("parseBootPayload", func(t *testing.T) {
		d := newFakeDOM(t)
		var errs []error
		a := &App{onError: func(_ context.Context, err error) { errs = append(errs, err) }}
		_, _, rt := newTestWasmRuntime(t, a)

		// Missing __fw_boot
		if _, ok := parseBootPayload(rt); ok {
			t.Fatalf("expected ok=false when __fw_boot missing")
		}

		// Empty __fw_boot
		script := d.doc.Call("createElement", "script")
		script.Call("setAttribute", "id", "__fw_boot")
		script.Set("textContent", "   ")
		d.body.Call("appendChild", script)
		if _, ok := parseBootPayload(rt); ok {
			t.Fatalf("expected ok=false when __fw_boot blank")
		}

		// Corrupt JSON -> FW-HYD-BOOT-CORRUPT
		script.Set("textContent", "{not-json")
		if _, ok := parseBootPayload(rt); ok {
			t.Fatalf("expected ok=false on corrupt JSON")
		}
		if len(errs) != 1 || errCodeOf(errs[0]) != errcode.HydrateBootCorrupt {
			t.Fatalf("corrupt boot errors got %v, want code %s", errs, errcode.HydrateBootCorrupt)
		}

		// Non-object JSON primitive
		errs = nil
		script.Set("textContent", "42")
		if _, ok := parseBootPayload(rt); ok {
			t.Fatalf("expected ok=false on primitive JSON")
		}
		if len(errs) != 1 || errCodeOf(errs[0]) != errcode.HydrateBootCorrupt {
			t.Fatalf("primitive boot errors got %v, want code %s", errs, errcode.HydrateBootCorrupt)
		}

		// Valid full payload
		script.Set("textContent", `{"v":1,"build":"abc123","locale":"en-US","css":["h1","h2",""],"flags":{"beta":true,"off":false},"resources":{"user":{"name":"Ada"}},"route":{"loaders":{"/home":{"ok":true}}}}`)
		bd, ok := parseBootPayload(rt)
		if !ok {
			t.Fatalf("expected ok=true on valid boot payload")
		}
		if bd.v != 1 || bd.build != "abc123" || bd.locale != "en-US" {
			t.Fatalf("boot scalar fields got %+v", bd)
		}
		if !slices.Equal(bd.css, []string{"h1", "h2"}) {
			t.Fatalf("boot.css got %v, want [h1 h2]", bd.css)
		}
		if !bd.flags["beta"] || bd.flags["off"] {
			t.Fatalf("boot.flags got %v", bd.flags)
		}
		if string(bd.resources["user"]) != `{"name":"Ada"}` {
			t.Fatalf("boot.resources[user] got %q", string(bd.resources["user"]))
		}
		if string(bd.routeLoaders["/home"]) != `{"ok":true}` {
			t.Fatalf("boot.routeLoaders[/home] got %q", string(bd.routeLoaders["/home"]))
		}
	})

	t.Run("withDOMPersistBag", func(t *testing.T) {
		d := newFakeDOM(t)
		ctx, _, rt := newTestWasmRuntime(t, nil)
		// Missing script returns original ctx without lazy source.
		c1 := withDOMPersistBag(ctx, rt)
		if _, ok := rxinternal.LazyPersistSourceFromContext(c1); ok {
			t.Fatalf("expected no persist source when script missing")
		}
		el := d.doc.Call("createElement", "script")
		el.Call("setAttribute", "id", "__fw_persist__")
		el.Set("textContent", `{"count":5}`)
		d.body.Call("appendChild", el)
		c2 := withDOMPersistBag(ctx, rt)
		src, ok := rxinternal.LazyPersistSourceFromContext(c2)
		if !ok || src == nil || src.Raw != `{"count":5}` {
			t.Fatalf("persist source got (%v, %v), want raw payload", src, ok)
		}
	})

	t.Run("isStaticSubtree_and_isSelectDirty", func(t *testing.T) {
		// hasStaticResumeMarker was replaced by the subtree-level isStaticSubtree
		// (app/hydrate_scan.go): a subtree is a hydration boundary only when it has
		// no bindings, handlers, refs or head directives anywhere below it.
		staticEl := &view.ElementNode{
			Tag: "section",
			Items: []view.Item{
				view.Attr{Name: "data-fw-static", Value: "1", Set: true},
				view.TextNode{Content: "static"},
			},
		}
		if !isStaticSubtree(staticEl, 0) {
			t.Fatalf("static element subtree returned false")
		}
		dynEl := &view.ElementNode{
			Tag: "section",
			Items: []view.Item{
				view.Attr{Name: "data-fw-static", Value: "1", Set: true},
				view.DynamicAttr{Name: "title"},
			},
		}
		if isStaticSubtree(dynEl, 0) {
			t.Fatalf("dynamic element subtree returned true")
		}

		d := newFakeDOM(t)
		sel := d.doc.Call("createElement", "select")
		opt1 := d.doc.Call("createElement", "option")
		opt1.Call("setAttribute", "value", "a")
		opt1.Set("defaultSelected", true)
		opt1.Set("selected", true)
		opt2 := d.doc.Call("createElement", "option")
		opt2.Call("setAttribute", "value", "b")
		opt2.Set("defaultSelected", false)
		opt2.Set("selected", false)
		sel.Call("appendChild", opt1)
		sel.Call("appendChild", opt2)
		if isSelectDirty(sel) {
			t.Fatalf("clean select reported dirty")
		}
		opt2.Set("selected", true)
		if !isSelectDirty(sel) {
			t.Fatalf("dirty select reported clean")
		}
	})
}

func TestUnitWasmHydrateMatchingMarkupReusesNodes(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)

	count := rx.New(10)
	label := rx.New("Hello")
	cls := rx.New("on")
	var clicks int

	tree := func() h.Node {
		return h.Div(
			h.ID("wrap"),
			h.BindAttr("class", cls.Get),
			h.Span(h.BindText(label.Get)),
			h.Span(h.BindInt(count.Get)),
			h.Button(h.Click(func() { clicks++ }), h.T("inc")),
		)
	}

	ssrHTML := `<div id="wrap" class="on" data-fw="0"><span><!--$1-->Hello<!--/1--></span><span><!--$2-->10<!--/2--></span><button data-fw="3">inc</button></div>`
	root := d.makeDiv("app")
	root.Set("innerHTML", ssrHTML)

	origDiv := root.Get("firstChild")
	origSpanText := origDiv.Get("children").Index(0)
	origSpanInt := origDiv.Get("children").Index(1)
	origBtn := origDiv.Get("children").Index(2)

	d.resetCounts()
	if err := hydrateRoot(ctx, rt, root, tree()); err != nil {
		t.Fatalf("hydrateRoot failed: %v", err)
	}
	d.syncCounts()
	if d.createElementCalls != 0 || d.createTextCalls != 0 {
		t.Fatalf("hydration re-created DOM nodes: elems=%d texts=%d, want 0/0", d.createElementCalls, d.createTextCalls)
	}
	if !root.Get("firstChild").Equal(origDiv) ||
		!origDiv.Get("children").Index(0).Equal(origSpanText) ||
		!origDiv.Get("children").Index(1).Equal(origSpanInt) ||
		!origDiv.Get("children").Index(2).Equal(origBtn) {
		t.Fatalf("hydration did not preserve exact existing DOM node identity")
	}

	// Reactive updates mutate the attached SSR nodes in place.
	count.Set(25)
	label.Set("World")
	cls.Set("off")
	if origSpanText.Get("textContent").String() != "World" ||
		origSpanInt.Get("textContent").String() != "25" ||
		origDiv.Get("className").String() != "off" {
		t.Fatalf("hydrated updates got (%q,%q,%q), want (World,25,off)",
			origSpanText.Get("textContent").String(),
			origSpanInt.Get("textContent").String(),
			origDiv.Get("className").String())
	}

	// Delegated click fires once on hydrated button.
	d.dispatch(origBtn, "click", true, nil)
	if clicks != 1 {
		t.Fatalf("hydrated button clicks got %d, want 1", clicks)
	}
	owner.Dispose()
}

func TestUnitWasmHydrateMismatchRecoveryAndObserver(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)

	var fallbackEvents []HydrationFallbackEvent
	prevStop := SetHydrationFallbackObserver(func(ev HydrationFallbackEvent) {
		fallbackEvents = append(fallbackEvents, ev)
	})
	t.Cleanup(prevStop)

	cases := []struct {
		name     string
		ssrHTML  string
		node     h.Node
		wantCode errcode.Code
	}{
		{
			name:     "tag_mismatch",
			ssrHTML:  `<span data-fw="0">x</span>`,
			node:     h.Div(h.BindAttr("class", func(*rx.Track) string { return "a" })),
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_element",
			ssrHTML:  `<div></div>`,
			node:     h.Div(h.BindAttr("class", func(*rx.Track) string { return "a" })),
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_bind_text_markers",
			ssrHTML:  `<div>plain</div>`,
			node:     h.BindText(func(*rx.Track) string { return "hi" }),
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_cond_markers",
			ssrHTML:  `<div></div>`,
			node:     h.If(func(*rx.Track) bool { return true }, func(context.Context) h.Node { return h.T("x") }),
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_switch_markers",
			ssrHTML:  `<div></div>`,
			node:     &view.SwitchNode{Eval: func(view.TrackToken) (int, func(context.Context) view.Node) { return 0, nil }},
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_for_markers",
			ssrHTML:  `<ul></ul>`,
			node:     &view.ForNode{Rows: func(view.TrackToken) []view.ForRow { return nil }},
			wantCode: errcode.HydrateMismatch,
		},
		{
			name:     "missing_error_boundary_markers",
			ssrHTML:  `<div></div>`,
			node:     &view.ErrorBoundaryNode{Child: func(context.Context) view.Node { return h.T("ok") }},
			wantCode: errcode.HydrateMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(fallbackEvents)
			root := d.makeDiv("mismatch-" + tc.name)
			root.Set("innerHTML", tc.ssrHTML)
			err := hydrateRoot(ctx, rt, root, tc.node)
			if err == nil {
				t.Fatalf("expected hydration mismatch error, got nil")
			}
			if got := errCodeOf(err); got != tc.wantCode {
				t.Fatalf("error code got %q, want %q (err=%v)", got, tc.wantCode, err)
			}
			if len(fallbackEvents) != before+1 {
				t.Fatalf("observer events got %d, want %d", len(fallbackEvents)-before, 1)
			}
		})
	}

	t.Run("cond_inner_mismatch_falls_back_in_place", func(t *testing.T) {
		var reported []error
		a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
		c2, _, rt2 := newTestWasmRuntime(t, a)
		root := d.makeDiv("cond-fallback")
		// Valid Cond outer markers, but wrong inner tag for dynamic child.
		root.Set("innerHTML", `<!--$0--><span data-fw="0.0">wrong</span><!--/0-->`)
		err := hydrateRoot(c2, rt2, root, h.If(
			func(*rx.Track) bool { return true },
			func(context.Context) h.Node {
				return h.Div(h.BindAttr("class", func(*rx.Track) string { return "ok" }), h.T("recovered"))
			},
		))
		if err != nil {
			t.Fatalf("expected Cond inner mismatch to recover cleanly, got %v", err)
		}
		if len(reported) != 1 || errCodeOf(reported[0]) != errcode.HydrateMismatch {
			t.Fatalf("expected 1 HydrateMismatch report, got %v", reported)
		}
		if got := root.Get("textContent").String(); got != "recovered" {
			t.Fatalf("recovered text got %q, want recovered", got)
		}
	})
}

func TestUnitWasmHydrateForBatchAndChunked(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)

	t.Run("tryHydrateForBatch_matches_SSR_and_updates_in_place", func(t *testing.T) {
		type row struct {
			id     int
			key    string
			name   string
			active bool
		}
		list := rx.NewKeyedList([]row{
			{1, "r1", "Alpha & <1>", true},
			{2, "r2", "Beta \"2\"", false},
			{3, "r3", "Gamma", true},
		}, func(r row) string { return r.key })
		activeDecl := css.Color("#047857")
		build := func() h.Node {
			return h.Tbody(h.For(list, func(_ context.Context, item rx.Read[row], _ rx.Read[int]) h.Node {
				return h.Tr(
					h.Attr("data-id", item.Peek().key),
					h.BindAttr("data-name", func(tr *rx.Track) string { return item.Get(tr).name }),
					css.When(func(tr *rx.Track) bool { return item.Get(tr).active }, activeDecl),
					h.Td(h.BindInt(func(tr *rx.Track) int { return item.Get(tr).id })),
					h.Td(h.BindText(func(tr *rx.Track) string { return item.Get(tr).name })),
					h.Td(h.T("static")),
				)
			}))
		}
		ssrHTML := `<tbody><!--$0-->` +
			`<!--$0:K:r1--><tr data-id="r1" data-name="Alpha &amp; &lt;1&gt;" data-fw="0:K:r1.0"><td><!--$0:K:r1.1-->1<!--/0:K:r1.1--></td><td><!--$0:K:r1.2-->Alpha &amp; &lt;1&gt;<!--/0:K:r1.2--></td><td>static</td></tr><!--/0:K-->` +
			`<!--$0:K:r2--><tr data-id="r2" data-name="Beta &#34;2&#34;" data-fw="0:K:r2.0"><td><!--$0:K:r2.1-->2<!--/0:K:r2.1--></td><td><!--$0:K:r2.2-->Beta &#34;2&#34;<!--/0:K:r2.2--></td><td>static</td></tr><!--/0:K-->` +
			`<!--$0:K:r3--><tr data-id="r3" data-name="Gamma" data-fw="0:K:r3.0"><td><!--$0:K:r3.1-->3<!--/0:K:r3.1--></td><td><!--$0:K:r3.2-->Gamma<!--/0:K:r3.2--></td><td>static</td></tr><!--/0:K-->` +
			`<!--/0--></tbody>`
		root := d.makeDiv("batch-for-root")
		root.Set("innerHTML", ssrHTML)
		origRow0 := root.Get("firstChild").Get("children").Index(0)

		d.resetCounts()
		if err := hydrateRoot(ctx, rt, root, build()); err != nil {
			t.Fatalf("hydrateRoot For batch failed: %v", err)
		}
		d.syncCounts()
		if d.createElementCalls != 0 {
			t.Fatalf("batch For hydration re-created %d elements, want 0", d.createElementCalls)
		}
		if !root.Get("firstChild").Get("children").Index(0).Equal(origRow0) {
			t.Fatalf("row 0 element identity changed")
		}
		// Update single row in place.
		list.SetAll([]row{
			{10, "r1", "Updated", false},
			{2, "r2", "Beta \"2\"", false},
			{3, "r3", "Gamma", true},
		})
		if got := origRow0.Get("children").Index(0).Get("textContent").String(); got != "10" {
			t.Fatalf("updated row0 int got %q, want 10", got)
		}
		if got := origRow0.Get("children").Index(1).Get("textContent").String(); got != "Updated" {
			t.Fatalf("updated row0 text got %q, want Updated", got)
		}
	})

	t.Run("tryHydrateForBatch_rollback_on_mismatch_and_fallback_rebuild", func(t *testing.T) {
		var reported []error
		a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
		c2, _, rt2 := newTestWasmRuntime(t, a)
		list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })
		build := func() h.Node {
			return h.Ul(h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
				return h.Li(h.BindText(item.Get))
			}))
		}
		root := d.makeDiv("for-rollback")
		// Corrupt row markers (out of order / missing b).
		root.Set("innerHTML", `<ul><!--$0--><!--$0:K:b--><li>b</li><!--/0:K--><!--$0:K:a--><li>a</li><!--/0:K--><!--/0--></ul>`)
		if err := hydrateRoot(c2, rt2, root, build()); err != nil {
			t.Fatalf("hydrateRoot should recover via fallbackRebuildForRows, got %v", err)
		}
		if len(reported) == 0 || errCodeOf(reported[0]) != errcode.HydrateMismatch {
			t.Fatalf("expected HydrateMismatch report, got %v", reported)
		}
		if got := childTexts(root.Get("firstChild")); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("rebuilt rows got %v, want [a b]", got)
		}
	})

	t.Run("hydrateForInitialRowsChunked_over_64_rows_flush_on_update", func(t *testing.T) {
		const n = 75
		items := make([]string, n)
		for i := range items {
			items[i] = "r" + strconv.Itoa(i)
		}
		list := rx.NewKeyedList(items, func(s string) string { return s })
		build := func() h.Node {
			return h.Ul(h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
				return h.Li(h.BindText(item.Get))
			}))
		}
		var sb strings.Builder
		sb.WriteString("<ul><!--$0-->")
		for _, k := range items {
			sb.WriteString("<!--$0:K:")
			sb.WriteString(k)
			sb.WriteString("--><li><!--$0:K:")
			sb.WriteString(k)
			sb.WriteString(".0-->")
			sb.WriteString(k)
			sb.WriteString("<!--/0:K:")
			sb.WriteString(k)
			sb.WriteString(".0--></li><!--/0:K-->")
		}
		sb.WriteString("<!--/0--></ul>")
		ssrHTML := sb.String()
		root := d.makeDiv("chunked-for")
		root.Set("innerHTML", ssrHTML)
		ul := root.Get("firstChild")
		// Prepend a dummy text node so tryHydrateForBatch skips and chunked path runs.
		ul.Call("insertBefore", d.doc.Call("createTextNode", " "), ul.Get("firstChild"))

		if err := hydrateRoot(ctx, rt, root, build()); err != nil {
			t.Fatalf("chunked hydrateRoot failed: %v", err)
		}
		if len(d.timers) == 0 {
			t.Fatalf("expected chunked hydration to schedule setTimeout for tail rows")
		}
		// Triggering a reactive update before timer fires must flush remaining rows synchronously.
		next := append(slices.Clone(items), "r75")
		list.SetAll(next)
		if got := len(childTexts(ul)); got != n+1 {
			t.Fatalf("after mid-chunk update row count got %d, want %d", got, n+1)
		}
		if d.runTimers() != 0 {
			t.Fatalf("expected cancelled/flushed chunk timer to have no pending callbacks")
		}
	})

	owner.Dispose()
}

func TestUnitWasmHydrateRawTextFormAdoptionAndStreaming(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)

	t.Run("raw_text_textarea_reactive_update", func(t *testing.T) {
		msg := rx.New("init")
		count := rx.New(3)
		build := func() h.Node {
			return h.Textarea(h.BindText(msg.Get), h.T("-"), h.BindInt(count.Get))
		}
		ssrHTML := `<textarea data-fw="0">init-3</textarea>`
		root := d.makeDiv("rawtext-root")
		root.Set("innerHTML", ssrHTML)
		if err := hydrateRoot(ctx, rt, root, build()); err != nil {
			t.Fatalf("raw text hydrateRoot failed: %v", err)
		}
		ta := root.Get("firstChild")
		msg.Set("next")
		count.Set(9)
		if got := ta.Get("textContent").String(); got != "next-9" {
			t.Fatalf("textarea textContent got %q, want next-9", got)
		}
	})

	t.Run("form_dirty_value_and_checked_adoption", func(t *testing.T) {
		name := rx.New("server")
		agree := rx.New(false)
		root := d.makeDiv("form-adopt")
		root.Set("innerHTML", `<input data-fw="0" value="server"><input data-fw="1" type="checkbox">`)
		inp := root.Get("children").Index(0)
		chk := root.Get("children").Index(1)
		// Simulate user typing/checking before Wasm finishes hydrating.
		inp.Set("value", "user-typed")
		chk.Set("checked", true)

		err := hydrateRoot(ctx, rt, root, h.Fragment(
			h.Input(h.BindValue(name)),
			h.Input(h.Type("checkbox"), h.BindChecked(agree)),
		))
		if err != nil {
			t.Fatalf("form adoption hydrateRoot failed: %v", err)
		}
		if name.Peek() != "user-typed" {
			t.Fatalf("adopted input value got %q, want user-typed", name.Peek())
		}
		if !agree.Peek() {
			t.Fatalf("adopted checkbox got false, want true")
		}
	})

	t.Run("stream_scripts_css_chunk_hydrator_and_mutation_observer", func(t *testing.T) {
		d.installMutationObserver()
		rt.css.init(nil)
		var hydratedChunk int
		registerChunkHydrator(rt, "c1", func() { hydratedChunk++ })
		registerChunkHydrator(rt, "c2", func() { t.Fatal("c2 should have been unregistered") })
		unregisterChunkHydrator(rt, "c2")
		invokeChunkHydrator(rt, "c2")

		// Pre-existing CSS chunk and resource scripts + suspense placeholder.
		cssScript := d.doc.Call("createElement", "script")
		cssScript.Call("setAttribute", "data-fw-css-chunk", "c1")
		cssScript.Set("textContent", `[{"hash":"ch1","layer":"components","rule":".ch1{color:red}"}]`)
		d.body.Call("appendChild", cssScript)

		resScript := d.doc.Call("createElement", "script")
		resScript.Call("setAttribute", "data-fw-res", "rk1")
		resScript.Set("textContent", `{"ok":true}`)
		d.body.Call("appendChild", resScript)

		susEl := d.doc.Call("createElement", "div")
		susEl.Call("setAttribute", "data-fw-suspense", "c1")
		d.body.Call("appendChild", susEl)

		d.doc.Set("readyState", "loading")
		startStreamObserver(ctx, rt)

		if cssScript.Get("parentNode").Truthy() || resScript.Get("parentNode").Truthy() {
			t.Fatalf("stream scripts were not removed after applying")
		}
		if _, ok := rt.css.seen["ch1"]; !ok {
			t.Fatalf("CSS chunk hash ch1 not recorded in cssManager")
		}
		if raw, ok := rxinternal.BootData(rt.rxRT, "rk1"); !ok || string(raw) != `{"ok":true}` {
			t.Fatalf("stream resource rk1 got (%q,%v), want {\"ok\":true}", string(raw), ok)
		}

		// Deliver template chunk via MutationObserver and finish loading.
		tpl := d.doc.Call("createElement", "template")
		tpl.Call("setAttribute", "data-fw-chunk", "c1")
		tpl.Set("innerHTML", `<p id="streamed">arrived</p>`)
		d.body.Call("appendChild", tpl)
		d.doc.Set("readyState", "complete")
		d.fireMutation(0, tpl)

		if hydratedChunk != 1 {
			t.Fatalf("chunk hydrator calls got %d, want 1", hydratedChunk)
		}
		if el := d.doc.Call("getElementById", "streamed"); jsNil(el) || el.Get("textContent").String() != "arrived" {
			t.Fatalf("streamed template did not replace suspense placeholder")
		}
		if !d.bootstrap.Get("_moRecords").Index(0).Get("disconnected").Bool() {
			t.Fatalf("expected MutationObserver to disconnect once complete with no pending suspense")
		}

		// Invalid CSS chunk JSON must not panic.
		applyCSSChunkJSON(rt, "")
		applyCSSChunkJSON(rt, "{bad")

		// Error template path.
		var streamErrs []error
		rtErr := newWasmRuntime(&App{onError: func(_ context.Context, err error) { streamErrs = append(streamErrs, err) }}, owner)
		errTarget := d.doc.Call("createElement", "div")
		errTarget.Call("setAttribute", "data-fw-suspense", "e1")
		d.body.Call("appendChild", errTarget)
		errTpl := d.doc.Call("createElement", "template")
		errTpl.Call("setAttribute", "data-fw-err", "e1")
		errTpl.Set("innerHTML", "boom")
		d.body.Call("appendChild", errTpl)
		startStreamObserver(ctx, rtErr)
		if errTarget.Get("textContent").String() != "Error loading content" {
			t.Fatalf("error template text got %q, want Error loading content", errTarget.Get("textContent").String())
		}
		if len(streamErrs) != 1 || !strings.Contains(streamErrs[0].Error(), "boom") {
			t.Fatalf("expected deferred suspense error, got %v", streamErrs)
		}
		cleanupStreamHydrators(rt)
		cleanupStreamHydrators(nil)
	})

	t.Run("dom_marker_helpers", func(t *testing.T) {
		p := d.makeDiv("markers")
		o := d.doc.Call("createComment", "$m")
		a := d.doc.Call("createElement", "span")
		b := d.doc.Call("createElement", "em")
		c := d.doc.Call("createComment", "/$m")
		p.Call("appendChild", o)
		p.Call("appendChild", a)
		p.Call("appendChild", b)
		p.Call("appendChild", c)

		found := findClosingCommentAfter(o, "/$m", js.Undefined())
		if !found.Equal(c) {
			t.Fatalf("findClosingCommentAfter did not find closing comment")
		}
		mr := collectNodesBetween(o, c)
		if len(mr.nodes) != 2 {
			t.Fatalf("collectNodesBetween len got %d, want 2", len(mr.nodes))
		}
		removeBetweenMarkers(o, c)
		if got := p.Get("childNodes").Get("length").Int(); got != 2 {
			t.Fatalf("nodes remaining after removeBetweenMarkers got %d, want 2", got)
		}
		removeDOMNode(js.Undefined())
		removeDOMNode(o)
		if got := p.Get("childNodes").Get("length").Int(); got != 1 {
			t.Fatalf("nodes remaining after removeDOMNode got %d, want 1", got)
		}
	})

	owner.Dispose()
}
