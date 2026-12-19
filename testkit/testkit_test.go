//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

type itemDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func buildTestApp(t *testing.T) (*app.App, *rpc.QueryDef[string, itemDTO], *rpc.ActionDef[itemDTO, itemDTO]) {
	t.Helper()

	rpcReg := rpc.NewRegistry()
	loadItem := rpc.Query[string, itemDTO](rpcReg, "items.load")
	saveItem := rpc.Action[itemDTO, itemDTO](rpcReg, "items.save")
	rpc.Handle(rpcReg, loadItem, func(_ context.Context, id string) (itemDTO, error) {
		return itemDTO{ID: id, Name: "Server Item " + id}, nil
	})
	rpc.Handle(rpcReg, saveItem, func(_ context.Context, in itemDTO) (itemDTO, error) {
		return in, nil
	})

	cardStyle := css.Style(css.Padding("12px"), css.Color("black"))

	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			head.TitleTemplate("%s | TestApp"),
			h.Nav(h.A(h.Href("/"), h.T("Home"))),
			h.Main(outlet),
		)
	}, func(r *router.Mux) {
		r.Handle("/items/{id}", func(ctx context.Context, rc *router.Context) h.Node {
			id := rc.PeekPathValue("id")
			count := rx.New(0)
			showNote := rx.New(true)
			items := rx.NewKeyedList([]string{"alpha", "beta"}, func(s string) string { return s })
			email := rx.New("")

			return h.Div(
				cardStyle,
				head.Title("Item "+id),
				head.Meta("description", "Item detail page"),
				h.H1(h.T("Item "+id)),
				h.P(h.Attr("data-testid", "count"), h.TextInt(count.Get)),
				h.Button(
					h.T("Increment"),
					h.Click(func() {
						count.Update(func(v int) int { return v + 1 })
					}),
				),
				h.IfElse(showNote.Get, func(_ context.Context) h.Node {
					return h.Span(h.Attr("data-testid", "note"), h.T("Active"))
				}, func(_ context.Context) h.Node {
					return h.Span(h.Attr("data-testid", "note"), h.T("Hidden"))
				}),
				h.Button(
					h.T("Toggle Note"),
					h.Click(func() {
						showNote.Update(func(b bool) bool { return !b })
					}),
				),
				h.Label(h.Attr("for", "email-input"), h.T("Email")),
				h.Input(h.ID("email-input"), h.Type("text"), h.BindValue(email)),
				h.P(h.Attr("data-testid", "email-echo"), h.Text(email.Get)),
				h.Ul(
					h.For(items, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
						return h.Li(h.T(item.Peek()))
					}),
				),
			)
		})
	})

	a := app.New(mux, app.WithRPC(rpcReg), app.WithBuildHash("test-build-1"))
	return a, loadItem, saveItem
}

func TestFullStackSSRAndHydrationRoundTrip(t *testing.T) {
	a, _, _ := buildTestApp(t)

	hdrs := http.Header{}
	hdrs.Set("X-Test-Header", "1")
	env := testkit.New(t,
		testkit.WithApp(a),
		testkit.InitialURL("/items/42"),
		testkit.WithLocale("en-US"),
		testkit.WithHeaders(hdrs),
	)

	ssr := env.RenderSSR("/items/42")
	if ssr.Status != http.StatusOK {
		t.Fatalf("ssr.Status got %d, want %d", ssr.Status, http.StatusOK)
	}
	if ssr.Title != "Item 42 | TestApp" {
		t.Fatalf("ssr.Title got %q, want %q", ssr.Title, "Item 42 | TestApp")
	}
	if !strings.Contains(ssr.HTML, "Item 42") {
		t.Fatalf("ssr.HTML missing Item 42")
	}
	if ssr.CSS == "" {
		t.Fatal("ssr.CSS should not be empty")
	}
	if len(ssr.BootJSON) == 0 {
		t.Fatal("ssr.BootJSON should not be empty")
	}

	// Top-level RenderSSR helper
	ssr2 := testkit.RenderSSR(t, a, "/items/42")
	if ssr2.Title != "Item 42 | TestApp" {
		t.Fatalf("top-level RenderSSR Title got %q, want %q", ssr2.Title, "Item 42 | TestApp")
	}

	// HydrateSSR + RoundTripHydrate
	dom := env.HydrateSSR("/items/42")
	if got := dom.ByTestID("count").Text(); got != "0" {
		t.Fatalf("initial count got %q, want %q", got, "0")
	}
	dom.ByRole("button", "Increment").Click()
	if got := dom.ByTestID("count").Text(); got != "1" {
		t.Fatalf("after click count got %q, want %q", got, "1")
	}

	dom.ByRole("button", "Toggle Note").Click()
	if got := dom.ByTestID("note").Text(); got != "Hidden" {
		t.Fatalf("after toggle note got %q, want %q", got, "Hidden")
	}

	dom.ByLabel("Email").Input("a@b.com")
	if got := dom.ByTestID("email-echo").Text(); got != "a@b.com" {
		t.Fatalf("email echo got %q, want %q", got, "a@b.com")
	}

	// Top-level RoundTripHydrate
	dom3 := testkit.RoundTripHydrate(t, a, "/items/42")
	if !dom3.ByRole("heading", "Item 42").Exists() {
		t.Fatal("RoundTripHydrate missing heading Item 42")
	}
	if !dom3.ByRole("navigation").Exists() {
		t.Fatal("RoundTripHydrate missing navigation landmark")
	}
	if !dom3.ByRole("main").Exists() {
		t.Fatal("RoundTripHydrate missing main landmark")
	}
	if !dom3.ByRole("link", "Home").Exists() {
		t.Fatal("RoundTripHydrate missing Home link")
	}

	env.AssertNoLeaks()
}

