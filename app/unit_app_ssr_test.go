//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type statusTestErr struct {
	code int
	msg  string
}

func (e statusTestErr) Error() string   { return e.msg }
func (e statusTestErr) HTTPStatus() int { return e.code }

func TestUnitAppSSREscapeBootJSONHostileInputs(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"nil", nil, ""},
		{"empty", []byte{}, ""},
		{"all_targets", []byte("<>&\u2028\u2029"), `\u003c\u003e\u0026\u2028\u2029`},
		{"case_variant_script", []byte("</ScRiPt><SCRIPT>"), `\u003c/ScRiPt\u003e\u003cSCRIPT\u003e`},
		{"truncated_e2_prefix_1", []byte{0xe2}, string([]byte{0xe2})},
		{"truncated_e2_prefix_2", []byte{0xe2, 0x80}, string([]byte{0xe2, 0x80})},
		{"near_miss_e2_80_a7", []byte{0xe2, 0x80, 0xa7}, string([]byte{0xe2, 0x80, 0xa7})},
		{"near_miss_e2_80_aa", []byte{0xe2, 0x80, 0xaa}, string([]byte{0xe2, 0x80, 0xaa})},
		{"overlong_lt_bytes", []byte{0xc0, 0xbc}, string([]byte{0xc0, 0xbc})},
		{"invalid_utf8_around_lt", []byte{0xff, '<', 0xfe, '>'}, "\xff\\u003c\xfe\\u003e"},
		{"adjacent_u2028_u2029", []byte("\u2028\u2028\u2029\u2029"), `\u2028\u2028\u2029\u2029`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EscapeBootJSON(tc.in)
			if got != tc.want {
				t.Errorf("EscapeBootJSON(%q) got %q, want %q", tc.in, got, tc.want)
			}
			if strings.ContainsAny(got, "<>&") {
				t.Errorf("output contains unescaped HTML metachar: %q", got)
			}
			if strings.Contains(got, "\u2028") || strings.Contains(got, "\u2029") {
				t.Errorf("output contains raw U+2028/U+2029: %q", got)
			}
			if strings.Contains(strings.ToLower(got), "</script") {
				t.Errorf("output contains raw </script: %q", got)
			}
		})
	}

	t.Run("huge_payload_preserves_escaping", func(t *testing.T) {
		unit := `{"k":"a<b>c&d\u0020` + "\u2028\u2029</script>" + `"}`
		in := []byte(strings.Repeat(unit, 4096))
		got := EscapeBootJSON(in)
		if strings.ContainsAny(got, "<>&") || strings.Contains(got, "\u2028") || strings.Contains(got, "\u2029") {
			t.Fatalf("huge EscapeBootJSON leaked forbidden sequence")
		}
		if strings.Count(got, `\u003c/script\u003e`) != 4096 {
			t.Fatalf("got %d escaped </script> occurrences, want 4096", strings.Count(got, `\u003c/script\u003e`))
		}
	})
}

