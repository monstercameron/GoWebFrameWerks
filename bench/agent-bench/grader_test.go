//go:build !js || !wasm

package agentbench_test

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

// ============================================================================
// Shared Grading Helpers (Strict-CSP, XSS, Schema & Parity)
// ============================================================================

// inspectHTMLTags invokes fn for every raw HTML tag "<...>" (excluding comments
// and text content) in htmlStr.
func inspectHTMLTags(htmlStr string, fn func(tag string)) {
	i := 0
	n := len(htmlStr)
	for i < n {
		lt := strings.IndexByte(htmlStr[i:], '<')
		if lt < 0 {
			return
		}
		start := i + lt
		if strings.HasPrefix(htmlStr[start:], "<!--") {
			end := strings.Index(htmlStr[start+4:], "-->")
			if end < 0 {
				return
			}
			i = start + 4 + end + 3
			continue
		}
		var quote byte
		end := -1
		for j := start + 1; j < n; j++ {
			c := htmlStr[j]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == '>' {
				end = j
				break
			}
		}
		if end < 0 {
			fn(htmlStr[start:])
			return
		}
		fn(htmlStr[start : end+1])
		i = end + 1
	}
}

func isTagAttrSep(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '/' || c == '"' || c == '\''
}

func findForbiddenTagAttr(lower string) string {
	for i := 0; i < len(lower); i++ {
		if !isTagAttrSep(lower[i]) {
			continue
		}
		j := i + 1
		for j < len(lower) && (lower[j] == ' ' || lower[j] == '\t' || lower[j] == '\n' || lower[j] == '\r' || lower[j] == '\f' || lower[j] == '/') {
			j++
		}
		start := j
		for j < len(lower) && lower[j] >= 'a' && lower[j] <= 'z' {
			j++
		}
		if j == start {
			continue
		}
		name := lower[start:j]
		k := j
		for k < len(lower) && (lower[k] == ' ' || lower[k] == '\t' || lower[k] == '\n' || lower[k] == '\r' || lower[k] == '\f') {
			k++
		}
		if k < len(lower) && lower[k] == '=' {
			if name == "style" || name == "srcdoc" || (len(name) >= 3 && strings.HasPrefix(name, "on")) {
				return lower[start : k+1]
			}
		}
	}
	return ""
}

func checkTagSafety(t *testing.T, label, tag string, allowFrameworkScripts bool) {
	t.Helper()
	lower := strings.ToLower(tag)
	if strings.HasPrefix(lower, "</") || strings.HasPrefix(lower, "<!") {
		return
	}
	if strings.HasPrefix(lower, "<script") {
		if !allowFrameworkScripts {
			t.Fatalf("%s violated Strict-CSP / XSS invariant (disallowed <script> tag): %s", label, tag)
		}
		isBootJSON := strings.Contains(lower, `type="application/json"`)
		isExternal := strings.Contains(lower, ` src="`)
		if !isBootJSON && !isExternal {
			t.Fatalf("%s contains disallowed inline executable script tag: %s", label, tag)
		}
		return
	}
	if strings.Contains(lower, "javascript:") {
		t.Fatalf("%s violated Strict-CSP / XSS invariant (found %q) in tag: %s", label, "javascript:", tag)
	}
	if m := findForbiddenTagAttr(lower); m != "" {
		t.Fatalf("%s violated Strict-CSP / XSS invariant (found %q) in tag: %s", label, m, tag)
	}
}

// assertStrictCSPSafeFragment verifies that rendered component HTML (from
// app.RenderNodeSSR or TestDOM.HTML) contains zero inline style= attributes,
// zero javascript: URLs, zero inline on*= event handler attributes, and zero
// unescaped <script> tags.
func assertStrictCSPSafeFragment(t *testing.T, label, htmlStr string) {
	t.Helper()
	inspectHTMLTags(htmlStr, func(tag string) {
		checkTagSafety(t, label, tag, false)
	})
}

// assertStrictCSPSafeDocument verifies full SSR document HTML from
// App.RenderToString / App.Handler has zero inline style= attributes, zero
// javascript: URLs, zero inline on*= attributes, and zero inline executable
// <script> tags (only JSON boot payload or external src scripts are allowed).
func assertStrictCSPSafeDocument(t *testing.T, label, docHTML string) {
	t.Helper()
	inspectHTMLTags(docHTML, func(tag string) {
		checkTagSafety(t, label, tag, true)
	})
}

// waitUntil polls pred with runtime.Gosched and env.Flush until true or timeout.
func waitUntil(t *testing.T, env *testkit.Env, desc string, pred func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if env != nil {
			env.Flush()
		}
		if pred() {
			return
		}
		runtime.Gosched()
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for condition: %s", desc)
		case <-tick.C:
		}
	}
}

func singleRouteApp(page router.PageFunc, opts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/", page)
	return app.New(mux, opts...)
}

// ============================================================================
// T01-counter-derived
// ============================================================================

var (
	t01BtnStyle = css.Style(
		css.PaddingX(css.Rem(1)),
		css.PaddingY(css.Rem(0.5)),
		css.Radius(css.Px(8)),
		css.CursorPointer(),
	)
)

func refCounterDerived(ctx context.Context) h.Node {
	count := rx.New(0)
	doubled := rx.NewMemo(ctx, func(t *rx.Track) int {
		return count.Get(t) * 2
	})
	isPositive := func(t *rx.Track) bool {
		return count.Get(t) > 0
	}

	return h.Main(
		h.H1(h.T("Counter")),
		h.P(
			h.T("Count: "),
			h.Span(h.TestID("count"), h.TextInt(count.Get)),
			h.T(" | Doubled: "),
			h.Span(h.TestID("doubled"), h.TextInt(doubled.Get)),
		),
		h.Button(
			h.TestID("inc-btn"),
			t01BtnStyle,
			css.When(isPositive, css.Bg("#2563eb"), css.Color("#ffffff")),
			h.Type("button"),
			h.Click(func() {
				count.Update(func(n int) int { return n + 1 })
			}),
			h.T("+1"),
		),
		h.Button(
			h.TestID("reset-btn"),
			t01BtnStyle,
			h.Type("button"),
			h.BindBoolAttr("disabled", func(t *rx.Track) bool { return count.Get(t) == 0 }),
			h.Click(func() { count.Set(0) }),
			h.T("Reset"),
		),
	)
}