func TestRoundTripHydrateMismatchRecovery(t *testing.T) {
	a, _, _ := buildTestApp(t)

	// Mutate the SSR HTML so the Increment button's data-fw scope mismatches,
	// while keeping sibling scopes intact.
	dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/items/99", func(raw string) string {
		return strings.Replace(raw, `<button data-fw="1">Increment</button>`, `<span data-fw="1">Corrupted</span>`, 1)
	})
	if len(warns) == 0 {
		t.Fatal("expected FW-HYDRATE-MISMATCH warning, got none")
	}
	if !strings.Contains(warns[0], "FW-HYDRATE-MISMATCH") {
		t.Fatalf("warning got %q, want FW-HYDRATE-MISMATCH", warns[0])
	}

	// Recovered Increment button should be live and update sibling count!
	dom.ByRole("button", "Increment").Click()
	if got := dom.ByTestID("count").Text(); got != "1" {
		t.Fatalf("recovered button click count got %q, want %q", got, "1")
	}
	// Sibling email input should still work cleanly.
	dom.ByLabel("Email").Input("recovered@test.dev")
	if got := dom.ByTestID("email-echo").Text(); got != "recovered@test.dev" {
		t.Fatalf("sibling email echo got %q, want %q", got, "recovered@test.dev")
	}
}

func TestAccessibleQueriesAndInteractions(t *testing.T) {
	formSubmitted := false
	lastKey := ""
	checked := rx.New(false)
	selected := rx.New("a")
	dynCls := rx.New(false)
	dynDisabled := rx.New(false)
	dynTitle := rx.New("tip")
	var elRef h.ElRef
	mountRan := false

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Div(
			h.Dialog(
				h.Ref(&elRef),
				h.OnMount(func(_ context.Context, _ *h.ElRef) {
					mountRan = true
				}),
				h.Attr("aria-label", "Settings"),
				h.Form(
					h.Submit(func() {
						formSubmitted = true
					}),
					h.Label(
						h.T("Agree"),
						h.Input(h.Type("checkbox"), h.BindChecked(checked)),
					),
					h.Select(
						h.Attr("aria-label", "Choice"),
						h.BindSelect(selected),
						h.Option(h.Value("a"), h.T("A")),
						h.Option(h.Value("b"), h.T("B")),
					),
					h.Input(
						h.Attr("aria-label", "Search"),
						h.Type("text"),
						h.OnKeyDown(func(ev h.Event) {
							lastKey = ev.Key()
						}),
					),
					h.Button(
						h.Type("submit"),
						h.Attr("data-testid", "save-btn"),
						h.BindAttr("title", dynTitle.Get),
						h.BindBoolAttr("disabled", dynDisabled.Get),
						css.When(dynCls.Get, css.Color("green")),
						css.BindProp("--x", func(_ *rx.Track) string { return "10px" }),
						h.T("Save"),
					),
				),
			),
			h.RawHTML(sanitize.TrustedHTML(`<div role="status" class="banner">Ready</div>`)),
		)
	})

	if !mountRan {
		t.Fatal("OnMount hook did not run")
	}
	if !elRef.IsConnected() {
		t.Fatal("ElRef was not bound or not connected")
	}
	elRef.ShowModal()
	if _, ok := dom.ByRole("dialog", "Settings").Attr("open"); !ok {
		t.Fatal("ShowModal did not set open attribute")
	}
	elRef.Close()
	if _, ok := dom.ByRole("dialog", "Settings").Attr("open"); ok {
		t.Fatal("Close did not remove open attribute")
	}

	// Checkbox via wrapped <label>
	chkEl := dom.ByLabel("Agree")
	if !chkEl.Exists() || chkEl.Checked() {
		t.Fatal("expected unchecked Agree checkbox")
	}
	chkEl.Click()
	if !checked.Peek() || !chkEl.Checked() {
		t.Fatal("Click on checkbox did not check it")
	}
	chkEl.Check(false)
	if checked.Peek() {
		t.Fatal("Check(false) did not uncheck")
	}

	// Select via aria-label
	selEl := dom.ByLabel("Choice")
	selEl.Change("b")
	if selected.Peek() != "b" || selEl.Value() != "b" {
		t.Fatalf("Select Change got %q, want %q", selected.Peek(), "b")
	}

	// KeyDown
	dom.ByLabel("Search").KeyDown("Enter")
	if lastKey != "Enter" {
		t.Fatalf("KeyDown got %q, want %q", lastKey, "Enter")
	}

	// Submit via button click
	saveBtn := dom.ByTestID("save-btn")
	saveBtn.Click()
	if !formSubmitted {
		t.Fatal("form submit was not triggered on submit button click")
	}

	// Dynamic attrs & classes
	dynCls.Set(true)
	dynDisabled.Set(true)
	dynTitle.Set("disabled-tip")
	dom.Flush()
	if v, ok := saveBtn.Attr("title"); !ok || v != "disabled-tip" {
		t.Fatalf("title attr got %q (%v), want %q", v, ok, "disabled-tip")
	}
	if _, ok := saveBtn.Attr("disabled"); !ok {
		t.Fatal("expected disabled attr to be set")
	}

	// Explicit role + QueryAll + ByText
	status := dom.ByRole("status")
	if !status.Exists() || status.Text() != "Ready" || !status.HasClass("banner") {
		t.Fatal("ByRole(status) failed on RawHTMLNode")
	}
	if !dom.ByText("Ready").Exists() {
		t.Fatal("ByText(Ready) failed")
	}
	if len(dom.QueryAll(".banner")) != 1 {
		t.Fatalf("QueryAll(.banner) got %d, want 1", len(dom.QueryAll(".banner")))
	}
	if dom.ByRole("button", "Nonexistent").Exists() {
		t.Fatal("expected Nonexistent button Exists() == false")
	}
	if !strings.Contains(dom.HTML(), "Ready") || !strings.Contains(dom.Text(), "Save") {
		t.Fatal("HTML() or Text() missing expected content")
	}
}

