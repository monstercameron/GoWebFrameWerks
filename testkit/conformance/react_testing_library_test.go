//go:build !js || !wasm

package conformance_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type signupDTO struct {
	Email string
	Age   int
}

type fakeRPCFieldErr struct {
	fields map[string]string
}

func (e fakeRPCFieldErr) Error() string                  { return "validation failed" }
func (e fakeRPCFieldErr) FieldErrors() map[string]string { return e.fields }

func byLabelText(dom *testkit.TestDOM, label string) *testkit.TestEl {
	return dom.ByLabel(label)
}

func byPlaceholder(dom *testkit.TestDOM, placeholder string) *testkit.TestEl {
	matches := dom.QueryAll("[placeholder=" + placeholder + "]")
	if len(matches) == 0 {
		return dom.ByTestID("__missing_placeholder_" + placeholder)
	}
	return matches[0]
}

// Adapted from @testing-library/react queries + facebook/react DOM/Events suites.
func TestReactTestingLibraryQueriesAndEventsConformance(t *testing.T) {
	t.Parallel()

	parentClicks := 0
	childClicks := 0
	stopChildClicks := 0
	submitCount := 0
	var defaultPreventedInSubmit bool
	var mountedElRef h.ElRef
	mountHookRan := false
	unmountHookRan := false

	attrVal := rx.New("v1")
	disabled := rx.New(false)
	count := rx.New(3)
	msg := rx.New("hello")
	isActive := rx.New(false)
	cssProp := rx.New("12px")

	activeStyle := css.Style(css.Padding(css.Px(8)), css.Color("#111"))

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.Nav(h.A(h.Href("/docs"), h.Text("Docs"))),
			h.Main(
				h.H1(h.Text("Dashboard")),
				h.Label(h.HtmlFor("user-input"), h.Text("Username")),
				h.Input(
					h.ID("user-input"),
					h.Type("text"),
					h.Placeholder("enter-name"),
				),
				h.Div(
					h.OnClick(func(_ h.Event) { parentClicks++ }),
					h.Button(
						h.Attr("data-testid", "bubble-btn"),
						h.Click(func() { childClicks++ }),
						h.T("Bubble"),
					),
					h.Button(
						h.Attr("data-testid", "stop-btn"),
						h.OnClick(func(ev h.Event) {
							ev.StopPropagation()
							stopChildClicks++
						}),
						h.T("Stop"),
					),
				),
				h.Form(
					h.Submit(func() {
						submitCount++
					}),
					h.OnSubmit(func(ev h.Event) {
						defaultPreventedInSubmit = ev.DefaultPrevented()
					}),
					h.Button(
						h.Type("submit"),
						h.Ref(&mountedElRef),
						h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
							mountHookRan = true
							rx.OnCleanup(mCtx, func() { unmountHookRan = true })
						}),
						activeStyle,
						css.When(isActive.Get, css.Bg("#22c55e")),
						css.BindProp("--pad", cssProp.Get),
						h.BindAttr("data-state", attrVal.Get),
						h.BindBoolAttr("disabled", disabled.Get),
						h.T("Save Form"),
					),
				),
				h.P(h.Attr("data-testid", "count"), h.BindInt(count.Get)),
				h.P(h.Attr("data-testid", "msg"), h.BindText(msg.Get)),
			),
		)
	})

	// Testing-Library queries: ByRole, ByLabelText, ByText, ByTestID, ByPlaceholder, QueryAll
	if !dom.ByRole("navigation").Exists() || !dom.ByRole("main").Exists() {
		t.Fatal("missing landmark roles")
	}
	if !dom.ByRole("heading", "Dashboard").Exists() || !dom.ByRole("link", "Docs").Exists() {
		t.Fatal("missing heading or link by role+name")
	}
	if !byLabelText(dom, "Username").Exists() {
		t.Fatal("ByLabelText failed for Username")
	}
	if !byPlaceholder(dom, "enter-name").Exists() {
		t.Fatal("ByPlaceholder failed for enter-name")
	}
	if dom.ByText("Dashboard").Text() != "Dashboard" {
		t.Fatal("ByText failed")
	}
	if len(dom.QueryAll("button")) != 3 {
		t.Fatalf("QueryAll(button) = %d, want 3", len(dom.QueryAll("button")))
	}

	// Bubbling & StopPropagation
	dom.ByTestID("bubble-btn").Click()
	if childClicks != 1 || parentClicks != 1 {
		t.Fatalf("bubbling got child=%d parent=%d, want (1, 1)", childClicks, parentClicks)
	}
	dom.ByTestID("stop-btn").Click()
	if stopChildClicks != 1 || parentClicks != 1 {
		t.Fatalf("StopPropagation failed: stopChild=%d parent=%d", stopChildClicks, parentClicks)
	}

	// Submit auto-preventDefault + OnMount + ElRef
	saveBtn := dom.ByRole("button", "Save Form")
	saveBtn.Click()
	if submitCount != 1 || !defaultPreventedInSubmit {
		t.Fatalf("Submit got count=%d defaultPrevented=%v", submitCount, defaultPreventedInSubmit)
	}
	if !mountHookRan || !mountedElRef.IsConnected() {
		t.Fatal("OnMount / ElRef failed")
	}

	// Reactive attrs, bool attrs, BindText, BindInt, css.When
	attrVal.Set("v2")
	disabled.Set(true)
	count.Set(42)
	msg.Set("updated")
	isActive.Set(true)
	cssProp.Set("24px")
	dom.Flush()
	if v, ok := saveBtn.Attr("data-state"); !ok || v != "v2" {
		t.Fatalf("BindAttr got (%q, %v)", v, ok)
	}
	if _, ok := saveBtn.Attr("disabled"); !ok {
		t.Fatal("BindBoolAttr disabled not set")
	}
	if dom.ByTestID("count").Text() != "42" || dom.ByTestID("msg").Text() != "updated" {
		t.Fatalf("BindInt/BindText failed: %q / %q", dom.ByTestID("count").Text(), dom.ByTestID("msg").Text())
	}

	// Unmount cleanup
	dom.QueryAll("button")[0].Click() // verify still live before cleanup
	if unmountHookRan {
		t.Fatal("unmountHookRan before owner disposal")
	}
	// Disposing via test Env cleanup or explicit mount in subtest checks unmountHookRan:
	dom2 := testkit.Mount(t, func(ctx context.Context) h.Node {
		show := rx.New(true)
		return h.Div(
			h.Button(h.Text("Hide"), h.Click(func() { show.Set(false) })),
			h.If(show.Get, func(_ context.Context) h.Node {
				return h.Span(h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
					rx.OnCleanup(mCtx, func() { unmountHookRan = true })
				}), h.Text("Child"))
			}),
		)
	})
	dom2.ByRole("button", "Hide").Click()
	if !unmountHookRan {
		t.Fatal("OnMount cleanup did not run on unmount")
	}
}