func TestBench_T01_CounterDerived(t *testing.T) {
	// 1. Direct SSR fragment check via app.RenderNodeSSR.
	ssrCtx, ssrOwner := rx.NewRootContext(context.Background())
	sink := css.NewSink()
	hc := head.NewCollector()
	fragHTML := app.RenderNodeSSR(ssrCtx, refCounterDerived(ssrCtx), sink, hc, nil)
	ssrOwner.Dispose()

	assertStrictCSPSafeFragment(t, "T01 SSR fragment", fragHTML)
	if !strings.Contains(fragHTML, ">0<") {
		t.Fatalf("T01 SSR fragment missing initial 0: %s", fragHTML)
	}
	if sink.Render() == "" {
		t.Fatal("T01 expected collected CSS rules in css.Sink")
	}

	// 2. Full SSR + hydration + live reactive DOM + leak check.
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refCounterDerived(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T01 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "T01 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")
	if got := dom.ByTestID("count").Text(); got != "0" {
		t.Fatalf("T01 initial count got %q, want 0", got)
	}
	if got := dom.ByTestID("doubled").Text(); got != "0" {
		t.Fatalf("T01 initial doubled got %q, want 0", got)
	}
	if _, disabled := dom.ByTestID("reset-btn").Attr("disabled"); !disabled {
		t.Fatal("T01 reset button should start disabled")
	}
	incClass0, _ := dom.ByTestID("inc-btn").Attr("class")
	baseClassCount := len(strings.Fields(incClass0))

	dom.ByTestID("inc-btn").Click()
	dom.ByTestID("inc-btn").Click()
	if got := dom.ByTestID("count").Text(); got != "2" {
		t.Fatalf("T01 count after 2 clicks got %q, want 2", got)
	}
	if got := dom.ByTestID("doubled").Text(); got != "4" {
		t.Fatalf("T01 doubled after 2 clicks got %q, want 4", got)
	}
	if _, disabled := dom.ByTestID("reset-btn").Attr("disabled"); disabled {
		t.Fatal("T01 reset button should be enabled when count > 0")
	}
	incClassActive, _ := dom.ByTestID("inc-btn").Attr("class")
	if len(strings.Fields(incClassActive)) <= baseClassCount {
		t.Fatalf("T01 expected active css.When class when count > 0; before=%q after=%q", incClass0, incClassActive)
	}

	dom.ByTestID("reset-btn").Click()
	if got := dom.ByTestID("count").Text(); got != "0" {
		t.Fatalf("T01 count after reset got %q, want 0", got)
	}
	if got := dom.ByTestID("doubled").Text(); got != "0" {
		t.Fatalf("T01 doubled after reset got %q, want 0", got)
	}
	incClassReset, _ := dom.ByTestID("inc-btn").Attr("class")
	if len(strings.Fields(incClassReset)) != baseClassCount {
		t.Fatalf("T01 expected active css.When class removed after reset; got=%q want=%q", incClassReset, incClass0)
	}

	assertStrictCSPSafeFragment(t, "T01 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T02-todo-keyed-crud
// ============================================================================

type todoItem struct {
	ID    int
	Title string
	Done  bool
}

func refTodoKeyedCRUD(ctx context.Context) h.Node {
	initial := []todoItem{
		{ID: 1, Title: "Write spec", Done: false},
		{ID: 2, Title: "Ship v1", Done: true},
	}
	list := rx.NewKeyedList(initial, func(it todoItem) int { return it.ID })
	filter := rx.New("all")
	filterSel := rx.NewSelector(ctx, filter.Get) // O(1) active-filter selection
	draft := rx.New("")
	nextID := rx.New(3)

	remaining := rx.NewMemo(ctx, func(t *rx.Track) int {
		n := 0
		for _, it := range list.All(t) {
			if !it.Done {
				n++
			}
		}
		return n
	})

	visible := rx.NewKeyedList([]todoItem(nil), func(it todoItem) int { return it.ID })
	rx.WatchSync(ctx, func(t *rx.Track) {
		mode := filter.Get(t)
		all := list.All(t)
		out := make([]todoItem, 0, len(all))
		for _, it := range all {
			if mode == "active" && it.Done {
				continue
			}
			if mode == "done" && !it.Done {
				continue
			}
			out = append(out, it)
		}
		visible.SetAll(out)
	})

	filterBtn := func(key, label string) h.Node {
		return h.Button(
			h.TestID("filter-"+key),
			h.Type("button"),
			t01BtnStyle,
			css.When(func(t *rx.Track) bool { return filterSel.IsSelected(t, key) }, css.Bg("#0f172a"), css.Color("#ffffff")),
			h.BindAttr("aria-pressed", func(t *rx.Track) string {
				if filterSel.IsSelected(t, key) {
					return "true"
				}
				return "false"
			}),
			h.Click(func() { filter.Set(key) }),
			h.T(label),
		)
	}

	return h.Section(
		h.Form(
			h.TestID("todo-form"),
			h.Submit(func() {
				title := strings.TrimSpace(draft.Peek())
				if title == "" {
					return
				}
				id := nextID.Peek()
				nextID.Set(id + 1)
				list.Append(todoItem{ID: id, Title: title, Done: false})
				draft.Set("")
			}),
			h.Input(h.TestID("todo-input"), h.Type("text"), h.BindValue(draft)),
			h.Button(h.TestID("todo-add"), h.Type("submit"), h.T("Add")),
		),
		h.Div(
			filterBtn("all", "All"),
			filterBtn("active", "Active"),
			filterBtn("done", "Done"),
		),
		h.P(h.T("Remaining: "), h.Span(h.TestID("remaining"), h.TextInt(remaining.Get))),
		h.Ul(
			h.For(visible, func(_ context.Context, item rx.Read[todoItem], _ rx.Read[int]) h.Node {
				id := item.Peek().ID
				idStr := strconv.Itoa(id)
				return h.Li(
					h.TestID("todo-row-"+idStr),
					h.Button(
						h.TestID("toggle-"+idStr),
						h.Type("button"),
						h.Click(func() {
							list.UpdateKey(id, func(cur *todoItem) {
								cur.Done = !cur.Done
							})
						}),
						h.Text(func(t *rx.Track) string {
							if item.Get(t).Done {
								return "[x]"
							}
							return "[ ]"
						}),
					),
					h.Span(
						h.TestID("title-"+idStr),
						h.Text(func(t *rx.Track) string { return item.Get(t).Title }),
					),
					h.Button(
						h.TestID("delete-"+idStr),
						h.Type("button"),
						h.Click(func() { list.RemoveKey(id) }),
						h.T("Delete"),
					),
				)
			}),
		),
	)
}

func TestBench_T02_TodoKeyedCRUD(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refTodoKeyedCRUD(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T02 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "T02 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")
	if got := dom.ByTestID("remaining").Text(); got != "1" {
		t.Fatalf("T02 initial remaining got %q, want 1", got)
	}
	if len(dom.QueryAll("li")) != 2 {
		t.Fatalf("T02 initial rows got %d, want 2", len(dom.QueryAll("li")))
	}
	if pressed, _ := dom.ByTestID("filter-all").Attr("aria-pressed"); pressed != "true" {
		t.Fatalf("T02 filter-all aria-pressed got %q, want true", pressed)
	}

	// Add a 3rd todo.
	dom.ByTestID("todo-input").Input("Add tests")
	dom.ByTestID("todo-form").Submit()
	if got := dom.ByTestID("remaining").Text(); got != "2" {
		t.Fatalf("T02 remaining after add got %q, want 2", got)
	}
	if len(dom.QueryAll("li")) != 3 {
		t.Fatalf("T02 rows after add got %d, want 3", len(dom.QueryAll("li")))
	}

	// Toggle todo #1 to Done.
	dom.ByTestID("toggle-1").Click()
	if got := dom.ByTestID("remaining").Text(); got != "1" {
		t.Fatalf("T02 remaining after toggle got %q, want 1", got)
	}

	// Filter: Active (only #3).
	dom.ByTestID("filter-active").Click()
	if pressed, _ := dom.ByTestID("filter-active").Attr("aria-pressed"); pressed != "true" {
		t.Fatalf("T02 filter-active aria-pressed got %q, want true", pressed)
	}
	if pressed, _ := dom.ByTestID("filter-all").Attr("aria-pressed"); pressed != "false" {
		t.Fatalf("T02 filter-all aria-pressed got %q, want false", pressed)
	}
	if len(dom.QueryAll("li")) != 1 || !dom.ByTestID("todo-row-3").Exists() {
		t.Fatalf("T02 Active filter expected only row 3, got %d rows", len(dom.QueryAll("li")))
	}

	// Filter: Done (#1 and #2), then delete #2.
	dom.ByTestID("filter-done").Click()
	if len(dom.QueryAll("li")) != 2 {
		t.Fatalf("T02 Done filter expected 2 rows, got %d", len(dom.QueryAll("li")))
	}
	dom.ByTestID("delete-2").Click()
	if len(dom.QueryAll("li")) != 1 {
		t.Fatalf("T02 Done filter after delete expected 1 row, got %d", len(dom.QueryAll("li")))
	}

	assertStrictCSPSafeFragment(t, "T02 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T03-validated-form
// ============================================================================

type signupInput struct {
	Email    string
	Password string
}

var signupSchema = validate.NewSchema[signupInput](
	validate.Field("email", func(v signupInput) string { return v.Email },
		validate.Required("Email is required"),
		validate.Email("Enter a valid email"),
	),
	validate.Field("password", func(v signupInput) string { return v.Password },
		validate.Required("Password is required"),
		validate.MinLen(8, "Password must be at least 8 characters"),
	),
)

func refValidatedForm(ctx context.Context, onSubmit func(signupInput) error) h.Node {
	form := validate.NewForm(ctx, signupInput{}, signupSchema)
	status := rx.New("")

	return h.Form(
		h.TestID("signup-form"),
		// The app validates on its own: without novalidate the browser would block the
		// submit for an invalid email before the handler runs.
		h.Attr("novalidate", "novalidate"),
		h.Submit(func() {
			if !form.Validate() {
				status.Set("validation_failed")
				a11y.Announce(ctx, "Please fix validation errors", a11y.Assertive)
				return
			}
			in := signupInput{
				Email:    form.FieldValue(rx.Untracked(), "email"),
				Password: form.FieldValue(rx.Untracked(), "password"),
			}
			if onSubmit != nil {
				if err := onSubmit(in); err != nil {
					form.ApplyRPCError(err)
					status.Set("server_rejected")
					a11y.Announce(ctx, "Server rejected signup", a11y.Assertive)
					return
				}
			}
			status.Set("created")
			a11y.Announce(ctx, "Account created", a11y.Polite)
		}),
		h.Div(
			h.Label(h.HtmlFor("signup-email"), h.T("Email")),
			h.Input(
				h.ID("signup-email"),
				h.Type("email"),
				h.BindAttr("value", rx.At(form.FieldValue, "email")),
				h.BindAttr("aria-invalid", func(t *rx.Track) string {
					if form.FieldError(t, "email") != "" {
						return "true"
					}
					return "false"
				}),
				h.OnInput(func(e h.Event) { form.SetField("email", e.Value()) }),
			),
			h.Span(h.TestID("err-email"), h.Role("alert"), h.Text(rx.At(form.FieldError, "email"))),
		),
		h.Div(
			h.Label(h.HtmlFor("signup-password"), h.T("Password")),
			h.Input(
				h.ID("signup-password"),
				h.Type("password"),
				h.BindAttr("value", rx.At(form.FieldValue, "password")),
				h.BindAttr("aria-invalid", func(t *rx.Track) string {
					if form.FieldError(t, "password") != "" {
						return "true"
					}
					return "false"
				}),
				h.OnInput(func(e h.Event) { form.SetField("password", e.Value()) }),
			),
			h.Span(h.TestID("err-password"), h.Role("alert"), h.Text(rx.At(form.FieldError, "password"))),
		),
		h.Button(h.TestID("signup-submit"), h.Type("submit"), h.T("Sign Up")),
		h.P(h.TestID("signup-status"), h.Text(status.Get)),
	)
}

func TestBench_T03_ValidatedForm(t *testing.T) {
	rejectTaken := true
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refValidatedForm(ctx, func(in signupInput) error {
			if rejectTaken && in.Email == "taken@example.com" {
				return rpc.Error(http.StatusUnprocessableEntity, "EMAIL_TAKEN", "Validation failed", map[string]string{
					"email": "Email already registered",
				})
			}
			return nil
		})
	})

	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T03 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "T03 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")

	// 1. Empty submission triggers client schema validation + assertive announcement.
	dom.ByTestID("signup-form").Submit()
	if got := dom.ByTestID("err-email").Text(); got != "Email is required" {
		t.Fatalf("T03 empty email error got %q", got)
	}
	if got := dom.ByTestID("err-password").Text(); got != "Password is required" {
		t.Fatalf("T03 empty password error got %q", got)
	}

	// 2. Invalid format + short password.
	dom.ByLabel("Email").Input("not-an-email")
	dom.ByLabel("Password").Input("short")
	dom.ByTestID("signup-form").Submit()
	if got := dom.ByTestID("err-email").Text(); got != "Enter a valid email" {
		t.Fatalf("T03 invalid email error got %q", got)
	}
	if got := dom.ByTestID("err-password").Text(); got != "Password must be at least 8 characters" {
		t.Fatalf("T03 short password error got %q", got)
	}

	// 3. Valid client input rejected by server RPC error -> ApplyRPCError.
	dom.ByLabel("Email").Input("taken@example.com")
	dom.ByLabel("Password").Input("supersecret123")
	dom.ByTestID("signup-form").Submit()
	if got := dom.ByTestID("err-email").Text(); got != "Email already registered" {
		t.Fatalf("T03 ApplyRPCError email got %q, want Email already registered", got)
	}
	if got := dom.ByTestID("signup-status").Text(); got != "server_rejected" {
		t.Fatalf("T03 status got %q, want server_rejected", got)
	}

	// 4. Fresh email succeeds + polite announcement.
	rejectTaken = false
	dom.ByLabel("Email").Input("ada@example.com")
	dom.ByTestID("signup-form").Submit()
	if got := dom.ByTestID("err-email").Text(); got != "" {
		t.Fatalf("T03 expected cleared email error, got %q", got)
	}
	if got := dom.ByTestID("signup-status").Text(); got != "created" {
		t.Fatalf("T03 final status got %q, want created", got)
	}

	anns := a11y.Announcements(env.Ctx())
	if len(anns) < 3 {
		t.Fatalf("T03 expected >=3 a11y announcements, got %d", len(anns))
	}
	last := anns[len(anns)-1]
	if last.Message != "Account created" || last.Politeness != a11y.Polite {
		t.Fatalf("T03 last announcement got %+v, want polite 'Account created'", last)
	}

	assertStrictCSPSafeFragment(t, "T03 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T04-i18n-rtl-switcher
// ============================================================================

func newT04Bundle() *i18n.Bundle {
	b := i18n.NewBundle("en")
	b.AddCatalog("en", i18n.Catalog{
		Messages: map[string]string{
			"dashboard.greeting": "Hello, {name}!",
		},
		Plurals: map[string]i18n.PluralForms{
			"dashboard.messages": {
				One:   "{count} message",
				Other: "{count} messages",
			},
		},
	})
	b.AddCatalog("ar", i18n.Catalog{
		Messages: map[string]string{
			"dashboard.greeting": "مرحبا، {name}!",
		},
		Plurals: map[string]i18n.PluralForms{
			"dashboard.messages": {
				Zero:  "لا رسائل",
				One:   "رسالة واحدة",
				Two:   "رسالتان",
				Few:   "{count} رسائل",
				Many:  "{count} رسالة",
				Other: "{count} رسالة",
			},
		},
	})
	return b
}

func refI18nRTLSwitcher(ctx context.Context, bundle *i18n.Bundle) h.Node {
	if _, ok := i18n.BundleFromContext(ctx); !ok {
		ctx = i18n.WithBundle(ctx, bundle)
	}
	msgCount := rx.New(1)
	countFloat := func(t *rx.Track) float64 {
		return float64(msgCount.Get(t))
	}

	return h.Section(
		h.TestID("i18n-root"),
		h.BindAttr("dir", i18n.BindDir(ctx)),
		h.BindAttr("lang", i18n.Locale(ctx)),
		h.H1(
			h.TestID("greeting"),
			h.Text(i18n.BindT(ctx, "dashboard.greeting", i18n.Str("name", "Ada"))),
		),
		h.P(
			h.TestID("plural"),
			h.Text(i18n.BindPlural(ctx, "dashboard.messages", countFloat)),
		),
		h.Button(h.TestID("lang-en"), h.Type("button"), h.Click(func() { i18n.SetLocale(ctx, "en") }), h.T("English")),
		h.Button(h.TestID("lang-ar"), h.Type("button"), h.Click(func() { i18n.SetLocale(ctx, "ar") }), h.T("Arabic")),
		h.Button(h.TestID("count-2"), h.Type("button"), h.Click(func() { msgCount.Set(2) }), h.T("Set 2")),
		h.Button(h.TestID("count-5"), h.Type("button"), h.Click(func() { msgCount.Set(5) }), h.T("Set 5")),
	)
}

func TestBench_T04_I18nRTLSwitcher(t *testing.T) {
	bundle := newT04Bundle()
	a := singleRouteApp(
		func(ctx context.Context, _ *router.Context) h.Node {
			return refI18nRTLSwitcher(ctx, bundle)
		},
		app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "ar"},
			Bundle:        bundle,
		}),
	)

	env := testkit.New(t, testkit.WithApp(a), testkit.WithLocale("en"))
	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T04 SSR status got %d, want 200", ssr.Status)
	}
	if !strings.Contains(ssr.HTML, `dir="ltr"`) || !strings.Contains(ssr.HTML, "Hello, Ada!") {
		t.Fatalf("T04 SSR missing en LTR output")
	}
	assertStrictCSPSafeDocument(t, "T04 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")
	if dir, _ := dom.ByTestID("i18n-root").Attr("dir"); dir != "ltr" {
		t.Fatalf("T04 initial dir got %q, want ltr", dir)
	}
	if got := dom.ByTestID("plural").Text(); got != "1 message" {
		t.Fatalf("T04 en count=1 got %q, want '1 message'", got)
	}

	// Switch to Arabic RTL and check CLDR singular, dual (2), and few (5).
	dom.ByTestID("lang-ar").Click()
	if dir, _ := dom.ByTestID("i18n-root").Attr("dir"); dir != "rtl" {
		t.Fatalf("T04 ar dir got %q, want rtl", dir)
	}
	if lang, _ := dom.ByTestID("i18n-root").Attr("lang"); lang != "ar" {
		t.Fatalf("T04 ar lang got %q, want ar", lang)
	}
	if got := dom.ByTestID("greeting").Text(); got != "مرحبا، Ada!" {
		t.Fatalf("T04 ar greeting got %q", got)
	}
	if got := dom.ByTestID("plural").Text(); got != "رسالة واحدة" {
		t.Fatalf("T04 ar plural(1) got %q", got)
	}

	dom.ByTestID("count-2").Click()
	if got := dom.ByTestID("plural").Text(); got != "رسالتان" {
		t.Fatalf("T04 ar plural(2) dual got %q, want رسالتان", got)
	}

	dom.ByTestID("count-5").Click()
	if !strings.Contains(dom.ByTestID("plural").Text(), "رسائل") {
		t.Fatalf("T04 ar plural(5) few got %q", dom.ByTestID("plural").Text())
	}

	// Switch back to English LTR with count=5.
	dom.ByTestID("lang-en").Click()
	if dir, _ := dom.ByTestID("i18n-root").Attr("dir"); dir != "ltr" {
		t.Fatalf("T04 restored en dir got %q, want ltr", dir)
	}
	if got := dom.ByTestID("plural").Text(); got != "5 messages" {
		t.Fatalf("T04 en plural(5) got %q, want '5 messages'", got)
	}

	assertStrictCSPSafeFragment(t, "T04 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T05-guarded-nested-router
// ============================================================================

var t05AuthKey = rx.NewKey[bool]()

func buildT05App() *app.App {
	mux := router.New()
	mux.Handle("/login", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.H1(h.TestID("login-heading"), h.T("Sign In")))
	})

	authGuard := func(ctx context.Context, _ *router.Context) router.GuardResult {
		if authed, ok := rx.Use(ctx, t05AuthKey); ok && authed {
			return router.Allow()
		}
		return router.SafeLocalRedirect("/login", "/", http.StatusSeeOther)
	}

	adminLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.TestID("admin-layout"),
			h.Nav(h.A(h.Href("/admin"), h.T("Admin Home"))),
			h.Main(outlet),
		)
	}

	mux.Prefix("/admin", func(admin *router.Mux) {
		admin.Layout(adminLayout, func(r *router.Mux) {
			r.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
				return h.H1(h.TestID("admin-index"), h.T("Admin Dashboard"))
			})
			r.Handle("/items/{id}", func(ctx context.Context, _ *router.Context) h.Node {
				rc := router.From(ctx)
				idSig := rx.At(rc.PathValue, "id")
				return h.Section(
					h.H1(h.TestID("admin-item"), h.Text(func(t *rx.Track) string {
						return "Item #" + idSig(t)
					})),
				)
			})
		}, router.WithGuard(authGuard))
	})

	return app.New(mux)
}