func TestControlFlowSwitchForSuspenseErrorBoundaryPortal(t *testing.T) {
	mode := rx.New("a")
	list := rx.NewKeyedList([]string{"1", "2", "3"}, func(s string) string { return s })
	shouldPanic := rx.New(true)
	gateCh := make(chan struct{})

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		res := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
			select {
			case <-gateCh:
				return "Loaded!", nil
			case <-fctx.Done():
				return "", fctx.Err()
			}
		})

		return h.Div(
			app.PortalSlot("modal-root"),
			h.Switch(mode.Get,
				h.Case("a", func(_ context.Context) h.Node { return h.P(h.Attr("data-testid", "sw"), h.T("Mode A")) }),
				h.Case("b", func(_ context.Context) h.Node { return h.P(h.Attr("data-testid", "sw"), h.T("Mode B")) }),
			),
			h.Ul(
				h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
					return h.Li(h.T(item.Peek()))
				}),
			),
			h.Suspense(
				h.Span(h.Attr("data-testid", "sus"), h.T("Loading...")),
				func(sctx context.Context) h.Node {
					return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
						return h.Span(h.Attr("data-testid", "sus"), h.Text(v.Get))
					})
				},
			),
			h.ErrorBoundary(
				func(err error, reset func()) h.Node {
					return h.Button(
						h.Attr("data-testid", "reset-eb"),
						h.T("Recovered: "+err.Error()),
						h.Click(func() {
							shouldPanic.Set(false)
							reset()
						}),
					)
				},
				func(_ context.Context) h.Node {
					if shouldPanic.Peek() {
						panic("boom")
					}
					return h.Span(h.Attr("data-testid", "eb-ok"), h.T("Healthy"))
				},
			),
			h.Portal("#modal-root", func(_ context.Context) h.Node {
				return h.Span(h.Attr("data-testid", "portaled"), h.T("In Portal"))
			}),
		)
	})

	// Switch
	if got := dom.ByTestID("sw").Text(); got != "Mode A" {
		t.Fatalf("Switch initial got %q, want %q", got, "Mode A")
	}
	mode.Set("b")
	dom.Flush()
	if got := dom.ByTestID("sw").Text(); got != "Mode B" {
		t.Fatalf("Switch updated got %q, want %q", got, "Mode B")
	}

	// For reorder
	list.SetAll([]string{"3", "1", "2"})
	dom.Flush()
	lis := dom.QueryAll("li")
	if len(lis) != 3 || lis[0].Text() != "3" || lis[1].Text() != "1" || lis[2].Text() != "2" {
		t.Fatalf("For reorder failed, got len=%d", len(lis))
	}
	// Suspense -> Await
	if got := dom.ByTestID("sus").Text(); got != "Loading..." {
		t.Fatalf("Suspense initial got %q, want %q", got, "Loading...")
	}
	close(gateCh)
	for dom.ByTestID("sus").Text() != "Loaded!" {
		runtime.Gosched()
		dom.Flush()
	}

	// ErrorBoundary -> reset
	resetBtn := dom.ByTestID("reset-eb")
	if !resetBtn.Exists() || !strings.Contains(resetBtn.Text(), "boom") {
		t.Fatalf("expected ErrorBoundary fallback, got %q", resetBtn.Text())
	}
	resetBtn.Click()
	if got := dom.ByTestID("eb-ok").Text(); got != "Healthy" {
		t.Fatalf("ErrorBoundary reset got %q, want %q", got, "Healthy")
	}

	// Portal
	if got := dom.ByTestID("portaled").Text(); got != "In Portal" {
		t.Fatalf("Portal got %q, want %q", got, "In Portal")
	}
}