// Adapted from @testing-library/react & React controlled forms + validate.Schema/Form.
func TestReactControlledFormsAndValidationConformance(t *testing.T) {
	t.Parallel()

	schema := validate.NewSchema(
		validate.Field("email", func(s signupDTO) string { return s.Email },
			validate.Required("email required"),
			validate.Email("invalid email"),
		),
		validate.Field("age", func(s signupDTO) int { return s.Age },
			validate.Range(18, 120, "must be 18+"),
		),
	)

	var submitted []string
	var form *validate.Form[signupDTO]
	accepted := rx.New(false)
	role := rx.New("viewer")

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		form = validate.NewForm(ctx, signupDTO{Email: "", Age: 16}, schema)
		emailSig := rx.New("")

		return h.Form(
			h.OnSubmit(func(ev h.Event) {
				ev.PreventDefault()
				form.SetField("email", emailSig.Peek())
				if form.Validate() {
					submitted = append(submitted, emailSig.Peek()+":"+role.Peek())
				}
			}),
			h.Label(h.HtmlFor("email"), h.Text("Email")),
			h.Input(h.ID("email"), h.Type("email"), h.BindValue(emailSig)),
			h.Span(h.Attr("data-testid", "email-err"), h.BindText(form.FieldError("email").Get)),
			h.Label(
				h.Text("Accept Terms"),
				h.Input(h.Type("checkbox"), h.BindChecked(accepted)),
			),
			h.Select(
				h.Aria("label", "Role"),
				h.BindSelect(role),
				h.Option(h.Value("viewer"), h.Text("Viewer")),
				h.Option(h.Value("admin"), h.Text("Admin")),
			),
			h.Button(h.Type("submit"), h.Text("Submit")),
		)
	})

	// Invalid submit -> client schema validation populates FieldError
	dom.ByRole("button", "Submit").Click()
	if len(submitted) != 0 {
		t.Fatal("invalid form should not submit")
	}
	if got := dom.ByTestID("email-err").Text(); got != "email required" {
		t.Fatalf("email error = %q, want %q", got, "email required")
	}

	// Fix email + age, toggle checkbox, change select, submit
	dom.ByLabel("Email").Input("alice@example.com")
	form.SetField("age", "25")
	dom.ByLabel("Accept Terms").Click()
	dom.ByLabel("Role").Change("admin")
	dom.ByRole("button", "Submit").Click()

	if !accepted.Peek() || role.Peek() != "admin" {
		t.Fatalf("controlled checkbox/select state = (%v, %q)", accepted.Peek(), role.Peek())
	}
	if len(submitted) != 1 || submitted[0] != "alice@example.com:admin" {
		t.Fatalf("submitted = %v, want [alice@example.com:admin]", submitted)
	}

	// Server RPC field error mapping via ApplyRPCError
	form.ApplyRPCError(fakeRPCFieldErr{fields: map[string]string{"email": "already registered"}})
	dom.Flush()
	if got := dom.ByTestID("email-err").Text(); got != "already registered" {
		t.Fatalf("server field error = %q, want %q", got, "already registered")
	}
}