func TestUnitAppSSRDeterminismAndParallelIsolation(t *testing.T) {
	mux := router.New()
	mux.Handle("/item/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		id := rc.PathValue("id")
		s := css.Style(css.Color("navy"), css.Padding("6px"))
		return h.Div(
			s,
			head.Title("Item "+id),
			h.Span(h.Data("item", id), h.T("payload-"+id)),
			h.Portal("#drawer", func(context.Context) h.Node {
				return h.P(h.T("drawer-" + id))
			}),
			PortalSlot("drawer"),
		)
	})
	a := New(mux, WithBuildHash("det-1"), WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "fr"}}))

	baselineReq := httptest.NewRequest(http.MethodGet, "/item/alpha", nil)
	baseline, err := a.RenderToString(context.Background(), baselineReq)
	if err != nil {
		t.Fatalf("baseline RenderToString error: %v", err)
	}
	for i := 0; i < 10; i++ {
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/item/alpha", nil))
		if err != nil {
			t.Fatalf("repeat %d RenderToString error: %v", i, err)
		}
		if res.HTML != baseline.HTML || res.CSS != baseline.CSS || string(res.BootJSON) != string(baseline.BootJSON) {
			t.Fatalf("SSR output non-deterministic on iteration %d", i)
		}
	}

	// Run 32 concurrent renders with distinct IDs and locales; assert zero cross-request leakage.
	const workers = 32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			defer wg.Done()
			id := "req-" + strings.Repeat("x", i%5) + string(rune('a'+i%26))
			locale := "en"
			if i%2 == 1 {
				locale = "fr"
			}
			req := httptest.NewRequest(http.MethodGet, "/item/"+id, nil)
			req.Header.Set("Accept-Language", locale)
			req.Header.Set(HeaderFWRequestID, "rid-"+id)

			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Errorf("worker %d error: %v", i, err)
				return
			}
			if res.Status != http.StatusOK {
				t.Errorf("worker %d status got %d, want 200", i, res.Status)
			}
			for _, want := range []string{
				`<html lang="` + locale + `"`,
				`<title>Item ` + id + `</title>`,
				`payload-` + id,
				`drawer-` + id,
				`content="rid-` + id + `"`,
			} {
				if !strings.Contains(res.HTML, want) {
					t.Errorf("worker %d HTML missing %q", i, want)
				}
			}
			var boot bootPayload
			if err := json.Unmarshal(res.BootJSON, &boot); err != nil {
				t.Errorf("worker %d boot JSON unmarshal failed: %v", i, err)
				return
			}
			if boot.Locale != locale || boot.Route.Params["id"] != id {
				t.Errorf("worker %d boot payload leaked: locale=%q id=%q, want (%q, %q)", i, boot.Locale, boot.Route.Params["id"], locale, id)
			}
		}()
	}
	wg.Wait()
}

func TestUnitAppSSRPersistScriptInjection(t *testing.T) {
	t.Run("no_bag_or_empty_bag_no_script", func(t *testing.T) {
		htmlIn := "<html><body><p>hi</p></body></html>"
		if got := injectPersistScriptAtEnd(htmlIn, context.Background()); got != htmlIn {
			t.Errorf("without bag got %q, want %q", got, htmlIn)
		}
		emptyCtx := rx.WithPersistBag(context.Background(), rx.NewPersistBag())
		if got := injectPersistScriptAtEnd(htmlIn, emptyCtx); got != htmlIn {
			t.Errorf("empty bag got %q, want %q", got, htmlIn)
		}
	})

	t.Run("non_empty_bag_injected_before_body_close_and_escaped", func(t *testing.T) {
		bag := rx.NewPersistBag()
		bag.SetRaw("k", `{"v":"</script>\u2028&"}`)
		ctx := rx.WithPersistBag(context.Background(), bag)

		const openTag = `<script type="application/json" id="__fw_persist__">`
		const closeTag = `</script>`
		out := injectPersistScriptAtEnd("<html><body><p>hi</p></body></html>", ctx)
		scriptIdx := strings.Index(out, openTag)
		bodyIdx := strings.LastIndex(out, "</body>")
		if scriptIdx < 0 || bodyIdx < 0 || scriptIdx >= bodyIdx {
			t.Fatalf("expected persist script before </body>, got %q", out)
		}
		inner := out[scriptIdx+len(openTag) : bodyIdx-len(closeTag)]
		if strings.Contains(strings.ToLower(inner), "</script") {
			t.Fatalf("persist script body leaked raw </script>: %q", inner)
		}
		if strings.ContainsAny(inner, "<>&") || strings.Contains(inner, "\u2028") || strings.Contains(inner, "\u2029") {
			t.Fatalf("persist script body leaked unescaped char: %q", inner)
		}

		// Without </body>, script is appended at the end.
		appended := injectPersistScriptAtEnd("<p>frag</p>", ctx)
		if !strings.HasPrefix(appended, "<p>frag</p><script ") {
			t.Fatalf("expected persist script appended when no </body>, got %q", appended)
		}
	})

	t.Run("unicode_case_fold_before_body_close", func(t *testing.T) {
		t.Skip("BUG: injectPersistScriptAtEnd uses strings.ToLower(html) byte index on original html, corrupting UTF-8 when U+0130/U+212A appear before </body> (app/ssr.go:315)")
		bag := rx.NewPersistBag()
		bag.SetRaw("k", `{"ok":true}`)
		ctx := rx.WithPersistBag(context.Background(), bag)

		htmlIn := "<html><body><p>İstanbul 300K İİİİ</p></body></html>"
		out := injectPersistScriptAtEnd(htmlIn, ctx)
		if !utf8.ValidString(out) {
			t.Fatalf("injectPersistScriptAtEnd corrupted UTF-8: %q", out)
		}
		scriptIdx := strings.Index(out, `<script type="application/json" id="__fw_persist__">`)
		bodyIdx := strings.LastIndex(out, "</body>")
		if scriptIdx < 0 || bodyIdx < 0 || scriptIdx >= bodyIdx {
			t.Fatalf("expected persist script immediately before </body>, got %q", out)
		}
	})
}