func TestMocksClockAndEnvFakes(t *testing.T) {
	rpcReg := rpc.NewRegistry()
	loadQ := rpc.Query[string, string](rpcReg, "test.load")
	saveA := rpc.Action[string, string](rpcReg, "test.save")

	taskReg := parallel.NewRegistry()
	indexT := parallel.Define(taskReg, "test.index", func(_ context.Context, in int) (int, error) {
		return in * 2, nil
	})

	env := testkit.New(t)

	// MockQuery
	testkit.MockQuery(env, loadQ, func(_ context.Context, in string) (string, error) {
		return "mock:" + in, nil
	})
	got, err := loadQ.Call(env.Ctx(), "abc")
	if err != nil || got != "mock:abc" {
		t.Fatalf("MockQuery got (%q, %v), want (%q, nil)", got, err, "mock:abc")
	}

	// DeferredQuery
	dq := testkit.DeferredQuery(env, loadQ)
	qCh := make(chan string, 1)
	go func() {
		v, _ := loadQ.Call(env.Ctx(), "def")
		qCh <- v
	}()
	for len(dq.Calls()) == 0 {
		runtime.Gosched()
	}
	dq.Resolve("resolved:def")
	if v := <-qCh; v != "resolved:def" {
		t.Fatalf("DeferredQuery got %q, want %q", v, "resolved:def")
	}

	// DeferredAction
	da := testkit.DeferredAction(env, saveA)
	aErrCh := make(chan error, 1)
	go func() {
		_, e := saveA.Call(env.Ctx(), "payload")
		aErrCh <- e
	}()
	for len(da.Calls()) == 0 {
		runtime.Gosched()
	}
	wantErr := errors.New("conflict")
	da.Reject(wantErr)
	if e := <-aErrCh; !errors.Is(e, wantErr) {
		t.Fatalf("DeferredAction err got %v, want %v", e, wantErr)
	}

	// MockTask
	testkit.MockTask(env, indexT, func(_ context.Context, in int) (int, error) {
		return in + 100, nil
	})
	tv, err := indexT.Run(env.Ctx(), 5)
	if err != nil || tv != 105 {
		t.Fatalf("MockTask got (%d, %v), want (105, nil)", tv, err)
	}

	// DeferredTask
	dt := testkit.DeferredTask(env, indexT)
	tCh := make(chan int, 1)
	go func() {
		v, _ := indexT.Run(env.Ctx(), 7)
		tCh <- v
	}()
	for len(dt.Calls()) == 0 {
		runtime.Gosched()
	}
	dt.Resolve(777)
	if v := <-tCh; v != 777 {
		t.Fatalf("DeferredTask got %d, want 777", v)
	}

	// FakeClock + SpringSignal + ReducedMotion
	target := rx.New(0.0)
	spring := anim.NewSpringSignal(env.Ctx(), anim.SpringSnappy, target.Get)
	target.Set(100.0)
	env.Flush()
	env.Clock().StepFrames(10)
	if spring.Peek() <= 0 {
		t.Fatalf("SpringSignal did not advance after StepFrames: %v", spring.Peek())
	}
	env.Clock().Advance(2 * time.Second)
	if !spring.IsSettled(rx.Untracked()) {
		t.Fatalf("SpringSignal did not settle after Advance(2s), pos=%v", spring.Peek())
	}

	// ReducedMotion snaps immediately
	env.SetReducedMotion(true)
	if !anim.MotionPreference(env.Ctx())(rx.Untracked()) {
		t.Fatal("expected MotionPreference == true")
	}
	target.Set(250.0)
	env.Flush()
	if spring.Peek() != 250.0 {
		t.Fatalf("SpringSignal with reduced motion got %v, want 250.0", spring.Peek())
	}

	// SetOnline
	online := pwa.Online(env.Ctx())
	if !online(rx.Untracked()) {
		t.Fatal("expected initial Online == true")
	}
	env.SetOnline(false)
	if online(rx.Untracked()) {
		t.Fatal("expected Online == false after SetOnline(false)")
	}

	// Storage + Observers + PWA + Clock.Now
	env.Observers().SetMediaQuery("(min-width: 800px)", true)
	if env.Storage() == nil || env.PWAController() == nil {
		t.Fatal("expected non-nil Storage() and PWAController()")
	}
	if env.Clock().Now().IsZero() {
		t.Fatal("expected non-zero Clock().Now()")
	}

	env.AssertNoLeaks()
}