// Adapted from React SSR/Hydration + mismatch recovery + GoWebFrameWerks NewRoot + leak check.
func TestReactSSRHydrationMismatchAndNewRootConformance(t *testing.T) {
	t.Parallel()

	// 1. Bare component via app.NewRoot + i18n RTL + head.TitleTemplate + BindTitle
	clicks := rx.New(0)
	rootApp := app.NewRoot(
		func(ctx context.Context) h.Node {
			loc := i18n.Locale(ctx)
			return h.Div(
				head.TitleTemplate("%s | Portal"),
				head.BindTitle(func(tr *rx.Track) string {
					return "Count " + string(rune('0'+clicks.Get(tr)))
				}),
				h.Attr("data-testid", "dir-box"),
				h.BindAttr("dir", func(tr *rx.Track) string {
					return i18n.Dir(loc.Get(tr))
				}),
				h.Span(h.Attr("data-testid", "cnt"), h.BindInt(clicks.Get)),
				h.Button(h.Text("Inc"), h.Click(func() { clicks.Update(func(v int) int { return v + 1 }) })),
				h.Button(h.Text("Arabic"), h.Click(func() { i18n.SetLocale(ctx, "ar") })),
			)
		},
		app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "ar"}}),
		app.WithBuildHash("conf-1"),
	)

	env := testkit.New(t, testkit.WithApp(rootApp), testkit.InitialURL("/"))
	dom := env.HydrateSSR("/")
	if dom.Title() != "Count 0 | Portal" {
		t.Fatalf("initial hydrated Title = %q", dom.Title())
	}
	if dir, _ := dom.ByTestID("dir-box").Attr("dir"); dir != "ltr" {
		t.Fatalf("initial dir = %q, want ltr", dir)
	}

	dom.ByRole("button", "Inc").Click()
	dom.ByRole("button", "Arabic").Click()
	if dom.ByTestID("cnt").Text() != "1" || dom.Title() != "Count 1 | Portal" {
		t.Fatalf("post-hydration updates failed: cnt=%q title=%q", dom.ByTestID("cnt").Text(), dom.Title())
	}
	if dir, _ := dom.ByTestID("dir-box").Attr("dir"); dir != "rtl" {
		t.Fatalf("RTL dir after locale switch = %q, want rtl", dir)
	}

	// Verify zero leaked owners, timers, or frame subscribers.
	env.AssertNoLeaks()

	// 2. Mismatch recovery on tampered SSR HTML
	rMux := router.New()
	rMux.Handle("/m", func(_ context.Context, _ *router.Context) h.Node {
		c := rx.New(0)
		return h.Div(
			h.Button(h.Text("Tap"), h.Click(func() { c.Update(func(v int) int { return v + 1 }) })),
			h.Span(h.Attr("data-testid", "val"), h.BindInt(c.Get)),
		)
	})
	mApp := app.New(rMux)
	mDom, warns := testkit.RoundTripHydrateMismatch(t, mApp, "/m", func(raw string) string {
		return strings.Replace(raw, `<button data-fw="0">Tap</button>`, `<div data-fw="0">Tampered</div>`, 1)
	})
	if len(warns) == 0 || !strings.Contains(warns[0], string(errcode.HydrateMismatch)) {
		t.Fatalf("expected %s warning, got %v", errcode.HydrateMismatch, warns)
	}
	mDom.ByRole("button", "Tap").Click()
	if mDom.ByTestID("val").Text() != "1" {
		t.Fatalf("recovered subtree did not handle click: val=%q", mDom.ByTestID("val").Text())
	}
}