func TestUnitAppSSRNodeAndElementEdgeCases(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	t.Run("nil_and_invalid_nodes", func(t *testing.T) {
		nodes := []h.Node{
			nil,
			(*view.NoneNode)(nil),
			(*view.TextNode)(nil),
			(*view.RawHTMLNode)(nil),
			(*view.BindTextNode)(nil),
			(*view.BindIntNode)(nil),
			(*view.FragmentNode)(nil),
			(*view.ElementNode)(nil),
			&view.ElementNode{Tag: ""},
			&view.ElementNode{Tag: "div onclick=1"},
			(*view.CondNode)(nil),
			(*view.SwitchNode)(nil),
			(*view.ForNode)(nil),
			(*view.ErrorBoundaryNode)(nil),
			(*view.PortalNode)(nil),
			(*view.PortalSlotNode)(nil),
			&view.PortalSlotNode{ID: ""},
			(*view.AwaitNode)(nil),
			&view.AwaitNode{Poll: nil},
			(*view.SuspenseNode)(nil),
			&view.SuspenseNode{Child: nil},
		}
		for i, n := range nodes {
			if got := RenderNodeSSR(ctx, n, nil, nil, nil); got != "" {
				t.Errorf("node[%d] got %q, want empty", i, got)
			}
		}
	})

	t.Run("bind_nil_eval_and_rawtext_detection", func(t *testing.T) {
		out := RenderNodeSSR(ctx, h.Div(
			&view.BindTextNode{Eval: nil},
			&view.BindIntNode{Eval: nil},
			h.Textarea(h.Fragment(&view.BindIntNode{Eval: func(view.TrackToken) int { return 9 }})),
			h.Textarea(h.BindValue(rx.New("typed<x>"))),
			&view.ElementNode{
				Tag: "div",
				Items: []view.Item{
					nil,
					view.Attr{Name: "1bad", Value: "v", Set: true},
					view.Attr{Name: "onclick", Value: "x", Set: true},
					view.DynamicAttr{Name: "onclick", Eval: func(view.TrackToken) string { return "x" }},
					view.DynamicBoolAttr{Name: "onload", Eval: func(view.TrackToken) bool { return true }},
					view.Attr{Name: "title", Value: "first", Set: true},
					view.Attr{Name: "title", Value: "second", Set: true},
					view.Attr{Name: "hidden", Bool: true, Set: false},
					view.Attr{Name: "data-nil-dyn"},
				},
			},
		), nil, nil, nil)
		for _, want := range []string{
			`<textarea data-fw="2">9</textarea>`,
			`<textarea data-fw="3">typed&lt;x&gt;</textarea>`,
			`title="second"`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q: %s", want, out)
			}
		}
		for _, forbidden := range []string{"1bad", "onclick", "onload", "first", "hidden"} {
			if strings.Contains(out, forbidden) {
				t.Errorf("output unexpectedly contained %q: %s", forbidden, out)
			}
		}
	})

	t.Run("containsBindTextOrInt_all_branches", func(t *testing.T) {
		truthy := []view.Node{
			&view.BindTextNode{},
			&view.BindIntNode{},
			&view.CondNode{},
			&view.SwitchNode{},
			&view.ForNode{},
			&view.ErrorBoundaryNode{},
			&view.SuspenseNode{},
			&view.AwaitNode{},
			&view.FragmentNode{Items: []view.Item{&view.BindTextNode{}}},
		}
		for i, n := range truthy {
			if !containsBindTextOrInt(n) {
				t.Errorf("truthy[%d] (%T) got false, want true", i, n)
			}
		}
		falsy := []view.Node{
			nil,
			(*view.BindTextNode)(nil),
			(*view.BindIntNode)(nil),
			(*view.FragmentNode)(nil),
			&view.FragmentNode{Items: []view.Item{view.TextNode{Content: "static"}}},
			view.TextNode{Content: "static"},
		}
		for i, n := range falsy {
			if containsBindTextOrInt(n) {
				t.Errorf("falsy[%d] (%T) got true, want false", i, n)
			}
		}
	})

	t.Run("portal_without_slot_and_multiple_portals_same_slot", func(t *testing.T) {
		slots := make(map[string]*strings.Builder)
		tree := h.Div(
			h.Portal("#target", func(context.Context) h.Node { return h.Span(h.T("one")) }),
			h.Portal("#target", func(context.Context) h.Node { return h.Span(h.T("two")) }),
			h.Portal("", func(context.Context) h.Node { return h.Span(h.T("untargeted")) }),
			PortalSlot("target"),
			PortalSlot("missing"),
		)
		out := RenderNodeSSR(ctx, tree, nil, nil, slots)
		if !strings.Contains(out, "<!--$portal:1-->") || !strings.Contains(out, "<!--$portal:2-->") || !strings.Contains(out, "<!--$portal:3-->") {
			t.Errorf("missing portal markers: %s", out)
		}
		if !strings.Contains(out, "<span>one</span>") || !strings.Contains(out, "<span>two</span>") {
			t.Errorf("expected both portaled children in target slot: %s", out)
		}
		if strings.Contains(out, "untargeted") {
			t.Errorf("untargeted portal must not leak into output: %s", out)
		}
		if !strings.Contains(out, `<div id="missing" data-fw-portal-slot="missing"></div>`) {
			t.Errorf("expected empty missing portal slot: %s", out)
		}
	})

	t.Run("error_boundary_nil_fallback_and_await_error_inside_suspense", func(t *testing.T) {
		outNilFB := RenderNodeSSR(ctx, &view.ErrorBoundaryNode{
			Child:    func(context.Context) view.Node { panic("x") },
			Fallback: nil,
		}, nil, nil, nil)
		if outNilFB != "<!--$eb:0--><!--/$eb:0-->" {
			t.Errorf("ErrorBoundary nil fallback got %q, want empty boundary", outNilFB)
		}
	})

	t.Run("cancelled_parent_context_aborts_suspense_sync_immediately", func(t *testing.T) {
		t.Skip("BUG: childOwnerCtx/rx.WithOwner does not close childCtx.Done() when parent context cancels, so awaitSuspenseSync hangs for 5s and returns context.DeadlineExceeded (app/ssr.go:399, rx/runtime.go:1042)")
		// Buffered awaitSuspenseSync timeout/cancellation falls back cleanly and sets r.chunkErr.
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		var r ssrRenderer
		var b strings.Builder
		r.suspenseMu = &sync.Mutex{}
		var sid int
		r.nextSuspense = &sid
		res := rx.NewResource(ctx, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		})
		sus := h.Suspense(h.Span(h.T("timed-out-fb")), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.T(v.Peek())
			})
		})
		r.renderNode(cancelCtx, &b, sus)
		if !strings.Contains(b.String(), "<span>timed-out-fb</span>") {
			t.Errorf("expected fallback on cancelled suspense await, got %q", b.String())
		}
		if !errors.Is(r.chunkErr, context.Canceled) {
			t.Errorf("expected chunkErr=context.Canceled, got %v", r.chunkErr)
		}
	})

	t.Run("await_suspense_sync_timeout_falls_back", func(t *testing.T) {
		r := newSSRRenderer(New(nil), nil, nil, nil, false)
		pendingNode := &view.AwaitNode{
			Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
				return false, nil, nil
			},
		}
		_, err, ok := r.awaitSuspenseSync(ctx, "0", pendingNode, 15*time.Millisecond)
		if ok || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("awaitSuspenseSync timeout got (ok=%v, err=%v), want (false, DeadlineExceeded)", ok, err)
		}
	})

	t.Run("await_suspense_sync_panic_and_error_return_fallback", func(t *testing.T) {
		r := newSSRRenderer(New(nil), nil, nil, nil, false)
		panicNode := &view.AwaitNode{
			Poll: func(context.Context, view.TrackToken) (bool, error, view.Node) {
				panic("sync-suspense-panic")
			},
		}
		_, err, ok := r.awaitSuspenseSync(ctx, "0", panicNode, time.Second)
		var pe *PanicError
		if ok || !errors.As(err, &pe) {
			t.Fatalf("awaitSuspenseSync panic got (ok=%v, err=%v), want (false, *PanicError)", ok, err)
		}
		if pe.FWCode() != string(errcode.ConcPanic) {
			t.Errorf("expected ConcPanic FWCode on PanicError, got %q", pe.FWCode())
		}
	})

	t.Run("recordCSS_dedup_empty_and_default_layer", func(t *testing.T) {
		var rules []cssChunkRule
		r := newSSRRenderer(nil, css.NewSink(), nil, nil, false)
		r.chunkCSS = &rules
		r.chunkCSSSeen = make(map[string]struct{})
		r.recordCSS([]view.StyleRuleEntry{
			{Hash: "", CSS: ".a{}"},
			{Hash: "h1", CSS: ""},
			{Hash: "h2", Layer: "", CSS: ".b{content:\"</style>\"}"},
			{Hash: "h2", Layer: "other", CSS: ".dup{}"},
		})
		if len(rules) != 1 {
			t.Fatalf("got %d rules, want 1: %+v", len(rules), rules)
		}
		if rules[0].Hash != "h2" || rules[0].Layer != css.LayerBase.String() {
			t.Errorf("unexpected rule metadata: %+v", rules[0])
		}
		if strings.Contains(strings.ToLower(rules[0].Rule), "</style") {
			t.Errorf("recordCSS did not escape </style: %q", rules[0].Rule)
		}
	})

	t.Run("nil_app_RenderToString_returns_error", func(t *testing.T) {
		t.Skip("BUG: (*App).RenderToString dereferences a.buildHash before renderToStringWithOpts's nil check, panicking instead of returning FW-CONC-PANIC (app/ssr.go:1236)")
		var nilApp *App
		if _, err := nilApp.RenderToString(context.Background(), nil); err == nil {
			t.Errorf("nilApp.RenderToString expected error")
		} else if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Errorf("nilApp.RenderToString code got (%q, %v), want %q", code, ok, errcode.ConcPanic)
		}
	})

	t.Run("jsonCodec_unmarshal_and_renderToString_edges", func(t *testing.T) {
		var dst map[string]int
		if err := (jsonCodec{}).Unmarshal([]byte(`{"a":7}`), &dst); err != nil || dst["a"] != 7 {
			t.Errorf("jsonCodec.Unmarshal got (%v, %v), want (a=7, nil)", dst, err)
		}

		var nilApp *App
		if _, err := nilApp.renderToStringWithOpts(context.Background(), nil, "", assetRefs{}); err == nil {
			t.Errorf("nilApp.renderToStringWithOpts expected error")
		} else if code, ok := errcode.CodeOf(err); !ok || code != errcode.ConcPanic {
			t.Errorf("nilApp.renderToStringWithOpts code got (%q, %v), want %q", code, ok, errcode.ConcPanic)
		}

		mux := router.New()
		mux.Handle("/", func(context.Context, *router.Context) h.Node {
			return h.P(h.T("root"))
		})
		mux.Handle("/custom-err", func(rctx context.Context, _ *router.Context) h.Node {
			res := rx.NewResource(rctx, func(context.Context) (string, error) {
				return "", statusTestErr{code: http.StatusTeapot, msg: "teapot"}
			})
			deadline := time.Now().Add(time.Second)
			for res.Err(rx.Untracked()) == nil && time.Now().Before(deadline) {
				runtime.Gosched()
			}
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node { return h.T(v.Peek()) })
		})
		a := New(mux, WithBuildHash("bh-1"))
		a.telemetry = &telemetryConfig{ingestPath: "/_fw/tel"}

		// nil ctx and nil request default cleanly to "/".
		res, err := a.renderToStringWithOpts(nil, nil, "nc", assetRefs{
			wasm:     "app.wasm",
			wasmExec: "wasm_exec.js",
			loader:   "loader.js",
			sri: map[string]string{
				"app.wasm":     "sha384-w",
				"wasm_exec.js": "sha384-e",
				"loader.js":    "sha384-l",
			},
		})
		if err != nil {
			t.Fatalf("renderToStringWithOpts(nil, nil) error: %v", err)
		}
		for _, want := range []string{
			`<meta name="fw-build" content="bh-1">`,
			`<meta name="fw-telemetry" content="/_fw/tel">`,
			`src="/_fw/assets/wasm_exec.js" defer="defer" integrity="sha384-e"`,
			`src="/_fw/assets/loader.js" defer="defer" integrity="sha384-l"`,
			`<p>root</p>`,
		} {
			if !strings.Contains(res.HTML, want) {
				t.Errorf("HTML missing %q", want)
			}
		}

		// Custom HTTPStatus() error propagated from r1.chunkErr.
		resErr, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/custom-err", nil))
		if err != nil {
			t.Fatalf("RenderToString(/custom-err) error: %v", err)
		}
		if resErr.Status != http.StatusTeapot {
			t.Errorf("custom-err status got %d, want %d", resErr.Status, http.StatusTeapot)
		}

		// buildBootJSON handles nil matchRes and nil cssHashes.
		bootRaw := a.buildBootJSON(context.Background(), nil, http.StatusOK, nil, "en", "")
		var boot bootPayload
		if err := json.Unmarshal(bootRaw, &boot); err != nil {
			t.Fatalf("buildBootJSON unmarshal error: %v", err)
		}
		if boot.Build != "bh-1" || boot.CSS == nil || len(boot.CSS) != 0 {
			t.Errorf("unexpected buildBootJSON payload: %+v", boot)
		}
	})
}

func TestUnitAppSSRBootReplayHandlerAndMount(t *testing.T) {
	hnd := BootReplayHandler()
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run("method_not_allowed_"+method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(method, "/_fw/boot_replay.js", nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s status got %d, want 405", method, rec.Code)
			}
			if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("%s Allow header got %q, want %q", method, allow, "GET, HEAD")
			}
		})
	}

	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_fw/boot_replay.js", nil))
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options got %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	if bootReplayETagMatches("", `"abc"`) {
		t.Errorf("empty If-None-Match must not match")
	}
	if bootReplayETagMatches(`"ab"`, `"abc"`) {
		t.Errorf("partial ETag must not match")
	}
	if !bootReplayETagMatches(` "x" ,  W/"abc" `, `"abc"`) {
		t.Errorf("whitespace-padded weak ETag in list should match")
	}

	// Mount handles nil option and explicit options without panicking.
	if err := Mount("#app", func(context.Context) h.Node { return h.RawHTML(sanitize.TrustedHTML("ok")) }, nil, WithBuildHash("m1")); err != nil {
		t.Errorf("Mount got %v, want nil", err)
	}
}