func TestHydrationFullFeaturesAndMismatches(t *testing.T) {
	sw := rx.New("one")
	items := rx.NewKeyedList([]string{"x", "y"}, func(s string) string { return s })
	chk := rx.New(true)
	sel := rx.New("opt1")
	dynAttr := rx.New("v1")
	dynBool := rx.New(true)
	dynStyle := rx.New(true)
	var ref h.ElRef
	mounted := false

	mux := router.New()
	mux.Handle("/full", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Div(
			head.TitleTemplate("%s - App"),
			head.BindTitle(func(tr *rx.Track) string { return "Page " + sw.Get(tr) }),
			head.Meta("author", "fw"),
			h.Div(
				h.Ref(&ref),
				h.OnMount(func(_ context.Context, _ *h.ElRef) { mounted = true }),
				h.BindAttr("data-mode", dynAttr.Get),
				h.BindBoolAttr("data-active", dynBool.Get),
				css.When(dynStyle.Get, css.Color("blue")),
				css.BindProp("--gap", func(_ *rx.Track) string { return "4px" }),
				h.Input(h.Type("checkbox"), h.Attr("aria-label", "Flag"), h.BindChecked(chk)),
				h.Select(
					h.Attr("aria-label", "Picker"),
					h.BindSelect(sel),
					h.Option(h.Value("opt1"), h.T("Opt 1")),
					h.Option(h.Value("opt2"), h.T("Opt 2")),
				),
			),
			h.Switch(sw.Get,
				h.Case("one", func(_ context.Context) h.Node { return h.P(h.Attr("data-testid", "sw"), h.T("One")) }),
				h.Case("two", func(_ context.Context) h.Node { return h.P(h.Attr("data-testid", "sw"), h.T("Two")) }),
			),
			h.Ul(
				h.For(items, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
					return h.Li(h.T(item.Peek()))
				}),
			),
			h.ErrorBoundary(
				func(err error, _ func()) h.Node { return h.T(err.Error()) },
				func(_ context.Context) h.Node { return h.Span(h.T("Safe")) },
			),
			h.Suspense(
				h.T("Wait"),
				func(_ context.Context) h.Node { return h.Span(h.T("Done")) },
			),
		)
	})

	a := app.New(mux)
	dom := testkit.RoundTripHydrate(t, a, "/full")
	if !mounted || !ref.IsConnected() {
		t.Fatal("expected RefBinding and MountHook during hydration")
	}
	if dom.Title() != "Page one - App" {
		t.Fatalf("dom.Title() got %q, want %q", dom.Title(), "Page one - App")
	}

	sw.Set("two")
	items.Append("z")
	dynAttr.Set("v2")
	dynBool.Set(false)
	dynStyle.Set(false)
	dom.Flush()
	if got := dom.ByTestID("sw").Text(); got != "Two" {
		t.Fatalf("hydrated Switch got %q, want %q", got, "Two")
	}
	if len(dom.QueryAll("li")) != 3 {
		t.Fatalf("hydrated For append got %d items, want 3", len(dom.QueryAll("li")))
	}

	// Test mismatch variants: missing markers & missing root.
	_, warns1 := testkit.RoundTripHydrateMismatch(t, a, "/full", func(raw string) string {
		// Remove ForRow marker
		return strings.Replace(raw, ":K:x", ":K:missing", 1)
	})
	if len(warns1) == 0 {
		t.Fatal("expected ForRow mismatch warning")
	}
	_, warns2 := testkit.RoundTripHydrateMismatch(t, a, "/full", func(string) string {
		return "<html><body><div>no root</div></body></html>"
	})
	if len(warns2) == 0 {
		t.Fatal("expected missing root mismatch warning")
	}
	// Missing CondNode / ForNode / BindText markers
	_, warns3 := testkit.RoundTripHydrateMismatch(t, a, "/full", func(raw string) string {
		raw = strings.ReplaceAll(raw, "<!--$3-->", "")
		raw = strings.ReplaceAll(raw, "<!--$4-->", "")
		return raw
	})
	if len(warns3) == 0 {
		t.Fatal("expected missing Switch/For markers warning")
	}
}

