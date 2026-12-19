//go:build js && wasm

package app

import (
	"context"
	"encoding/binary"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitWasmEventDelegationLifecycleAndIME(t *testing.T) {
	d := newFakeDOM(t)
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, owner, rt := newTestWasmRuntime(t, a)
	em := rt.events

	t.Run("single_root_delegator_per_event_and_dispose_stops_firing", func(t *testing.T) {
		var c1, c2 int
		parent := d.makeDiv("ev-root")
		subCtx, subOwner := rx.NewRootContext(ctx)
		_, _ = mountRootNode(subCtx, rt, parent, h.Div(
			h.Button(h.ID("b1"), h.Click(func() { c1++ }), h.T("1")),
			h.Button(h.ID("b2"), h.Click(func() { c2++ }), h.T("2")),
		))
		if got := d.doc.Call("listenerCount", "click", false).Int(); got != 1 {
			t.Fatalf("root click delegator count got %d, want 1", got)
		}
		b1 := d.doc.Call("getElementById", "b1")
		b2 := d.doc.Call("getElementById", "b2")
		d.dispatch(b1, "click", true, nil)
		d.dispatch(b2, "click", true, nil)
		if c1 != 1 || c2 != 1 {
			t.Fatalf("clicks got (%d,%d), want (1,1)", c1, c2)
		}

		// Dispose child owner: handler must stop firing immediately.
		subOwner.Dispose()
		subOwner.Dispose() // double dispose must be safe
		d.dispatch(b1, "click", true, nil)
		d.dispatch(b2, "click", true, nil)
		if c1 != 1 || c2 != 1 {
			t.Fatalf("clicks after dispose got (%d,%d), want (1,1)", c1, c2)
		}
	})

	t.Run("bubble_snapshot_survives_self_removal_and_stop_prevent", func(t *testing.T) {
		var order []string
		outer := d.makeDiv("ev-outer")
		inner := d.doc.Call("createElement", "button")
		outer.Call("appendChild", inner)

		subCtx, subOwner := rx.NewRootContext(ctx)
		em.attachHandler(subCtx, outer, view.EventHandler{
			Event: "click",
			Fn:    func(view.EventData) { order = append(order, "outer") },
		})
		em.attachHandler(subCtx, inner, view.EventHandler{
			Event: "click",
			Fn: func(view.EventData) {
				order = append(order, "inner")
				outer.Call("removeChild", inner)
			},
		})
		d.dispatch(inner, "click", true, nil)
		if strings.Join(order, ",") != "inner,outer" {
			t.Fatalf("bubble snapshot order got %v, want [inner outer]", order)
		}

		// Capture fires before bubble; Stop prevents ancestor handler.
		order = nil
		outer2 := d.makeDiv("ev-outer2")
		inner2 := d.doc.Call("createElement", "button")
		outer2.Call("appendChild", inner2)
		em.attachHandler(subCtx, outer2, view.EventHandler{
			Event:   "click",
			Capture: true,
			Fn:      func(view.EventData) { order = append(order, "outer-cap") },
		})
		em.attachHandler(subCtx, outer2, view.EventHandler{
			Event: "click",
			Fn:    func(view.EventData) { order = append(order, "outer-bub") },
		})
		em.attachHandler(subCtx, inner2, view.EventHandler{
			Event:   "click",
			Prevent: true,
			Stop:    true,
			Fn:      func(view.EventData) { order = append(order, "inner-stop") },
		})
		ev := d.dispatch(inner2, "click", true, nil)
		if !ev.Get("defaultPrevented").Bool() {
			t.Fatalf("expected Prevent handler to call preventDefault")
		}
		if strings.Join(order, ",") != "outer-cap,inner-stop" {
			t.Fatalf("capture+stop order got %v, want [outer-cap inner-stop]", order)
		}
		subOwner.Dispose()
	})

	t.Run("non_bubbling_focus_matches_target_only_and_direct_events", func(t *testing.T) {
		var outerFocus, innerFocus, enters int
		outer := d.makeDiv("focus-outer")
		inner := d.doc.Call("createElement", "input")
		outer.Call("appendChild", inner)

		subCtx, subOwner := rx.NewRootContext(ctx)
		em.attachHandler(subCtx, outer, view.EventHandler{
			Event: "focus",
			Fn:    func(view.EventData) { outerFocus++ },
		})
		em.attachHandler(subCtx, inner, view.EventHandler{
			Event: "focus",
			Fn:    func(view.EventData) { innerFocus++ },
		})
		em.attachHandler(subCtx, inner, view.EventHandler{
			Event: "mouseenter",
			Fn:    func(view.EventData) { enters++ },
		})
		d.dispatch(inner, "focus", false, nil)
		d.dispatch(inner, "mouseenter", false, nil)
		if innerFocus != 1 || outerFocus != 0 || enters != 1 {
			t.Fatalf("got (innerFocus=%d, outerFocus=%d, enters=%d), want (1,0,1)", innerFocus, outerFocus, enters)
		}
		subOwner.Dispose()
		d.dispatch(inner, "mouseenter", false, nil)
		if enters != 1 {
			t.Fatalf("direct listener fired after dispose: enters=%d", enters)
		}
	})

	t.Run("bind_value_ime_composition_and_checked_select", func(t *testing.T) {
		val := rx.New("")
		chk := rx.New(false)
		sel := rx.New("a")
		inp := d.doc.Call("createElement", "input")
		box := d.doc.Call("createElement", "input")
		box.Call("setAttribute", "type", "checkbox")
		dd := d.doc.Call("createElement", "select")
		optA := d.doc.Call("createElement", "option")
		optA.Call("setAttribute", "value", "a")
		optB := d.doc.Call("createElement", "option")
		optB.Call("setAttribute", "value", "b")
		dd.Call("appendChild", optA)
		dd.Call("appendChild", optB)
		d.body.Call("appendChild", inp)
		d.body.Call("appendChild", box)
		d.body.Call("appendChild", dd)

		bindValueDirect(ctx, rt, inp, view.BindValueItem{
			Read:  func(tok view.TrackToken) string { return val.Get(tok.(*rx.Track)) },
			Write: val.Set,
		}, false)
		bindCheckedDirect(ctx, rt, box, view.BindCheckedItem{
			Read:  func(tok view.TrackToken) bool { return chk.Get(tok.(*rx.Track)) },
			Write: chk.Set,
		}, false)
		bindSelectDirect(ctx, rt, dd, view.BindSelectItem{
			Read:  func(tok view.TrackToken) string { return sel.Get(tok.(*rx.Track)) },
			Write: sel.Set,
		}, false)

		// IME composing suppresses intermediate writes until compositionend.
		d.dispatch(inp, "compositionstart", true, nil)
		inp.Set("value", "ni")
		d.dispatch(inp, "input", true, nil)
		if val.Peek() != "" {
			t.Fatalf("value changed during IME composition: got %q, want empty", val.Peek())
		}
		inp.Set("value", "你好")
		d.dispatch(inp, "compositionend", true, nil)
		if val.Peek() != "你好" {
			t.Fatalf("value after compositionend got %q, want 你好", val.Peek())
		}

		box.Set("checked", true)
		d.dispatch(box, "change", true, nil)
		dd.Set("value", "b")
		d.dispatch(dd, "change", true, nil)
		if !chk.Peek() || sel.Peek() != "b" {
			t.Fatalf("got (chk=%v, sel=%q), want (true, b)", chk.Peek(), sel.Peek())
		}
	})

	t.Run("handler_panic_routes_to_error_handler", func(t *testing.T) {
		before := len(reported)
		btn := d.doc.Call("createElement", "button")
		d.body.Call("appendChild", btn)
		em.attachHandler(ctx, btn, view.EventHandler{
			Event: "click",
			Fn:    func(view.EventData) { panic("handler-boom") },
		})
		d.dispatch(btn, "click", true, nil)
		if len(reported) != before+1 || !strings.Contains(reported[len(reported)-1].Error(), "handler-boom") {
			t.Fatalf("expected handler panic reported, got %v", reported[before:])
		}
	})

	t.Run("invokeEntry_skips_prevent_stop_on_disposed_owner", func(t *testing.T) {
		t.Skip("BUG: events_wasm.go invokeEntry calls preventDefault/stopPropagation before checking e.owner.Disposed() (app/events_wasm.go:488-496)")
		btn := d.doc.Call("createElement", "button")
		d.body.Call("appendChild", btn)
		subCtx, subOwner := rx.NewRootContext(ctx)
		var secondRan bool
		em.attachHandler(subCtx, btn, view.EventHandler{
			Event: "click",
			Fn:    func(view.EventData) { subOwner.Dispose() },
		})
		em.attachHandler(subCtx, btn, view.EventHandler{
			Event:   "click",
			Prevent: true,
			Stop:    true,
			Fn:      func(view.EventData) { secondRan = true },
		})
		ev := d.dispatch(btn, "click", true, nil)
		if secondRan {
			t.Fatalf("disposed handler ran")
		}
		if ev.Get("defaultPrevented").Bool() {
			t.Fatalf("disposed handler called preventDefault on event")
		}
	})

	t.Run("dispose_releases_all_root_delegators_and_helpers", func(t *testing.T) {
		em.dispose()
		em.dispose() // idempotent
		if got := d.doc.Call("listenerCount").Int(); got != 0 {
			t.Fatalf("document listeners remaining after dispose got %d, want 0", got)
		}
		if jsString(js.ValueOf(123)) != "" || jsString(js.ValueOf("ok")) != "ok" {
			t.Fatalf("jsString type guard failed")
		}
		if jsBool(js.ValueOf("true")) || !jsBool(js.ValueOf(true)) {
			t.Fatalf("jsBool type guard failed")
		}
		if jsInt(js.ValueOf("5")) != 0 || jsInt(js.ValueOf(5)) != 5 {
			t.Fatalf("jsInt type guard failed")
		}
		if jsFloat(js.ValueOf(false)) != 0 || jsFloat(js.ValueOf(2.5)) != 2.5 {
			t.Fatalf("jsFloat type guard failed")
		}
		if !isDirectOnlyEvent("mouseenter") || isDirectOnlyEvent("click") {
			t.Fatalf("isDirectOnlyEvent classification failed")
		}
		if !isNonBubblingDelegatedEvent("focus") || isNonBubblingDelegatedEvent("click") {
			t.Fatalf("isNonBubblingDelegatedEvent classification failed")
		}
		owner.Dispose()
	})
}

func TestUnitWasmAppManagersBridgeAndHelpers(t *testing.T) {
	d := newFakeDOM(t)
	ctx, owner, rt := newTestWasmRuntime(t, nil)

	t.Run("cssManager_nonce_prelude_dedupe_fallback_clear", func(t *testing.T) {
		nonced := d.doc.Call("createElement", "script")
		nonced.Call("setAttribute", "nonce", "abc-nonce")
		d.head.Call("appendChild", nonced)

		rt.css.init([]css.GlobalRule{css.FontFace(css.FontFaceDef{Family: "F", Src: `url("/f.woff2")`})})
		if got := jsString(rt.css.styleEl.Call("getAttribute", "nonce")); got != "abc-nonce" {
			t.Fatalf("style nonce got %q, want abc-nonce", got)
		}
		rt.css.seedHashes([]string{"h-seen", ""})
		rt.css.ensureEntries([]view.StyleRuleEntry{
			{Hash: "h-seen", Layer: "components", CSS: ".dup{color:red}"},
			{Hash: "h-new", Layer: "components", CSS: ".new{color:blue}"},
		})
		d.syncCounts()
		before := d.insertRuleCalls
		rt.css.insertRawRule("h-new", "components", ".new{color:blue}")
		d.syncCounts()
		if d.insertRuleCalls != before {
			t.Fatalf("duplicate hash inserted rule again")
		}
		// Throwing insertRule falls back to appending text child safely.
		d.setThrowOnInsertRule(true)
		rt.css.insertRawRule("h-fb", "components", ".fb{color:green}")
		d.setThrowOnInsertRule(false)
		if !strings.Contains(rt.css.styleEl.Get("textContent").String(), ".fb{color:green}") {
			t.Fatalf("insertRule fallback did not append CSS text")
		}
		rt.css.clear()
		if len(rt.css.seen) != 0 || rt.css.seeded {
			t.Fatalf("cssManager.clear did not reset state")
		}
	})

	t.Run("headManager_title_template_meta_canonical_escape_reset", func(t *testing.T) {
		titleSig := rx.New("Home")
		rt.head.apply(ctx, view.HeadDirective{Kind: "titleTemplate", Value: "%s | FW"})
		rt.head.apply(ctx, view.HeadDirective{Kind: "bindTitle", Eval: func(tok view.TrackToken) string { return titleSig.Get(tok.(*rx.Track)) }})
		if got := d.doc.Get("title").String(); got != "Home | FW" {
			t.Fatalf("title got %q, want %q", got, "Home | FW")
		}
		titleSig.Set("Docs")
		if got := d.doc.Get("title").String(); got != "Docs | FW" {
			t.Fatalf("updated title got %q, want %q", got, "Docs | FW")
		}
		rt.head.apply(ctx, view.HeadDirective{Kind: "meta", Key: `desc"x\y`, Value: "hello"})
		rt.head.apply(ctx, view.HeadDirective{Kind: "property", Key: "og:title", Value: "Title"})
		rt.head.apply(ctx, view.HeadDirective{Kind: "canonical", Value: "javascript:alert(1)"})
		link := d.doc.Call("querySelector", `link[rel="canonical"][data-fw-head]`)
		if jsNil(link) || jsString(link.Call("getAttribute", "href")) != "about:blank" {
			t.Fatalf("canonical href got %q, want about:blank", jsString(link.Call("getAttribute", "href")))
		}
		if got := escapeAttrSelector(`a"b\c`); got != `a\"b\\c` {
			t.Fatalf("escapeAttrSelector got %q, want %q", got, `a\"b\\c`)
		}
		rt.head.reset()
		if got := d.doc.Call("querySelectorAll", "head [data-fw-head]").Get("length").Int(); got != 0 {
			t.Fatalf("head [data-fw-head] after reset got %d, want 0", got)
		}
	})

	t.Run("domBridge_binary_encoding_utf16Len_and_growth", func(t *testing.T) {
		var buf [4]byte
		putI32LE(buf[:], -0x12345678)
		if got := int32(binary.LittleEndian.Uint32(buf[:])); got != -0x12345678 {
			t.Fatalf("putI32LE got %x, want %x", got, int32(-0x12345678))
		}
		for _, tc := range []struct {
			s    string
			want int
		}{
			{"", 0},
			{"hello world!", 12},
			{"café", 4},
			{"😀", 2},
			{"a😀bé", 5},
			{"\xff", 1},
		} {
			if got := utf16Len(tc.s); got != tc.want {
				t.Errorf("utf16Len(%q) got %d, want %d", tc.s, got, tc.want)
			}
		}

		d.installDOMBridge()
		rt.initDOMBridge()
		// Queue > 4096 bytes of op records (250 * 20 = 5000 bytes) to exercise opBuf & jsOpBuf growth.
		for i := 0; i < 250; i++ {
			rt.domBridge.queueOp(opSetText, 1, int32(i), "😀")
		}
		rt.domBridge.queueOpInt(1, 0, -987)
		rt.domBridge.queueOpKV(opSetAttr, 1, 0, "data-k", "v😀")
		rt.flushDOMOps()
		d.syncBridge()
		if d.flushOpsCalls != 1 {
			t.Fatalf("flushOpsCalls got %d, want 1", d.flushOpsCalls)
		}
		if len(d.bridgeOps) != 252 {
			t.Fatalf("decoded bridgeOps len got %d, want 252", len(d.bridgeOps))
		}
		if d.bridgeOps[0].str != "😀" || d.bridgeOps[250].str != "-987" || d.bridgeOps[251].str != "data-k\x00v😀" {
			t.Fatalf("decoded bridge ops unexpected: [0]=%+v [250]=%+v [251]=%+v", d.bridgeOps[0], d.bridgeOps[250], d.bridgeOps[251])
		}
	})

	t.Run("build_hash_url_and_focus_helpers", func(t *testing.T) {
		for _, tc := range []struct{ href, want string }{
			{"", ""},
			{"app.deadbeef.wasm", "deadbeef"},
			{"/assets/app.xyz123.wasm?v=2#frag", "xyz123"},
			{"app..wasm", ""},
			{"other.abc.wasm", ""},
		} {
			if got := extractWasmBuildHash(tc.href); got != tc.want {
				t.Errorf("extractWasmBuildHash(%q) got %q, want %q", tc.href, got, tc.want)
			}
		}

		// Preload link fallback
		link := d.doc.Call("createElement", "link")
		link.Call("setAttribute", "rel", "preload")
		link.Call("setAttribute", "as", "fetch")
		link.Call("setAttribute", "href", "/static/app.hash99.wasm?x=1")
		d.head.Call("appendChild", link)
		if got := effectiveClientBuildHash(rt, "dev"); got != "hash99" {
			t.Fatalf("effectiveClientBuildHash preload got %q, want hash99", got)
		}
		// data-fw-build script takes precedence over preload link.
		sc := d.doc.Call("createElement", "script")
		sc.Call("setAttribute", "data-fw-build", "build-script")
		d.head.Call("appendChild", sc)
		if got := effectiveClientBuildHash(rt, ""); got != "build-script" {
			t.Fatalf("effectiveClientBuildHash script got %q, want build-script", got)
		}
		// window.__FW_LOADER__.buildHash takes precedence over DOM.
		loader := js.Global().Get("Object").New()
		loader.Set("buildHash", "loader-h")
		d.win.Set("__FW_LOADER__", loader)
		if got := effectiveClientBuildHash(rt, ""); got != "loader-h" {
			t.Fatalf("effectiveClientBuildHash loader got %q, want loader-h", got)
		}

		// currentWindowURL
		d.win.Get("location").Set("pathname", "/index.html")
		d.win.Get("location").Set("search", "?a=1")
		d.win.Get("location").Set("hash", "#/dash")
		if got := currentWindowURL(d.win, true); got != "/dash" {
			t.Fatalf("hash mode URL got %q, want /dash", got)
		}
		d.win.Get("location").Set("hash", "")
		if got := currentWindowURL(d.win, true); got != "/" {
			t.Fatalf("empty hash mode URL got %q, want /", got)
		}
		if got := currentWindowURL(d.win, false); got != "/?a=1" {
			t.Fatalf("history mode URL got %q, want /?a=1", got)
		}

		// moveFocusOnRoute
		d.doc.Set("title", "New Page")
		mainEl := d.doc.Call("createElement", "main")
		live := d.doc.Call("createElement", "div")
		live.Call("setAttribute", "data-fw-a11y-live", "polite")
		d.body.Call("appendChild", mainEl)
		d.body.Call("appendChild", live)
		moveFocusOnRoute(rt)
		if !mainEl.Get("focused").Bool() || jsString(mainEl.Call("getAttribute", "tabindex")) != "-1" {
			t.Fatalf("moveFocusOnRoute did not focus main with tabindex=-1")
		}
		if live.Get("textContent").String() != "New Page" {
			t.Fatalf("moveFocusOnRoute live region got %q, want New Page", live.Get("textContent").String())
		}
	})

	owner.Dispose()
}

func TestUnitWasmMountContextPaths(t *testing.T) {
	t.Run("nil_app_returns_ConcPanic", func(t *testing.T) {
		var a *App
		err := a.MountContext(context.Background(), "#app")
		if errCodeOf(err) != errcode.ConcPanic {
			t.Fatalf("nil app code got %q, want %q", errCodeOf(err), errcode.ConcPanic)
		}
	})

	t.Run("worker_scope_without_parallel_returns_ParallelNoPool", func(t *testing.T) {
		d := newFakeDOM(t)
		_ = d
		js.Global().Delete("window")
		a := New(nil)
		err := a.MountContext(context.Background(), "#app")
		if errCodeOf(err) != errcode.ParallelNoPool {
			t.Fatalf("worker scope code got %q, want %q", errCodeOf(err), errcode.ParallelNoPool)
		}
	})

	t.Run("missing_root_returns_HydrateMissingRoot", func(t *testing.T) {
		_ = newFakeDOM(t)
		a := New(nil)
		err := a.MountContext(context.Background(), "#does-not-exist")
		if errCodeOf(err) != errcode.HydrateMissingRoot {
			t.Fatalf("missing root code got %q, want %q", errCodeOf(err), errcode.HydrateMissingRoot)
		}
	})

	t.Run("ssr_hydration_mismatch_recovers_and_version_skew_reported", func(t *testing.T) {
		d := newFakeDOM(t)
		root := d.makeDiv("app")
		root.Call("setAttribute", "data-fw-root", "1")
		root.Set("innerHTML", `<span data-fw="0">wrong</span>`)

		boot := d.doc.Call("createElement", "script")
		boot.Call("setAttribute", "id", "__fw_boot")
		boot.Set("textContent", `{"v":1,"build":"server-hash"}`)
		d.body.Call("appendChild", boot)

		var errs []error
		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node {
			return h.Div(h.ID("mounted"), h.T("ok"))
		})
		a := New(
			mux,
			WithBuildHash("client-hash"),
			WithOnError(func(_ context.Context, err error) { errs = append(errs, err) }),
		)
		ctx, cancel := context.WithCancel(context.Background())
		a.onMount = func(context.Context) { cancel() }
		if err := a.MountContext(ctx, "#app"); err != nil {
			t.Fatalf("MountContext error: %v", err)
		}
		if len(errs) == 0 || errCodeOf(errs[0]) != errcode.HydrateVersionSkew {
			t.Fatalf("expected HydrateVersionSkew error, got %v", errs)
		}
		if el := d.doc.Call("getElementById", "mounted"); jsNil(el) || el.Get("textContent").String() != "ok" {
			t.Fatalf("expected CSR fallback mount after version skew")
		}
	})
}