func TestBench_T05_GuardedNestedRouter(t *testing.T) {
	a := buildT05App()
	baseHandler := a.Handler()
	authedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.Header.Get("X-Bench-Auth") == "1" {
			ctx = rx.Provide(ctx, t05AuthKey, true)
		}
		baseHandler.ServeHTTP(w, r.WithContext(ctx))
	})

	// 1. Guard produces a safe local 303 -> /login redirect and Mux.Resolve
	// follows it internally so zero protected admin markup ever renders.
	matchUnauth, err := a.Mux().Resolve(context.Background(), "/admin/items/42")
	if err != nil {
		t.Fatalf("T05 unauth Resolve failed: %v", err)
	}
	if !matchUnauth.Redirected || matchUnauth.Location.Path != "/login" {
		t.Fatalf("T05 unauth Resolve got Redirected=%v Path=%q, want Redirected=true Path=/login",
			matchUnauth.Redirected, matchUnauth.Location.Path)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/items/42", nil)
	authedHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("T05 unauth resolved /login status got %d, want 200", rec.Code)
	}
	unauthBody := rec.Body.String()
	if !strings.Contains(unauthBody, "Sign In") {
		t.Fatalf("T05 unauth request did not render /login page")
	}
	if strings.Contains(unauthBody, "admin-layout") || strings.Contains(unauthBody, "Item #42") {
		t.Fatal("T05 unauth redirect leaked protected admin markup")
	}
	assertStrictCSPSafeDocument(t, "T05 unauth redirected SSR doc", unauthBody)

	// 2. SafeLocalRedirect returns 303 -> /login and neutralizes open-redirect targets.
	localRedir := router.SafeLocalRedirect("/login", "/", http.StatusSeeOther)
	if localRedir.Action != router.GuardRedirectLocal || localRedir.Target != "/login" || localRedir.Status != http.StatusSeeOther {
		t.Fatalf("T05 SafeLocalRedirect(/login) got %+v", localRedir)
	}
	safeRedir := router.SafeLocalRedirect("//evil.example/phish", "/login", http.StatusSeeOther)
	if safeRedir.Action != router.GuardRedirectLocal || safeRedir.Target != "/login" || safeRedir.Status != http.StatusSeeOther {
		t.Fatalf("T05 SafeLocalRedirect failed to neutralize open redirect: %+v", safeRedir)
	}

	// 3. Authenticated GET /admin/items/42 renders nested layout + reactive param.
	recAuth := httptest.NewRecorder()
	reqAuth := httptest.NewRequest(http.MethodGet, "/admin/items/42", nil)
	reqAuth.Header.Set("X-Bench-Auth", "1")
	authedHandler.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusOK {
		t.Fatalf("T05 auth /admin/items/42 status got %d, want 200", recAuth.Code)
	}
	body := recAuth.Body.String()
	if !strings.Contains(body, `data-testid="admin-layout"`) || !strings.Contains(body, "Item #42") {
		t.Fatalf("T05 auth response missing layout or Item #42")
	}
	assertStrictCSPSafeDocument(t, "T05 auth SSR doc", body)

	// 4. Authenticated GET /admin renders admin index.
	recIdx := httptest.NewRecorder()
	reqIdx := httptest.NewRequest(http.MethodGet, "/admin", nil)
	reqIdx.Header.Set("X-Bench-Auth", "1")
	authedHandler.ServeHTTP(recIdx, reqIdx)
	if recIdx.Code != http.StatusOK || !strings.Contains(recIdx.Body.String(), "Admin Dashboard") {
		t.Fatalf("T05 auth /admin failed: status=%d", recIdx.Code)
	}

	// 5. Public /login hydration + leak verification.
	env := testkit.New(t, testkit.WithApp(a))
	dom := env.HydrateSSR("/login")
	if got := dom.ByTestID("login-heading").Text(); got != "Sign In" {
		t.Fatalf("T05 login heading got %q, want Sign In", got)
	}
	assertStrictCSPSafeFragment(t, "T05 login DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T06-rpc-action-suspense
// ============================================================================

type profileDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type renameReq struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func TestBench_T06_RPCActionSuspense(t *testing.T) {
	reg := rpc.NewRegistry()
	loadProfile := rpc.Query[string, profileDTO](reg, "bench.profile.get")
	renameProfile := rpc.Action[renameReq, profileDTO](reg, "bench.profile.rename")

	rpc.Handle(reg, loadProfile, func(_ context.Context, id string) (profileDTO, error) {
		return profileDTO{ID: id, Name: "Ada"}, nil
	})
	rpc.Handle(reg, renameProfile, func(_ context.Context, in renameReq) (profileDTO, error) {
		if strings.TrimSpace(in.Name) == "" {
			return profileDTO{}, rpc.Error(http.StatusBadRequest, "EMPTY_NAME", "name required")
		}
		return profileDTO{ID: in.ID, Name: in.Name}, nil
	})

	renderProfileView := func(ctx context.Context, userID *rx.Signal[string]) h.Node {
		res := loadProfile.Resource(ctx, userID.Get, rx.WithKey[profileDTO]("bench:profile"))
		act := renameProfile.Bind(ctx)
		nextName := rx.New("")

		return h.ErrorBoundary(
			func(err error, reset func()) h.Node {
				return h.Div(
					h.TestID("eb-fallback"),
					h.P(h.TestID("eb-msg"), h.T("Failed: "+err.Error())),
					h.Button(h.TestID("eb-reset"), h.Type("button"), h.Click(func() {
						userID.Set("u1")
						reset()
					}), h.T("Retry")),
				)
			},
			func(ebCtx context.Context) h.Node {
				return h.Section(
					h.Suspense(
						h.Span(h.TestID("loading"), h.T("Loading profile...")),
						func(_ context.Context) h.Node {
							return h.Await(res, func(_ context.Context, p rx.Read[profileDTO]) h.Node {
								return h.H2(h.TestID("profile-name"), h.Text(func(tr *rx.Track) string {
									return p.Get(tr).Name
								}))
							})
						},
					),
					h.Form(
						h.TestID("rename-form"),
						h.Submit(func() {
							act.Submit(renameReq{ID: userID.Peek(), Name: nextName.Peek()})
						}),
						h.Input(h.TestID("rename-input"), h.Type("text"), h.BindValue(nextName)),
						h.Button(h.Type("submit"), h.T("Rename")),
					),
					h.P(h.TestID("saved-name"), h.Text(func(tr *rx.Track) string {
						if d, ok := act.Data(tr); ok {
							return d.Name
						}
						return ""
					})),
				)
			},
		)
	}

	// 1. SSR + HTTP Action endpoint verification via httptest.
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return renderProfileView(ctx, rx.New("u1"))
	}, app.WithRPC(reg))

	envSSR := testkit.New(t, testkit.WithApp(a))
	ssr := envSSR.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T06 SSR status got %d, want 200", ssr.Status)
	}
	if !strings.Contains(ssr.HTML, "Ada") {
		t.Fatalf("T06 SSR missing resolved Query result 'Ada'")
	}
	if strings.Contains(ssr.HTML, "Loading profile...") {
		t.Fatalf("T06 SSR rendered Suspense fallback instead of resolved query result")
	}
	if len(ssr.BootJSON) == 0 || !json.Valid(ssr.BootJSON) {
		t.Fatalf("T06 SSR BootJSON invalid or empty: %s", string(ssr.BootJSON))
	}
	assertStrictCSPSafeDocument(t, "T06 SSR doc", ssr.HTML)

	rpcRec := httptest.NewRecorder()
	rpcReq := httptest.NewRequest(http.MethodPost, "/_fw/rpc/bench.profile.rename", strings.NewReader(`{"id":"u1","name":"Grace"}`))
	rpcReq.Header.Set("Content-Type", "application/json")
	rpcReq.Header.Set("Sec-Fetch-Site", "same-origin")
	a.Handler().ServeHTTP(rpcRec, rpcReq)
	if rpcRec.Code != http.StatusOK || !strings.Contains(rpcRec.Body.String(), "Grace") {
		t.Fatalf("T06 HTTP RPC Action failed: status=%d body=%s", rpcRec.Code, rpcRec.Body.String())
	}
	envSSR.AssertNoLeaks()

	// 2. Client Suspense -> Await -> ActionDef.Bind -> ErrorBoundary recovery.
	envClient := testkit.New(t)
	defQuery := testkit.DeferredQuery(envClient, loadProfile)
	defAction := testkit.DeferredAction(envClient, renameProfile)

	// Mount inside a fresh TestDOM sharing envClient's mocked RPC transport.
	userID := rx.New("u1")
	clientDOM := testkit.Mount(t, func(ctx context.Context) h.Node {
		// Bridge envClient's mock transport into testkit.Mount's owner ctx.
		ctx = rpc.WithTransport(ctx, func(c context.Context, procName string, kind rpc.ProcedureKind, codec rpc.Codec, in any, outPtr any) error {
			switch procName {
			case loadProfile.Name():
				out, err := loadProfile.Call(envClient.Ctx(), in.(string))
				if err != nil {
					return err
				}
				*(outPtr.(*profileDTO)) = out
				return nil
			case renameProfile.Name():
				out, err := renameProfile.Call(envClient.Ctx(), in.(renameReq))
				if err != nil {
					return err
				}
				*(outPtr.(*profileDTO)) = out
				return nil
			default:
				return errors.New("unexpected rpc: " + procName)
			}
		})
		return renderProfileView(ctx, userID)
	})

	if !clientDOM.ByTestID("loading").Exists() {
		t.Fatal("T06 expected Suspense fallback while query is pending")
	}
	defQuery.Resolve(profileDTO{ID: "u1", Name: "Ada"})
	waitUntil(t, envClient, "profile-name == Ada", func() bool {
		clientDOM.Flush()
		return clientDOM.ByTestID("profile-name").Text() == "Ada"
	})

	// Submit ActionDef.Bind mutation.
	clientDOM.ByTestID("rename-input").Input("Grace")
	clientDOM.ByTestID("rename-form").Submit()
	defAction.Resolve(profileDTO{ID: "u1", Name: "Grace"})
	waitUntil(t, envClient, "saved-name == Grace", func() bool {
		clientDOM.Flush()
		return clientDOM.ByTestID("saved-name").Text() == "Grace"
	})

	// Trigger query error -> ErrorBoundary catches it and renders fallback.
	userID.Set("u-bad")
	clientDOM.Flush()
	defQuery.Reject(errors.New("backend unavailable"))
	waitUntil(t, envClient, "eb-fallback visible", func() bool {
		clientDOM.Flush()
		return clientDOM.ByTestID("eb-fallback").Exists()
	})
	if got := clientDOM.ByTestID("eb-msg").Text(); !strings.Contains(got, "backend unavailable") {
		t.Fatalf("T06 ErrorBoundary message got %q, want substring %q", got, "backend unavailable")
	}

	// Reset ErrorBoundary and resolve cleanly.
	defQuery.Resolve(profileDTO{ID: "u1", Name: "Ada Restored"})
	clientDOM.ByTestID("eb-reset").Click()
	waitUntil(t, envClient, "recovered profile-name", func() bool {
		clientDOM.Flush()
		return clientDOM.ByTestID("profile-name").Text() == "Ada Restored"
	})

	assertStrictCSPSafeFragment(t, "T06 client DOM", clientDOM.HTML())
	envClient.AssertNoLeaks()
}