func TestDOMEdgeCasesAndSelectors(t *testing.T) {
	var ref h.ElRef
	submitted := false
	show := rx.New(true)
	txt := rx.New("hi")
	list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Fragment(
			head.Title("Edge"),
			h.None(),
			h.Div(
				h.ID("box"),
				css.UnsafeExternalClass("card"),
				h.Attr("data-kind", "demo"),
				h.Ref(&ref),
				h.Text(txt.Get),
				h.Form(
					h.Submit(func() { submitted = true }),
					h.Textarea(h.Attr("aria-label", "Notes"), h.Value("abc")),
					h.Input(h.Type("number"), h.Attr("aria-label", "Qty")),
					h.Input(h.Type("range"), h.Attr("aria-label", "Vol")),
					h.Input(h.Type("radio"), h.Attr("aria-label", "Opt")),
					h.Img(h.Attr("alt", "Logo")),
				),
				h.If(show.Get, func(_ context.Context) h.Node {
					return h.Span(h.Attr("data-testid", "cond"), h.T("Shown"))
				}),
				h.Ul(
					h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
						return h.Li(h.T(item.Peek()))
					}),
				),
			),
		)
	})

	if dom.Title() != "Edge" {
		t.Fatalf("Title() got %q, want %q", dom.Title(), "Edge")
	}
	ref.Focus()
	ref.Blur()
	ref.ScrollIntoView(h.ScrollOpts{})
	ref.Select()
	_ = ref.BoundingRect()

	if len(dom.QueryAll("#box")) != 1 || len(dom.QueryAll("[data-kind]")) != 1 || len(dom.QueryAll("[data-kind=demo]")) != 1 {
		t.Fatal("QueryAll selector matching failed")
	}
	if !dom.ByRole("img", "Logo").Exists() || !dom.ByRole("spinbutton", "Qty").Exists() ||
		!dom.ByRole("slider", "Vol").Exists() || !dom.ByRole("radio", "Opt").Exists() ||
		!dom.ByRole("textbox", "Notes").Exists() || !dom.ByRole("list").Exists() {
		t.Fatal("semantic role queries failed")
	}

	dom.ByRole("textbox", "Notes").Submit()
	if !submitted {
		t.Fatal("Submit() from child input did not trigger form submit")
	}

	txt.Set("bye")
	show.Set(false)
	list.RemoveKey("a")
	dom.Flush()
	if dom.ByTestID("cond").Exists() {
		t.Fatal("expected cond element to unmount when show=false")
	}
	if len(dom.QueryAll("listitem")) != 1 {
		t.Fatalf("expected 1 listitem after RemoveKey, got %d", len(dom.QueryAll("listitem")))
	}

	// Test RawHTML void/script/comment parsing and empty/missing element guards
	domRaw := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.RawHTML(sanitize.TrustedHTML(`<!--c--><br><hr><input type="text" value="v" disabled><div class="a b" id='q'>hi</div>`))
	})
	if !domRaw.ByTestID("missing").Exists() == false {
		t.Fatal("expected missing false")
	}
	if v, ok := domRaw.ByRole("textbox").Attr("disabled"); !ok || v != "" {
		t.Fatalf("expected disabled bool attr, got %q (%v)", v, ok)
	}
	if domRaw.ByRole("textbox").Value() != "v" {
		t.Fatalf("expected value v, got %q", domRaw.ByRole("textbox").Value())
	}
}

func TestHydrationBindAndCondMismatches(t *testing.T) {
	a, _, _ := buildTestApp(t)
	// Remove BindInt marker (<!--$0-->), CondNode marker (<!--$2-->), and BindText marker (<!--$5-->)
	_, warns := testkit.RoundTripHydrateMismatch(t, a, "/items/7", func(raw string) string {
		raw = strings.ReplaceAll(raw, "<!--$0-->", "")
		raw = strings.ReplaceAll(raw, "<!--$2-->", "")
		raw = strings.ReplaceAll(raw, "<!--$5-->", "")
		return raw
	})
	if len(warns) < 3 {
		t.Fatalf("expected at least 3 mismatch warnings, got %d: %v", len(warns), warns)
	}

	// Text/int value mismatch without removing markers
	_, warnsVal := testkit.RoundTripHydrateMismatch(t, a, "/items/7", func(raw string) string {
		raw = strings.Replace(raw, "<!--$0-->0<!--/0-->", "<!--$0-->999<!--/0-->", 1)
		raw = strings.Replace(raw, "<!--$5--><!--/5-->", "<!--$5-->stale<!--/5-->", 1)
		return raw
	})
	if len(warnsVal) < 2 {
		t.Fatalf("expected 2 value mismatch warnings, got %d: %v", len(warnsVal), warnsVal)
	}

	// DeferredCall pre-queued Resolve + Reject before call arrives
	env := testkit.New(t)
	rpcReg := rpc.NewRegistry()
	q := rpc.Query[string, string](rpcReg, "pre.q")
	dq := testkit.DeferredQuery(env, q)
	dq.Resolve("pre-resolved")
	v, err := q.Call(env.Ctx(), "in")
	if err != nil || v != "pre-resolved" {
		t.Fatalf("pre-queued Resolve got (%q, %v), want (%q, nil)", v, err, "pre-resolved")
	}
	dq.Reject(errors.New("pre-err"))
	if _, err := q.Call(env.Ctx(), "in2"); err == nil {
		t.Fatal("expected pre-queued Reject error")
	}

	// Unregistered RPC mock error
	unregQ := rpc.Query[string, string](rpcReg, "unreg.q")
	if _, err := unregQ.Call(env.Ctx(), "x"); err == nil {
		t.Fatal("expected error calling unmocked query when transport is active")
	}

	// ByText partial match + HTML() on nil/empty
	domPartial := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(h.P(h.T("Hello World")))
	})
	if !domPartial.ByText("World").Exists() {
		t.Fatal("expected partial ByText match")
	}
}