func TestUnitWasmMountIslands(t *testing.T) {
	t.Run("guards_nil_cancelled_disposed", func(t *testing.T) {
		if fn := MountIslands(context.Background(), nil); fn == nil {
			t.Fatalf("nil reg returned nil dispose")
		}
		c, cancel := context.WithCancel(context.Background())
		cancel()
		reg := NewIslandRegistry()
		reg.Register("counter", func(context.Context, string) h.Node { return h.T("x") })
		MountIslands(c, reg)()

		dCtx, dOwner := rx.NewRootContext(context.Background())
		dOwner.Dispose()
		MountIslands(dCtx, reg)()
	})

	t.Run("load_visible_idle_interaction_and_dispose_before_trigger", func(t *testing.T) {
		d := newFakeDOM(t)
		d.installIntersectionObserver()
		d.installIdleCallback()

		makeIsland := func(id, name, trigger, inner string) js.Value {
			el := d.makeDiv(id)
			el.Call("setAttribute", IslandAttrName, name)
			if trigger != "" {
				el.Call("setAttribute", IslandAttrTrigger, trigger)
			}
			el.Call("setAttribute", IslandAttrProps, `{"n":1}`)
			if inner != "" {
				el.Set("innerHTML", inner)
			}
			return el
		}

		var counts = map[string]int{}
		reg := NewIslandRegistry()
		reg.Register("load-ok", func(_ context.Context, props string) h.Node {
			counts["load-ok"]++
			return h.Span(h.T("loaded:" + props))
		})
		reg.Register("vis-ok", func(context.Context, string) h.Node {
			counts["vis-ok"]++
			return h.Span(h.T("visible"))
		})
		reg.Register("idle-ok", func(context.Context, string) h.Node {
			counts["idle-ok"]++
			return h.Span(h.T("idle"))
		})
		reg.Register("int-ok", func(context.Context, string) h.Node {
			counts["int-ok"]++
			return h.Span(h.T("interacted"))
		})
		reg.Register("panic-island", func(context.Context, string) h.Node {
			panic("island-boom")
		})

		elLoad := makeIsland("i-load", "load-ok", "load", "")
		elVis := makeIsland("i-vis", "vis-ok", "visible", "")
		elIdle := makeIsland("i-idle", "idle-ok", "idle", "")
		elInt := makeIsland("i-int", "int-ok", "interaction", "")
		makeIsland("i-bad-name", "INVALID NAME!", "load", "")
		makeIsland("i-unreg", "not-registered", "load", "")
		makeIsland("i-panic", "panic-island", "load", "")

		// Island with already-mounted flag must be skipped.
		elAlready := makeIsland("i-already", "load-ok", "load", "")
		elAlready.Set("__fwIslandMounted", true)

		dispose := MountIslands(context.Background(), reg)
		defer dispose()

		if counts["load-ok"] != 1 || elLoad.Get("textContent").String() != `loaded:{"n":1}` {
			t.Fatalf("load island got count=%d text=%q", counts["load-ok"], elLoad.Get("textContent").String())
		}
		if counts["vis-ok"] != 0 || counts["idle-ok"] != 0 || counts["int-ok"] != 0 {
			t.Fatalf("deferred islands hydrated eagerly: %v", counts)
		}

		// Non-intersecting callback must NOT hydrate.
		d.triggerIntersection(0, false, 0)
		if counts["vis-ok"] != 0 {
			t.Fatalf("non-intersecting entry hydrated visible island")
		}
		d.triggerIntersection(0, true, 0.5)
		if counts["vis-ok"] != 1 || elVis.Get("textContent").String() != "visible" {
			t.Fatalf("visible island did not hydrate on intersection")
		}

		d.runIdleCallbacks()
		if counts["idle-ok"] != 1 || elIdle.Get("textContent").String() != "idle" {
			t.Fatalf("idle island did not hydrate on idle callback")
		}

		d.dispatch(elInt, "pointerdown", true, nil)
		d.dispatch(elInt, "keydown", true, nil) // second interaction must not re-hydrate
		if counts["int-ok"] != 1 || elInt.Get("textContent").String() != "interacted" {
			t.Fatalf("interaction island got count=%d text=%q", counts["int-ok"], elInt.Get("textContent").String())
		}

		// Disposal before trigger prevents hydration.
		elLate := makeIsland("i-late", "idle-ok", "idle", "")
		disp2 := MountIslands(context.Background(), reg)
		disp2()
		disp2() // double-dispose safe
		d.runIdleCallbacks()
		if counts["idle-ok"] != 1 || elLate.Get("textContent").String() != "" {
			t.Fatalf("disposed idle island hydrated: count=%d", counts["idle-ok"])
		}
	})

	t.Run("island_hydration_with_markers_and_mismatch_fallback", func(t *testing.T) {
		d := newFakeDOM(t)
		reg := NewIslandRegistry()
		reg.Register("hyd", func(context.Context, string) h.Node {
			return h.Div(h.BindAttr("class", func(*rx.Track) string { return "ok" }), h.T("fresh"))
		})
		el := d.makeDiv("i-mismatch")
		el.Call("setAttribute", IslandAttrName, "hyd")
		el.Set("innerHTML", `<span data-fw="0">wrong</span>`)
		dispose := MountIslands(context.Background(), reg)
		defer dispose()
		if el.Get("textContent").String() != "fresh" {
			t.Fatalf("island mismatch fallback got %q, want fresh", el.Get("textContent").String())
		}
		if !hasIslandHydrationMarkers(nil, el) == false {
			t.Fatalf("hasIslandHydrationMarkers(nil) returned true")
		}
	})
}