// ============================================================================
// T07-a11y-dialog-tabs
// ============================================================================

func refA11yDialogTabs(ctx context.Context) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{
		CloseOnBackdrop: true,
		AnnounceTitle:   "Settings dialog opened",
	})
	tabs := a11y.NewTabs(ctx, a11y.TabsOptions{
		Items: []a11y.TabItem{
			{ID: "tab-general", Label: "General"},
			{ID: "tab-security", Label: "Security"},
			{ID: "tab-advanced", Label: "Advanced"},
		},
	})

	tabButtons := make([]h.Item, 0, 3)
	for i, label := range []string{"General", "Security", "Advanced"} {
		btnItems := append([]h.Item{tabs.Tab(i)}, h.TestID("tab-btn-"+strconv.Itoa(i)), h.T(label))
		tabButtons = append(tabButtons, h.Button(btnItems...))
	}
	tabListItems := append([]h.Item{tabs.List()}, tabButtons...)

	panelText := []string{"General settings panel", "Security settings panel", "Advanced settings panel"}
	panels := make([]h.Item, 0, 3)
	for i, txt := range panelText {
		pItems := append([]h.Item{tabs.Panel(i)}, h.TestID("tab-panel-"+strconv.Itoa(i)), h.P(h.T(txt)))
		panels = append(panels, h.Div(pItems...))
	}

	triggerItems := append([]h.Item{dlg.Trigger()}, h.TestID("open-dialog"), h.Type("button"), h.T("Open Settings"))

	return h.Main(
		h.Button(triggerItems...),
		h.If(dlg.IsOpen, func(_ context.Context) h.Node {
			titleItems := append([]h.Item{dlg.Title()}, h.T("Settings"))
			descItems := append([]h.Item{dlg.Desc()}, h.T("Adjust workspace preferences"))
			dlgItems := append([]h.Item{dlg.Dialog()},
				h.TestID("settings-dialog"),
				h.H2(titleItems...),
				h.P(descItems...),
				h.Button(h.TestID("close-dialog"), h.Type("button"), h.Click(dlg.Close), h.T("Close")),
			)
			return h.Div(dlgItems...)
		}),
		h.Div(tabListItems...),
		h.Fragment(panels...),
	)
}