func TestItemsCompositionInTestDOM(t *testing.T) {
	clicks := rx.New(0)
	active := rx.New(false)
	chipStyle := css.Style(css.Padding("4px"), css.Color("navy"))

	composedProps := h.Items(
		nil,
		h.TestID("composed-btn"),
		h.Attr("data-kind", "chip"),
		chipStyle,
		h.Items(
			nil,
			css.UnsafeExternalClass("ext-chip"),
			css.When(active.Get, css.Color("crimson")),
			h.Click(func() {
				clicks.Update(func(n int) int { return n + 1 })
				active.Set(true)
			}),
		),
	)

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Button(composedProps, h.T("Press")),
			h.Span(h.TestID("click-count"), h.TextInt(clicks.Get)),
		)
	})

	btn := dom.ByTestID("composed-btn")
	if !btn.Exists() {
		t.Fatal("composed button not found by data-testid")
	}
	if v, ok := btn.Attr("data-kind"); !ok || v != "chip" {
		t.Fatalf("data-kind attr = %q (%v), want %q", v, ok, "chip")
	}
	if !btn.HasClass("ext-chip") {
		t.Fatal("composed button missing external class ext-chip")
	}
	clsBefore, _ := btn.Attr("class")
	if len(strings.Fields(clsBefore)) < 2 {
		t.Fatalf("expected style class + ext-chip class, got %q", clsBefore)
	}

	btn.Click()
	if got := dom.ByTestID("click-count").Text(); got != "1" {
		t.Fatalf("click-count after composed Click = %q, want %q", got, "1")
	}
	clsAfter, _ := btn.Attr("class")
	if len(strings.Fields(clsAfter)) <= len(strings.Fields(clsBefore)) {
		t.Fatalf("expected reactive css.When class to be added after click: before=%q after=%q", clsBefore, clsAfter)
	}
}