// Security conformance: sanitize.URL, sanitize.Srcset, sanitize.HTML, and blocked h.* builders.
func TestReactSecuritySanitizationConformance(t *testing.T) {
	t.Parallel()

	unsafeURLs := []string{
		"javascript:alert(1)",
		"java\tscript:alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
	}
	for _, u := range unsafeURLs {
		safe, ok := sanitize.URL(u)
		if ok || safe != "about:blank" {
			t.Fatalf("sanitize.URL(%q) = (%q, %v), want (about:blank, false)", u, safe, ok)
		}
	}
	if safe, ok := sanitize.URL("https://example.com/ok"); !ok || safe != "https://example.com/ok" {
		t.Fatalf("safe URL rejected: (%q, %v)", safe, ok)
	}

	gotSrcset := sanitize.Srcset("javascript:alert(1) 1x, https://cdn.example/a.png 2x, data:text/html,xss 3x")
	if gotSrcset != "https://cdn.example/a.png 2x" {
		t.Fatalf("sanitize.Srcset = %q", gotSrcset)
	}

	mxss := `<p>Safe</p><svg><script>alert(1)</script></svg><math><mtext></mtext></math><style>body{display:none}</style><a href="javascript:evil()" onclick="alert(1)" style="color:red">Click</a>`
	clean := sanitize.HTML(mxss, sanitize.DefaultPolicy()).String()
	for _, forbidden := range []string{"<svg", "<math", "<script", "<style", "onclick", "javascript:", "style="} {
		if strings.Contains(strings.ToLower(clean), forbidden) {
			t.Fatalf("sanitize.HTML leaked %q in %q", forbidden, clean)
		}
	}
	if !strings.Contains(clean, "<p>Safe</p>") || !strings.Contains(clean, `href="about:blank"`) {
		t.Fatalf("sanitize.HTML mangled safe content: %q", clean)
	}

	// Blocked attributes and elements panic with FW-SEC-UNSAFE-ATTR in dev builds.
	assertPanicsErrCode(t, errcode.SecUnsafeAttr, func() { _ = h.Attr("style", "color:red") })
	assertPanicsErrCode(t, errcode.SecUnsafeAttr, func() { _ = h.Elem("script") })
	assertPanicsErrCode(t, errcode.SecUnsafeAttr, func() { _ = h.Attr(`id="x" onclick=1`, "") })
}