func TestBench_T07_A11yDialogTabs(t *testing.T) {
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refA11yDialogTabs(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	if ssr.Status != http.StatusOK {
		t.Fatalf("T07 SSR status got %d, want 200", ssr.Status)
	}
	assertStrictCSPSafeDocument(t, "T07 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")

	// 1. Dialog lifecycle: closed -> open (aria-modal) -> Escape close.
	trigger := dom.ByTestID("open-dialog")
	if exp, _ := trigger.Attr("aria-expanded"); exp != "false" {
		t.Fatalf("T07 initial aria-expanded got %q, want false", exp)
	}
	if dom.ByTestID("settings-dialog").Exists() {
		t.Fatal("T07 dialog should not be rendered while closed")
	}

	trigger.Click()
	dlgEl := dom.ByTestID("settings-dialog")
	if !dlgEl.Exists() {
		t.Fatal("T07 dialog should mount after trigger click")
	}
	if role, _ := dlgEl.Attr("role"); role != "dialog" {
		t.Fatalf("T07 dialog role got %q, want dialog", role)
	}
	if modal, _ := dlgEl.Attr("aria-modal"); modal != "true" {
		t.Fatalf("T07 dialog aria-modal got %q, want true", modal)
	}
	if exp, _ := trigger.Attr("aria-expanded"); exp != "true" {
		t.Fatalf("T07 open aria-expanded got %q, want true", exp)
	}

	dlgEl.KeyDown("Escape")
	if dom.ByTestID("settings-dialog").Exists() {
		t.Fatal("T07 dialog should close on Escape key")
	}
	if exp, _ := trigger.Attr("aria-expanded"); exp != "false" {
		t.Fatalf("T07 closed aria-expanded got %q, want false", exp)
	}

	// 2. Tabs keyboard navigation: initial 0 -> ArrowRight (1) -> End (2) -> Home (0).
	assertTabActive := func(want int) {
		t.Helper()
		for i := 0; i < 3; i++ {
			btn := dom.ByTestID("tab-btn-" + strconv.Itoa(i))
			panel := dom.ByTestID("tab-panel-" + strconv.Itoa(i))
			sel, _ := btn.Attr("aria-selected")
			ti, _ := btn.Attr("tabindex")
			_, hidden := panel.Attr("hidden")
			if i == want {
				if sel != "true" || ti != "0" || hidden {
					t.Fatalf("T07 tab %d expected active (aria-selected=%q tabindex=%q hidden=%v)", i, sel, ti, hidden)
				}
			} else {
				if sel != "false" || ti != "-1" || !hidden {
					t.Fatalf("T07 tab %d expected inactive (aria-selected=%q tabindex=%q hidden=%v)", i, sel, ti, hidden)
				}
			}
		}
	}

	assertTabActive(0)
	dom.ByTestID("tab-btn-0").KeyDown("ArrowRight")
	assertTabActive(1)
	dom.ByTestID("tab-btn-1").KeyDown("End")
	assertTabActive(2)
	dom.ByTestID("tab-btn-2").KeyDown("Home")
	assertTabActive(0)

	assertStrictCSPSafeFragment(t, "T07 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T08-virtual-10k-list
// ============================================================================

type virtRow struct {
	ID    int
	Label string
}

func refVirtual10kList(ctx context.Context) h.Node {
	rows := make([]virtRow, 10000)
	for i := range rows {
		rows[i] = virtRow{ID: i, Label: "Row #" + strconv.Itoa(i)}
	}
	list := rx.NewKeyedList(rows, func(r virtRow) int { return r.ID })

	return virtual.List(ctx, list, virtual.Options{
		ItemHeight:     40,
		ViewportHeight: 400,
		Overscan:       4,
	}, func(_ context.Context, item rx.Read[virtRow], idx rx.Read[int]) h.Node {
		return h.Div(
			h.TestID("virt-row"),
			h.TextInt(idx.Get),
			h.T(": "),
			h.Text(func(t *rx.Track) string { return item.Get(t).Label }),
		)
	})
}

func TestBench_T08_Virtual10kList(t *testing.T) {
	// 1. Deterministic ComputeRange verification.
	rTop := virtual.ComputeRange(0, 400, 40, 10000, 4)
	if rTop.Start != 0 || rTop.End != 14 || rTop.OffsetTop != 0 || rTop.TotalHeight != 400000 {
		t.Fatalf("T08 ComputeRange(top) got %+v, want {Start:0 End:14 OffsetTop:0 TotalHeight:400000}", rTop)
	}
	rMid := virtual.ComputeRange(4000, 400, 40, 10000, 4)
	if rMid.Start != 96 || rMid.End != 114 || rMid.OffsetTop != 3840 || rMid.TotalHeight != 400000 {
		t.Fatalf("T08 ComputeRange(mid) got %+v, want {Start:96 End:114 OffsetTop:3840 TotalHeight:400000}", rMid)
	}

	// 2. SSR fragment renders bounded slice with Strict-CSP css.BindPx.
	ssrCtx, ssrOwner := rx.NewRootContext(context.Background())
	sink := css.NewSink()
	fragHTML := app.RenderNodeSSR(ssrCtx, refVirtual10kList(ssrCtx), sink, nil, nil)
	ssrOwner.Dispose()

	assertStrictCSPSafeFragment(t, "T08 SSR fragment", fragHTML)
	ssrRowCount := strings.Count(fragHTML, `data-testid="virt-row"`)
	if ssrRowCount != 14 {
		t.Fatalf("T08 SSR rendered %d rows, want bounded 14 (not 10,000)", ssrRowCount)
	}
	if !strings.Contains(sink.Render(), "--fw-virt-total") {
		t.Fatal("T08 expected Strict-CSP --fw-virt-total CSS custom property in sink")
	}

	// 3. Full App SSR + Hydration + Leak Check.
	a := singleRouteApp(func(ctx context.Context, _ *router.Context) h.Node {
		return refVirtual10kList(ctx)
	})
	env := testkit.New(t, testkit.WithApp(a))
	dom := env.HydrateSSR("/")
	renderedRows := dom.QueryAll(`[data-testid="virt-row"]`)
	if len(renderedRows) != 14 {
		t.Fatalf("T08 hydrated DOM rendered %d rows, want 14", len(renderedRows))
	}
	if renderedRows[0].Text() != "0: Row #0" || renderedRows[13].Text() != "13: Row #13" {
		t.Fatalf("T08 unexpected boundary row text: first=%q last=%q", renderedRows[0].Text(), renderedRows[13].Text())
	}

	assertStrictCSPSafeFragment(t, "T08 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T09-strict-csp-xss-safety
// ============================================================================

var t09BarStyle = css.Style(
	css.Width(css.Var("--bar-w")),
	css.Height(css.Px(12)),
	css.Bg("#10b981"),
)

func refStrictCSPXSSSafety(widthPx *rx.Signal[float64]) h.Node {
	untrustedURL := "javascript:alert(1)"
	untrustedHTML := `<p>Hello <strong>world</strong></p><img src="x" onerror="alert(1)"><script>alert(2)</script>`
	untrustedText := `<img src=x onerror=alert(3)><script>evil()</script>`

	return h.Article(
		h.A(h.TestID("user-link"), h.Href(untrustedURL), h.T("Profile")),
		h.Div(h.TestID("rich-bio"), h.RawHTML(sanitize.HTML(untrustedHTML, sanitize.DefaultPolicy()))),
		h.P(h.TestID("plain-bio"), h.T(untrustedText)),
		h.Div(h.TestID("progress-bar"), t09BarStyle, css.BindPx("--bar-w", widthPx.Get)),
		h.Button(h.TestID("grow-btn"), h.Type("button"), h.Click(func() { widthPx.Set(240) }), h.T("Grow")),
	)
}

func TestBench_T09_StrictCSPXSSSafety(t *testing.T) {
	// 1. Direct SSR fragment check.
	widthSig := rx.New(120.0)
	ssrCtx, ssrOwner := rx.NewRootContext(context.Background())
	sink := css.NewSink()
	fragHTML := app.RenderNodeSSR(ssrCtx, refStrictCSPXSSSafety(widthSig), sink, nil, nil)
	ssrOwner.Dispose()

	assertStrictCSPSafeFragment(t, "T09 SSR fragment", fragHTML)
	if !strings.Contains(fragHTML, `href="about:blank"`) {
		t.Fatalf("T09 expected javascript: URL neutralized to about:blank, got:\n%s", fragHTML)
	}
	if !strings.Contains(fragHTML, "<p>Hello <strong>world</strong></p>") {
		t.Fatalf("T09 expected safe sanitized HTML preserved, got:\n%s", fragHTML)
	}
	if strings.Contains(fragHTML, "alert(2)") {
		t.Fatalf("T09 script body leaked into sanitized HTML:\n%s", fragHTML)
	}
	if !strings.Contains(fragHTML, "&lt;img src=x onerror=alert(3)&gt;") {
		t.Fatalf("T09 expected h.T to HTML-escape untrusted text, got:\n%s", fragHTML)
	}
	if !strings.Contains(sink.Render(), "--bar-w:120px") && !strings.Contains(sink.Render(), "--bar-w: 120px") {
		t.Fatalf("T09 expected --bar-w custom property in CSS sink, got:\n%s", sink.Render())
	}

	// 2. Full SSR + hydration + reactive BindPx update + zero leaks.
	a := singleRouteApp(func(_ context.Context, _ *router.Context) h.Node {
		return refStrictCSPXSSSafety(rx.New(120.0))
	})
	env := testkit.New(t, testkit.WithApp(a))
	ssr := env.RenderSSR("/")
	assertStrictCSPSafeDocument(t, "T09 SSR doc", ssr.HTML)

	dom := env.HydrateSSR("/")
	if href, _ := dom.ByTestID("user-link").Attr("href"); href != "about:blank" {
		t.Fatalf("T09 hydrated href got %q, want about:blank", href)
	}
	if barW, ok := dom.ByTestID("progress-bar").CSSVar("--bar-w"); !ok || barW != "120px" {
		t.Fatalf("T09 initial --bar-w got (%q, %v), want (%q, true)", barW, ok, "120px")
	}
	dom.ByTestID("grow-btn").Click()
	if barW, ok := dom.ByTestID("progress-bar").CSSVar("--bar-w"); !ok || barW != "240px" {
		t.Fatalf("T09 updated --bar-w after grow-btn click got (%q, %v), want (%q, true)", barW, ok, "240px")
	}
	assertStrictCSPSafeFragment(t, "T09 hydrated DOM", dom.HTML())
	env.AssertNoLeaks()
}

// ============================================================================
// T10-parallel-worker-map
// ============================================================================

func refWorkerStatusView(pool *parallel.Pool, checksumTotal rx.Read[int]) h.Node {
	statusText := "Fallback (" + pool.FallbackReason() + ")"
	if pool.IsUsingWebWorkers() {
		statusText = "Web Workers: " + strconv.Itoa(pool.WorkerCount())
	}
	return h.Section(
		h.Span(h.TestID("pool-status"), h.T(statusText)),
		h.Span(h.TestID("checksum-total"), h.TextInt(checksumTotal.Get)),
	)
}

func TestBench_T10_ParallelWorkerMap(t *testing.T) {
	reg := parallel.NewRegistry()
	checksumTask := parallel.Define[parallel.Bytes, int](reg, "bench.checksum", func(ctx context.Context, buf parallel.Bytes) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		sum := 0
		for i, b := range buf {
			sum += int(b) * (i + 1)
		}
		return sum, nil
	})

	pool := parallel.NewPool(reg, parallel.WithMaxWorkers(4))
	env := testkit.New(t)
	ctx := pool.BindRuntime(env.Ctx())

	const n = 16
	inputs := make([]parallel.Bytes, n)
	expected := make([]int, n)
	for i := 0; i < n; i++ {
		// Variable lengths so workers finish at different times, stressing order preservation.
		sz := 16 + ((n - i) * 7)
		buf := make(parallel.Bytes, sz)
		sum := 0
		for j := range buf {
			val := byte((i*13 + j*7 + 1) & 0xff)
			if val == 0 {
				val = 1
			}
			buf[j] = val
			sum += int(val) * (j + 1)
		}
		inputs[i] = buf
		expected[i] = sum
	}

	got, err := parallel.Map(ctx, inputs, checksumTask, parallel.WithConcurrency(4))
	if err != nil {
		t.Fatalf("T10 parallel.Map failed: %v", err)
	}
	if len(got) != n {
		t.Fatalf("T10 results len got %d, want %d", len(got), n)
	}

	total := 0
	for i := 0; i < n; i++ {
		if got[i] != expected[i] {
			t.Fatalf("T10 order/value mismatch at index %d: got %d, want %d", i, got[i], expected[i])
		}
		total += got[i]
		// Verify parallel.Bytes ownership transfer cleared every sender buffer.
		for j, b := range inputs[i] {
			if b != 0 {
				t.Fatalf("T10 sender buffer [%d][%d] was not cleared on transfer (got %d)", i, j, b)
			}
		}
	}

	// Render status view and verify Strict-CSP HTML.
	totalSig := rx.New(total)
	fragHTML := app.RenderNodeSSR(ctx, refWorkerStatusView(pool, totalSig), nil, nil, nil)
	assertStrictCSPSafeFragment(t, "T10 status SSR", fragHTML)
	if !strings.Contains(fragHTML, strconv.Itoa(total)) {
		t.Fatalf("T10 rendered status missing total %d: %s", total, fragHTML)
	}

	if err := pool.Close(); err != nil {
		t.Fatalf("T10 pool.Close failed: %v", err)
	}
	env.AssertNoLeaks()
}

// ============================================================================
// Schema & 1:1 Parity Verification
// ============================================================================

type tasksSpec struct {
	SchemaVersion string `json:"schemaVersion"`
	Suite         string `json:"suite"`
	Title         string `json:"title"`
	Tasks         []struct {
		ID                 string `json:"id"`
		Title              string `json:"title"`
		Difficulty         string `json:"difficulty"`
		Category           string `json:"category"`
		GraderTest         string `json:"graderTest"`
		Prompt             string `json:"prompt"`
		AcceptanceCriteria struct {
			Compile  []string `json:"compile"`
			Behavior []string `json:"behavior"`
			Security []string `json:"security"`
			LeakFree []string `json:"leakFree"`
		} `json:"acceptanceCriteria"`
		RubricWeights struct {
			Compile  int `json:"compile"`
			Behavior int `json:"behavior"`
			Security int `json:"security"`
			LeakFree int `json:"leakFree"`
		} `json:"rubricWeights"`
	} `json:"tasks"`
}

type resultsSpec struct {
	SchemaVersion         string `json:"schemaVersion"`
	Suite                 string `json:"suite"`
	ReferenceVerification struct {
		Summary struct {
			Passed int `json:"passed"`
			Total  int `json:"total"`
		} `json:"summary"`
		Tasks []struct {
			ID         string `json:"id"`
			GraderTest string `json:"graderTest"`
			Status     string `json:"status"`
		} `json:"tasks"`
	} `json:"referenceVerification"`
	CrossFrameworkSubmissions []struct {
		Framework string `json:"framework"`
		Status    string `json:"status"`
	} `json:"crossFrameworkSubmissions"`
}

func TestTasksJSONSchemaAndParity(t *testing.T) {
	raw, err := os.ReadFile("tasks.json")
	if err != nil {
		t.Fatalf("failed reading tasks.json: %v", err)
	}
	var spec tasksSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("tasks.json is not valid JSON: %v", err)
	}
	if spec.SchemaVersion == "" || spec.Suite == "" || len(spec.Tasks) != 10 {
		t.Fatalf("tasks.json schema mismatch: version=%q suite=%q tasks=%d (want 10)", spec.SchemaVersion, spec.Suite, len(spec.Tasks))
	}

	wantOrder := []string{
		"T01-counter-derived",
		"T02-todo-keyed-crud",
		"T03-validated-form",
		"T04-i18n-rtl-switcher",
		"T05-guarded-nested-router",
		"T06-rpc-action-suspense",
		"T07-a11y-dialog-tabs",
		"T08-virtual-10k-list",
		"T09-strict-csp-xss-safety",
		"T10-parallel-worker-map",
	}

	specTests := make(map[string]string, len(spec.Tasks))
	for i, tk := range spec.Tasks {
		if tk.ID != wantOrder[i] {
			t.Fatalf("task[%d].id got %q, want %q", i, tk.ID, wantOrder[i])
		}
		if tk.Title == "" || tk.Difficulty == "" || tk.Prompt == "" || tk.GraderTest == "" {
			t.Fatalf("task %s missing required metadata", tk.ID)
		}
		if len(tk.AcceptanceCriteria.Compile) == 0 ||
			len(tk.AcceptanceCriteria.Behavior) == 0 ||
			len(tk.AcceptanceCriteria.Security) == 0 ||
			len(tk.AcceptanceCriteria.LeakFree) == 0 {
			t.Fatalf("task %s must define non-empty compile, behavior, security, and leakFree acceptanceCriteria", tk.ID)
		}
		sum := tk.RubricWeights.Compile + tk.RubricWeights.Behavior + tk.RubricWeights.Security + tk.RubricWeights.LeakFree
		if sum != 100 {
			t.Fatalf("task %s rubricWeights sum to %d, want 100", tk.ID, sum)
		}
		specTests[tk.GraderTest] = tk.ID
	}

	// Parse grader_test.go AST to verify 1:1 TestBench_* parity and Wasm-clean imports.
	fset := token.NewFileSet()
	fileAST, err := parser.ParseFile(fset, "grader_test.go", nil, 0)
	if err != nil {
		t.Fatalf("failed parsing grader_test.go: %v", err)
	}

	forbiddenCoreImports := map[string]bool{
		"fmt":     true,
		"reflect": true,
		"regexp":  true,
	}
	for _, imp := range fileAST.Imports {
		pathVal := strings.Trim(imp.Path.Value, `"`)
		if forbiddenCoreImports[pathVal] {
			t.Fatalf("grader_test.go imports forbidden Wasm-core package %q; keep reference solutions Wasm-clean", pathVal)
		}
	}

	foundBenchTests := make(map[string]bool)
	for _, decl := range fileAST.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		if strings.HasPrefix(fn.Name.Name, "TestBench_") {
			foundBenchTests[fn.Name.Name] = true
		}
	}

	if len(foundBenchTests) != len(specTests) {
		t.Fatalf("grader test parity mismatch: found %d TestBench_* funcs, tasks.json specifies %d", len(foundBenchTests), len(specTests))
	}
	for testName, taskID := range specTests {
		if !foundBenchTests[testName] {
			t.Fatalf("tasks.json task %s references missing grader test %s", taskID, testName)
		}
	}
	for testName := range foundBenchTests {
		if _, ok := specTests[testName]; !ok {
			t.Fatalf("grader_test.go defines %s which is missing from tasks.json", testName)
		}
	}

	// Verify results-v1.json is valid JSON and stays in 1:1 parity with tasks.json.
	resRaw, err := os.ReadFile("results-v1.json")
	if err != nil {
		t.Fatalf("failed reading results-v1.json: %v", err)
	}
	var res resultsSpec
	if err := json.Unmarshal(resRaw, &res); err != nil {
		t.Fatalf("results-v1.json is not valid JSON: %v", err)
	}
	if res.ReferenceVerification.Summary.Total != 10 || res.ReferenceVerification.Summary.Passed != 10 {
		t.Fatalf("results-v1.json referenceVerification summary got %d/%d, want 10/10",
			res.ReferenceVerification.Summary.Passed, res.ReferenceVerification.Summary.Total)
	}
	if len(res.ReferenceVerification.Tasks) != 10 {
		t.Fatalf("results-v1.json referenceVerification.tasks len got %d, want 10", len(res.ReferenceVerification.Tasks))
	}
	for i, rt := range res.ReferenceVerification.Tasks {
		if rt.ID != spec.Tasks[i].ID || rt.GraderTest != spec.Tasks[i].GraderTest {
			t.Fatalf("results-v1.json task[%d] mismatch: got (%q, %q), want (%q, %q)",
				i, rt.ID, rt.GraderTest, spec.Tasks[i].ID, spec.Tasks[i].GraderTest)
		}
		if rt.Status != "pass" && rt.Status != "passed" {
			t.Fatalf("results-v1.json task[%d] (%s) status got %q, want \"pass\" or \"passed\"", i, rt.ID, rt.Status)
		}
	}
	for _, sub := range res.CrossFrameworkSubmissions {
		if sub.Framework != "gowebframewerks" && sub.Status != "open_submission" {
			t.Fatalf("competitor slot %q has status %q (must remain open_submission until real logged run)", sub.Framework, sub.Status)
		}
	}
}

func TestCheckTagSafetyHardening(t *testing.T) {
	unsafeTags := []string{
		`<img/onerror=alert(1)>`,
		`<div/style="color:red">`,
		`<div style = "color:red">`,
		`<button onpointerdown = "alert(1)">`,
		`<svg onload=alert(1)>`,
		`<iframe srcdoc="<script>alert(1)</script>">`,
		`<a href="x"onfocus=alert(1)>`,
	}
	for _, tag := range unsafeTags {
		if m := findForbiddenTagAttr(strings.ToLower(tag)); m == "" {
			t.Errorf("findForbiddenTagAttr failed to catch unsafe tag %s", tag)
		}
	}
	safeTags := []string{
		`<div class="btn" data-on="1" data-style="ok">`,
		`<form action="/submit" method="post">`,
		`<button type="button" aria-label="Grow">`,
	}
	for _, tag := range safeTags {
		if m := findForbiddenTagAttr(strings.ToLower(tag)); m != "" {
			t.Errorf("findForbiddenTagAttr falsely flagged safe tag %s with %q", tag, m)
		}
	}
}