func TestGlobalDocumentAndWindowEventsLifecycle(t *testing.T) {
	showBranch := rx.New(true)
	lastDocKey := rx.New("")
	stopDoc := false
	secondDocCalls := 0

	winCalls := 0
	stopWin := false
	secondWinCalls := 0

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Span(h.TestID("doc-key"), h.Text(lastDocKey.Get)),
			h.If(showBranch.Get, func(_ context.Context) h.Node {
				return h.Div(
					h.TestID("global-host"),
					h.OnDocument("keydown", func(e h.Event) {
						lastDocKey.Set(e.Key())
						if e.Key() == "Escape" {
							e.PreventDefault()
						}
						if stopDoc {
							e.StopPropagation()
						}
					}),
					h.OnDocument("keydown", func(h.Event) {
						secondDocCalls++
					}),
					h.OnWindow("resize", func(e h.Event) {
						winCalls++
						if stopWin {
							e.StopPropagation()
						}
					}, h.Prevent()),
					h.OnWindow("resize", func(h.Event) {
						secondWinCalls++
					}),
				)
			}),
		)
	})

	// Document keydown without PreventDefault or StopPropagation
	if prevented := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "a"}); prevented {
		t.Fatal("DispatchDocumentEvent(a) returned prevented=true, want false")
	}
	if got := dom.ByTestID("doc-key").Text(); got != "a" {
		t.Fatalf("doc-key = %q, want %q", got, "a")
	}
	if secondDocCalls != 1 {
		t.Fatalf("secondDocCalls = %d, want 1", secondDocCalls)
	}

	// Document keydown with PreventDefault and StopPropagation
	stopDoc = true
	if prevented := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "Escape"}); !prevented {
		t.Fatal("DispatchDocumentEvent(Escape) returned prevented=false, want true")
	}
	if got := dom.ByTestID("doc-key").Text(); got != "Escape" {
		t.Fatalf("doc-key = %q, want %q", got, "Escape")
	}
	if secondDocCalls != 1 {
		t.Fatalf("secondDocCalls after StopPropagation = %d, want 1", secondDocCalls)
	}

	// Window resize with h.Prevent() and without StopPropagation
	if prevented := dom.DispatchWindowEvent("resize", view.EventData{}); !prevented {
		t.Fatal("DispatchWindowEvent(resize) returned prevented=false, want true")
	}
	if winCalls != 1 || secondWinCalls != 1 {
		t.Fatalf("window calls = (%d, %d), want (1, 1)", winCalls, secondWinCalls)
	}

	// Window resize with StopPropagation blocks second listener
	stopWin = true
	if prevented := dom.DispatchWindowEvent("resize", view.EventData{}); !prevented {
		t.Fatal("DispatchWindowEvent(resize, stop) returned prevented=false, want true")
	}
	if winCalls != 2 || secondWinCalls != 1 {
		t.Fatalf("window calls after stop = (%d, %d), want (2, 1)", winCalls, secondWinCalls)
	}

	// Unmount enclosing h.If branch -> both document and window listeners must be cleaned up.
	showBranch.Set(false)
	dom.Flush()
	if dom.ByTestID("global-host").Exists() {
		t.Fatal("expected global-host to be unmounted")
	}

	if prevented := dom.DispatchDocumentEvent("keydown", view.EventData{Key: "Enter"}); prevented {
		t.Fatal("unmounted document listener should not prevent default")
	}
	if got := dom.ByTestID("doc-key").Text(); got != "Escape" {
		t.Fatalf("unmounted document listener still fired: doc-key = %q, want %q", got, "Escape")
	}
	if secondDocCalls != 1 {
		t.Fatalf("unmounted second document listener still fired: %d", secondDocCalls)
	}

	if prevented := dom.DispatchWindowEvent("resize", view.EventData{}); prevented {
		t.Fatal("unmounted window listener should not prevent default")
	}
	if winCalls != 2 || secondWinCalls != 1 {
		t.Fatalf("unmounted window listeners still fired: (%d, %d)", winCalls, secondWinCalls)
	}
}

func TestEventBubblingAcrossElementRemoval(t *testing.T) {
	t.Run("bubbles to ancestors after child unmounts subtree during dispatch", func(t *testing.T) {
		show := rx.New(true)
		var order []string
		var dom *testkit.TestDOM

		dom = testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Div(
				h.TestID("outer"),
				h.On("click", func(h.Event) {
					order = append(order, "outer")
				}),
				h.If(show.Get, func(_ context.Context) h.Node {
					return h.Div(
						h.TestID("inner-wrap"),
						h.On("click", func(h.Event) {
							order = append(order, "inner-wrap")
						}),
						h.Button(
							h.TestID("remove-btn"),
							h.On("click", func(h.Event) {
								order = append(order, "child")
								show.Set(false)
								dom.Flush()
							}),
							h.T("Remove"),
						),
					)
				}),
			)
		})

		dom.ByTestID("remove-btn").Click()

		if dom.ByTestID("remove-btn").Exists() || dom.ByTestID("inner-wrap").Exists() {
			t.Fatal("expected child and inner-wrap to be unmounted during click")
		}
		// inner-wrap's owner (the h.If branch) was disposed by the child's
		// handler, so its handler is skipped: app/events_wasm.go dispatchOnSlot
		// finds no slot and invokeEntry returns on a disposed owner.
		got := strings.Join(order, ">")
		if got != "child>outer" {
			t.Fatalf("bubbling order = %q, want %q", got, "child>outer")
		}
	})

	t.Run("StopPropagation halts bubbling when child unmounts subtree", func(t *testing.T) {
		show := rx.New(true)
		var order []string
		var dom *testkit.TestDOM

		dom = testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Div(
				h.TestID("outer"),
				h.On("click", func(h.Event) {
					order = append(order, "outer")
				}),
				h.If(show.Get, func(_ context.Context) h.Node {
					return h.Div(
						h.TestID("inner-wrap"),
						h.On("click", func(h.Event) {
							order = append(order, "inner-wrap")
						}),
						h.Button(
							h.TestID("remove-stop-btn"),
							h.On("click", func(e h.Event) {
								order = append(order, "child")
								e.StopPropagation()
								show.Set(false)
								dom.Flush()
							}),
							h.T("Remove and Stop"),
						),
					)
				}),
			)
		})

		dom.ByTestID("remove-stop-btn").Click()

		if dom.ByTestID("remove-stop-btn").Exists() || dom.ByTestID("inner-wrap").Exists() {
			t.Fatal("expected child and inner-wrap to be unmounted during click")
		}
		got := strings.Join(order, ">")
		if got != "child" {
			t.Fatalf("bubbling order with StopPropagation = %q, want %q", got, "child")
		}
	})
}
