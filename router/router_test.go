package router_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type statusErr struct {
	code int
	msg  string
}

func (e statusErr) Error() string   { return e.msg }
func (e statusErr) HTTPStatus() int { return e.code }

type testCodec struct{}

func (testCodec) Marshal(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, errors.New("not string")
	}
	return []byte(s), nil
}

func (testCodec) Unmarshal(data []byte, dst any) error {
	p, ok := dst.(*string)
	if !ok {
		return errors.New("not *string")
	}
	*p = string(data)
	return nil
}

type testComp struct {
	label string
}

func (c *testComp) View(_ context.Context) h.Node {
	return h.Div(h.T(c.label))
}

func assertRouterPanicCode(t *testing.T, fn func(), want errcode.Code) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic with code %s, got nil", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T", r)
		}
		got, ok := errcode.CodeOf(err)
		if !ok || got != want {
			t.Fatalf("got panic code %q, want %q (err=%v)", got, want, err)
		}
	}()
	fn()
}

func textOf(n h.Node) string {
	switch v := n.(type) {
	case view.TextNode:
		return v.Content
	case *view.ElementNode:
		var b strings.Builder
		b.WriteByte('<')
		b.WriteString(v.Tag)
		b.WriteByte('>')
		for _, it := range v.Items {
			if child, ok := it.(h.Node); ok {
				b.WriteString(textOf(child))
			}
		}
		b.WriteString("</")
		b.WriteString(v.Tag)
		b.WriteByte('>')
		return b.String()
	case *view.FragmentNode:
		var b strings.Builder
		for _, it := range v.Items {
			if child, ok := it.(h.Node); ok {
				b.WriteString(textOf(child))
			}
		}
		return b.String()
	default:
		return ""
	}
}

func TestMuxOptionsAndPrecedence(t *testing.T) {
	m := router.New(router.WithHashMode(), router.WithViewTransition(), router.WithA11yFocus())
	if !m.HashMode() || !m.ViewTransition() || !m.A11yFocus() {
		t.Fatalf("got options (%v,%v,%v), want all true", m.HashMode(), m.ViewTransition(), m.A11yFocus())
	}

	page := func(name string) router.PageFunc {
		return func(_ context.Context, _ *router.Context) h.Node {
			return h.T(name)
		}
	}

	// Register least-specific first to verify Go 1.22+ ServeMux precedence is order-independent.
	m.Handle("/", page("catchall"))
	m.Handle("/users/{path...}", page("users-multi"))
	m.Handle("/users/{id}", page("users-single"))
	m.Handle("/users/me", page("users-me"))
	m.HandleIndex(page("home"))

	cases := []struct {
		url      string
		wantText string
		wantID   string
		wantPath string
	}{
		{"/", "home", "", ""},
		{"/users/me", "users-me", "", ""},
		{"/users/me/", "users-me", "", ""},
		{"/users/42", "users-single", "42", ""},
		{"/users/42/posts", "users-multi", "", "42/posts"},
		{"/users", "users-multi", "", ""},
		{"/unknown/page", "catchall", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			res, err := m.Resolve(context.Background(), tc.url)
			if err != nil {
				t.Fatalf("Resolve(%q) unexpected error: %v", tc.url, err)
			}
			node, err := res.Render(context.Background())
			if err != nil {
				t.Fatalf("Render(%q) unexpected error: %v", tc.url, err)
			}
			if got := textOf(node); got != tc.wantText {
				t.Fatalf("got %q, want %q", got, tc.wantText)
			}
			if tc.wantID != "" && res.Context.PeekPathValue("id") != tc.wantID {
				t.Fatalf("got id=%q, want %q", res.Context.PeekPathValue("id"), tc.wantID)
			}
			if tc.wantPath != "" && res.Context.PeekPathValue("path") != tc.wantPath {
				t.Fatalf("got path=%q, want %q", res.Context.PeekPathValue("path"), tc.wantPath)
			}
		})
	}
}

func TestMuxConflictsAndInvalidPatterns(t *testing.T) {
	noop := func(context.Context, *router.Context) h.Node { return h.None() }

	t.Run("cross-layout-conflict", func(t *testing.T) {
		m := router.New()
		m.Layout(func(_ context.Context, _ *router.Context, o h.Node) h.Node { return o }, func(r *router.Mux) {
			r.Handle("/{a}/bar", noop)
		})
		assertRouterPanicCode(t, func() {
			m.Layout(func(_ context.Context, _ *router.Context, o h.Node) h.Node { return o }, func(r *router.Mux) {
				r.Handle("/foo/{b}", noop)
			})
		}, errcode.RouterConflict)
	})

	invalid := []string{
		"GET /foo",
		"example.com/foo",
		"relative/path",
		"/a//b",
		"/pre{id}",
		"/{}",
		"/{a...}/b",
		"/{$}/a",
		"/{id}/posts/{id}",
		"/{a{b}}",
	}
	for _, pat := range invalid {
		t.Run("invalid_"+pat, func(t *testing.T) {
			m := router.New()
			assertRouterPanicCode(t, func() {
				m.Handle(pat, noop)
			}, errcode.RouterConflict)
		})
	}

	t.Run("duplicate-normalized-slash", func(t *testing.T) {
		m := router.New()
		m.Handle("/dashboard/", noop)
		assertRouterPanicCode(t, func() {
			m.Handle("/dashboard", noop)
		}, errcode.RouterConflict)
	})

	t.Run("multi-vs-single-conflict", func(t *testing.T) {
		m := router.New()
		m.Handle("/{a}/b", noop)
		assertRouterPanicCode(t, func() {
			m.Handle("/x/b/{c...}", noop)
		}, errcode.RouterConflict)
	})
}

func TestOrthogonalLayoutAndPrefix(t *testing.T) {
	m := router.New()
	rootLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Main(outlet)
	}
	adminLayout := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Section(outlet)
	}

	m.Layout(rootLayout, func(r *router.Mux) {
		r.Prefix("/admin", func(r *router.Mux) {
			r.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
				return h.T("admin-index")
			})
			r.Layout(adminLayout, func(r *router.Mux) {
				r.Handle("/users", router.Page(func(_ context.Context, _ *router.Context) router.Component {
					return &testComp{label: "users"}
				}))
			})
		})
	})

	res, err := m.Resolve(context.Background(), "/admin/users")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}
	want := "<main><section><div>users</div></section></main>"
	if got := textOf(node); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	resIdx, err := m.Resolve(context.Background(), "/admin/")
	if err != nil {
		t.Fatalf("Resolve admin index error: %v", err)
	}
	nodeIdx, _ := resIdx.Render(context.Background())
	if got := textOf(nodeIdx); got != "<main>admin-index</main>" {
		t.Fatalf("got %q, want %q", got, "<main>admin-index</main>")
	}
}

func TestGuardsRedirectsAndDeny(t *testing.T) {
	t.Run("safe-local-redirect", func(t *testing.T) {
		badTargets := []string{
			"//evil.com",
			`\evil.com`,
			`/\evil.com`,
			"https://evil.com/phish",
			"javascript:alert(1)",
			"/foo\nbar",
			"",
		}
		for _, target := range badTargets {
			res := router.SafeLocalRedirect(target, "/login", 302)
			if res.Target != "/login" || res.Status != 302 || res.Action != router.GuardRedirectLocal {
				t.Fatalf("target %q: got %+v, want Target=/login Status=302", target, res)
			}
		}
		if res := router.SafeLocalRedirect("//evil.com", "//also-evil.com", 0); res.Target != "/" || res.Status != 302 {
			t.Fatalf("unsafe fallback: got %+v, want Target=/ Status=302", res)
		}
		if res := router.SafeLocalRedirect("/dashboard?tab=1", "/", 303); res.Target != "/dashboard?tab=1" || res.Status != 303 {
			t.Fatalf("valid target: got %+v", res)
		}
	})

	t.Run("external-redirect", func(t *testing.T) {
		res := router.ExternalRedirect("https://auth.example.com/login", 307)
		if res.Action != router.GuardRedirectExternal || res.Target != "https://auth.example.com/login" || res.Status != 307 {
			t.Fatalf("got %+v", res)
		}
		unsafe := router.ExternalRedirect("javascript:alert(1)", 0)
		if unsafe.Target != "/" || unsafe.Status != 302 {
			t.Fatalf("unsafe external: got %+v", unsafe)
		}
	})

	t.Run("deny-status", func(t *testing.T) {
		d1 := router.Deny(errors.New("forbidden"))
		if d1.Status != 403 {
			t.Fatalf("got status %d, want 403", d1.Status)
		}
		d2 := router.Deny(statusErr{code: 401, msg: "unauth"})
		if d2.Status != 401 {
			t.Fatalf("got status %d, want 401", d2.Status)
		}
	})

	t.Run("redirect-depth-8-and-loop", func(t *testing.T) {
		m := router.New()
		m.Handle("/step/{n}", func(_ context.Context, rc *router.Context) h.Node {
			return h.T("arrived-" + rc.PeekPathValue("n"))
		}, router.WithGuard(func(_ context.Context, rc *router.Context) router.GuardResult {
			switch rc.PeekPathValue("n") {
			case "0":
				return router.SafeLocalRedirect("/step/1", "/", 302)
			case "1":
				return router.SafeLocalRedirect("/step/2", "/", 302)
			case "2":
				return router.SafeLocalRedirect("/step/3", "/", 302)
			case "3":
				return router.SafeLocalRedirect("/step/4", "/", 302)
			case "4":
				return router.SafeLocalRedirect("/step/5", "/", 302)
			case "5":
				return router.SafeLocalRedirect("/step/6", "/", 302)
			case "6":
				return router.SafeLocalRedirect("/step/7", "/", 302)
			case "7":
				return router.SafeLocalRedirect("/step/8", "/", 302)
			case "8":
				return router.Allow()
			default:
				return router.SafeLocalRedirect("/step/loop", "/", 302)
			}
		}))

		// 8 redirects -> succeeds at /step/8
		res, err := m.Resolve(context.Background(), "/step/0")
		if err != nil {
			t.Fatalf("8-hop redirect failed: %v", err)
		}
		node, _ := res.Render(context.Background())
		if got := textOf(node); got != "arrived-8" || !res.Redirected {
			t.Fatalf("got %q (redirected=%v), want arrived-8 (redirected=true)", got, res.Redirected)
		}

		// >8 redirects -> FW-ROUTER-REDIRECT-LOOP
		_, err = m.Resolve(context.Background(), "/step/loop")
		code, ok := errcode.CodeOf(err)
		if !ok || code != errcode.RouterRedirectLoop {
			t.Fatalf("got err=%v (code=%q), want %q", err, code, errcode.RouterRedirectLoop)
		}
	})

	t.Run("not-found-and-error-page", func(t *testing.T) {
		m := router.New()
		m.NotFound(func(_ context.Context, _ *router.Context) h.Node { return h.T("404-custom") })
		m.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
			return h.T("err:" + err.Error())
		})
		m.Handle("/secret", func(context.Context, *router.Context) h.Node { return h.T("ok") },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.Deny(statusErr{code: 401, msg: "no-auth"})
			}))

		nf, err := m.Resolve(context.Background(), "/missing")
		if err != nil || !nf.NotFound || nf.Status != 404 {
			t.Fatalf("got notFound=%+v err=%v", nf, err)
		}
		nfNode, _ := nf.Render(context.Background())
		if got := textOf(nfNode); got != "404-custom" {
			t.Fatalf("got %q, want 404-custom", got)
		}

		denied, err := m.Resolve(context.Background(), "/secret")
		if err != nil || !denied.Denied || denied.DenyStatus != 401 {
			t.Fatalf("got denied=%+v err=%v", denied, err)
		}
		dNode, dErr := denied.Render(context.Background())
		if dErr == nil || textOf(dNode) != "err:no-auth" {
			t.Fatalf("got %q err=%v", textOf(dNode), dErr)
		}
	})
}

func TestLoadedAndBootHydration(t *testing.T) {
	m := router.New()
	var loaderCalls int
	m.Handle("/items/{id}", router.LoadedPage(
		func(_ context.Context, rc *router.Context) (string, error) {
			loaderCalls++
			if rc.PeekPathValue("id") == "bad" {
				return "", errors.New("boom")
			}
			return "item-" + rc.PeekPathValue("id"), nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) router.Component {
			return &testComp{label: data.Peek()}
		},
	))
	m.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.T("load-err:" + err.Error())
	})

	// SSR render with codec records boot data.
	ssrRC := router.NewContext(m, router.Location{Path: "/items/42"})
	ssrRC.SetCodec(testCodec{})
	res, err := m.Resolve(router.WithContext(context.Background(), ssrRC), "/items/42")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render error: %v", err)
	}
	if got := textOf(node); got != "<div>item-42</div>" {
		t.Fatalf("got %q, want <div>item-42</div>", got)
	}
	boot := ssrRC.DrainBootData()
	if len(boot) == 0 {
		t.Fatal("expected recorded boot data")
	}

	// Client hydration consumes boot data with 0 loader refetch.
	prevCalls := loaderCalls
	csrRC := router.NewContext(m, router.Location{Path: "/items/42"})
	csrRC.SetCodec(testCodec{})
	csrRC.SetBootData(boot)
	res2, err := m.Resolve(router.WithContext(context.Background(), csrRC), "/items/42")
	if err != nil {
		t.Fatalf("Resolve hydrate error: %v", err)
	}
	node2, err := res2.Render(context.Background())
	if err != nil {
		t.Fatalf("Render hydrate error: %v", err)
	}
	if loaderCalls != prevCalls {
		t.Fatalf("got %d loader calls during hydration, want 0 new calls", loaderCalls-prevCalls)
	}
	if got := textOf(node2); got != "<div>item-42</div>" {
		t.Fatalf("got %q, want <div>item-42</div>", got)
	}

	// Loader error renders ErrorPage.
	resErr, _ := m.Resolve(context.Background(), "/items/bad")
	errNode, rErr := resErr.Render(context.Background())
	if rErr == nil || textOf(errNode) != "load-err:boom" {
		t.Fatalf("got %q err=%v", textOf(errNode), rErr)
	}
}

func TestNavigationKeepAliveRevalidateAndBeforeLeave(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New(router.WithViewTransition())
	var commits int
	var loadCount int

	m.Handle("/docs", router.Loaded(
		func(_ context.Context, rc *router.Context) (string, error) {
			loadCount++
			return "tab:" + rc.PeekQuery("tab"), nil
		},
		func(_ context.Context, _ *router.Context, data rx.Read[string]) h.Node {
			return h.Text(data.Get)
		},
	), router.RevalidateOnQuery("tab"))

	m.Handle("/users/{id}", func(_ context.Context, rc *router.Context) h.Node {
		return h.T("user-" + rc.PeekPathValue("id"))
	}, router.KeepAlive())

	m.Handle("/ext", func(context.Context, *router.Context) h.Node { return h.None() },
		router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
			return router.ExternalRedirect("https://example.com", 302)
		}))

	rc := m.Bind(ctx, "/docs?tab=a", func(_ *router.MatchResult, _ h.Node) {
		commits++
	})

	// Initial navigation commits once.
	rc.Navigate("/docs?tab=a")
	if commits != 1 || loadCount != 1 {
		t.Fatalf("got commits=%d loadCount=%d, want 1,1", commits, loadCount)
	}

	// Changing unrelated query param does NOT remount or revalidate.
	rc.SetQuery("sort", "asc")
	if commits != 1 || loadCount != 1 {
		t.Fatalf("unrelated query: got commits=%d loadCount=%d, want 1,1", commits, loadCount)
	}
	if got := rc.PeekQuery("sort"); got != "asc" {
		t.Fatalf("got sort=%q, want asc", got)
	}

	// Changing watched query param revalidates in place without remounting.
	rc.SetQuery("tab", "b", router.WithReplace(), router.WithScroll(false))
	if commits != 1 || loadCount != 2 {
		t.Fatalf("watched query: got commits=%d loadCount=%d, want 1,2", commits, loadCount)
	}

	// Navigate to KeepAlive route, then change param -> preserves mount (no extra commit).
	rc.Navigate("/users/1")
	if commits != 2 {
		t.Fatalf("got commits=%d, want 2", commits)
	}
	idSig := rx.At(rc.PathValue, "id")
	if idSig(rx.Untracked()) != "1" {
		t.Fatalf("got id=%q, want 1", idSig(rx.Untracked()))
	}
	rc.Navigate("/users/2")
	if commits != 2 {
		t.Fatalf("KeepAlive should not remount: got commits=%d, want 2", commits)
	}
	if idSig(rx.Untracked()) != "2" {
		t.Fatalf("got id=%q, want 2", idSig(rx.Untracked()))
	}

	// Back / Forward
	rc.Back()
	if rc.PeekPathValue("id") != "1" {
		t.Fatalf("after Back: got id=%q, want 1", rc.PeekPathValue("id"))
	}
	rc.Forward()
	if rc.PeekPathValue("id") != "2" {
		t.Fatalf("after Forward: got id=%q, want 2", rc.PeekPathValue("id"))
	}

	// OnBeforeLeave blocks navigation and auto-cleans on Owner disposal.
	childCtx, childOwner := rx.NewRootContext(ctx)
	block := true
	router.OnBeforeLeave(router.WithContext(childCtx, rc), func(to router.Location) bool {
		return !block
	})
	rc.Navigate("/docs?tab=c")
	if rc.Path(rx.Untracked()) != "/users/2" {
		t.Fatalf("OnBeforeLeave should have blocked navigation, got %q", rc.Path(rx.Untracked()))
	}
	childOwner.Dispose()
	rc.Navigate("/docs?tab=c")
	if rc.Path(rx.Untracked()) != "/docs" {
		t.Fatalf("disposed OnBeforeLeave should allow navigation, got %q", rc.Path(rx.Untracked()))
	}

	// Query / QueryAll / IsNavigating
	qSig := rx.At(rc.Query, "tab")
	qAll := rx.At(rc.QueryAll, "tag")
	rc.Navigate("/docs?tab=z&tag=go&tag=wasm")
	if qSig(rx.Untracked()) != "z" {
		t.Fatalf("got QuerySignal=%q, want z", qSig(rx.Untracked()))
	}
	if got := qAll(rx.Untracked()); len(got) != 2 || got[0] != "go" || got[1] != "wasm" {
		t.Fatalf("got QueryAll=%v, want [go wasm]", got)
	}
	if rc.IsNavigating(rx.Untracked()) {
		t.Fatal("expected Navigating=false after completion")
	}

	// ExternalRedirect guard
	rc.Navigate("/ext")
}

func TestLinkAndIsActive(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New()
	m.Handle("/docs/{rest...}", func(context.Context, *router.Context) h.Node { return h.None() })
	m.Handle("/about", func(context.Context, *router.Context) h.Node { return h.None() })

	rc := m.Bind(ctx, "/docs/intro", nil)
	rCtx := router.WithContext(ctx, rc)

	activeDocs := router.Active(rCtx, "/docs", false)
	activeExact := router.Active(rCtx, "/docs", true)
	if !activeDocs(rx.Untracked()) {
		t.Fatal("expected /docs to be active on /docs/intro with exact=false")
	}
	if activeExact(rx.Untracked()) {
		t.Fatal("expected /docs NOT to be active on /docs/intro with exact=true")
	}

	linkNode := router.Link("/about", h.T("About"))
	cond, ok := linkNode.(*view.CondNode)
	if !ok {
		t.Fatalf("expected *view.CondNode, got %T", linkNode)
	}
	rendered := cond.Then(rCtx)
	el, ok := rendered.(*view.ElementNode)
	if !ok || el.Tag != "a" {
		t.Fatalf("expected <a> element, got %#v", rendered)
	}

	var ariaEval func(view.TrackToken) string
	var clickFn func(view.EventData)
	for _, it := range el.Items {
		switch v := it.(type) {
		case view.DynamicAttr:
			if v.Name == "aria-current" {
				ariaEval = v.Eval
			}
		case view.EventHandler:
			if v.Event == "click" {
				clickFn = v.Fn
			}
		}
	}
	if ariaEval == nil || clickFn == nil {
		t.Fatalf("missing aria-current or click handler on Link")
	}
	if got := ariaEval(rx.Untracked()); got != "" {
		t.Fatalf("expected inactive aria-current='', got %q", got)
	}

	// Ctrl+click should NOT navigate.
	clickFn(view.EventData{CtrlKey: true, Button: 0})
	if rc.Path(rx.Untracked()) != "/docs/intro" {
		t.Fatalf("Ctrl+click should not navigate, got %q", rc.Path(rx.Untracked()))
	}

	// Normal left-click should preventDefault and navigate.
	prevented := false
	clickFn(view.EventData{
		Button:    0,
		PreventFn: func() { prevented = true },
	})
	if !prevented {
		t.Fatal("expected PreventDefault on Link click")
	}
	// On js/wasm Link dispatches Navigate asynchronously off the DOM event tick.
	deadline := time.Now().Add(200 * time.Millisecond)
	for rc.Path(rx.Untracked()) != "/about" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if rc.Path(rx.Untracked()) != "/about" {
		t.Fatalf("got path %q after Link click, want /about", rc.Path(rx.Untracked()))
	}
	if got := ariaEval(rx.Untracked()); got != "page" {
		t.Fatalf("expected active aria-current='page', got %q", got)
	}
}

func TestEdgeCasesAndURLHelpers(t *testing.T) {
	// Location, percent-encoded queries, and hash mode.
	m := router.New(router.WithHashMode())
	m.Handle("/search", func(_ context.Context, rc *router.Context) h.Node {
		return h.T(rc.PeekQuery("q"))
	})
	m.Handle("/other", func(context.Context, *router.Context) h.Node { return h.T("other") })

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	rc := m.Bind(ctx, "/search?q=hello+world%21%20%GG#sec", nil)
	loc := rc.Location(rx.Untracked())
	if loc.Path != "/search" || loc.Hash != "sec" {
		t.Fatalf("got location %+v", loc)
	}
	if got := rc.PeekQuery("q"); got != "hello world! %GG" {
		t.Fatalf("got decoded query %q, want %q", got, "hello world! %GG")
	}
	rc.SetQuery("q", "a b/c")
	if got := rc.PeekQuery("q"); got != "a b/c" {
		t.Fatalf("got round-tripped query %q, want %q", got, "a b/c")
	}

	// Back() blocked by OnBeforeLeave exercises revertTo.
	rc.Navigate("/other")
	bCtx, bOwner := rx.NewRootContext(ctx)
	router.OnBeforeLeave(router.WithContext(bCtx, rc), func(router.Location) bool { return false })
	rc.Back()
	if rc.Path(rx.Untracked()) != "/other" {
		t.Fatalf("blocked Back should stay on /other, got %q", rc.Path(rx.Untracked()))
	}
	bOwner.Dispose()
	rc.Back()
	rc.Back() // at index 0 -> no-op
	rc.Forward()
	rc.Forward() // at end -> no-op

	// Link with target="_blank", download, and external URLs should not attach click interceptor.
	rCtx := router.WithContext(ctx, rc)
	for _, node := range []h.Node{
		router.Link("https://example.com", h.T("Ext")),
		router.Link("//cdn.example.com/file", h.T("ProtoRel")),
		router.Link("/file.pdf", h.Attr("download", "file.pdf"), h.T("DL")),
		router.Link("/newtab", h.Attr("target", "_blank"), h.T("Tab")),
	} {
		cond := node.(*view.CondNode)
		el := cond.Then(rCtx).(*view.ElementNode)
		for _, it := range el.Items {
			if ev, ok := it.(view.EventHandler); ok && ev.Event == "click" {
				t.Fatalf("unexpected click interceptor on %#v", el)
			}
		}
	}

	// Nil Context / nil Mux / ownerless Context safety.
	var nilRC *router.Context
	if nilRC.Path(rx.Untracked()) != "/" || nilRC.PeekPathValue("id") != "" || nilRC.PeekQuery("q") != "" || nilRC.IsNavigating(rx.Untracked()) {
		t.Fatal("nil Context getters should return zero values")
	}
	if nilRC.Location(rx.Untracked()).Path != "/" {
		t.Fatal("nil Context.Location should return /")
	}
	nilRC.Navigate("/x")
	nilRC.SetQuery("k", "v")
	nilRC.Back()
	nilRC.Forward()

	if router.Active(context.Background(), "/", false)(rx.Untracked()) {
		t.Fatal("IsActive without Context should return false")
	}
	if !router.Active(rCtx, "/", false)(rx.Untracked()) {
		t.Fatal("IsActive('/', exact=false) should match any path")
	}

	// NotFound / Denied without custom pages.
	bare := router.New()
	nf, _ := bare.Resolve(router.WithContext(context.Background(), nil), "/nope")
	if n, err := nf.Render(nil); err != nil || n == nil {
		t.Fatalf("bare NotFound render failed: %v", err)
	}
	bare.Handle("/deny", func(context.Context, *router.Context) h.Node { return h.None() },
		router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
			return router.Deny(nil)
		}))
	dn, _ := bare.Resolve(context.Background(), "/deny")
	if _, err := dn.Render(context.Background()); err != nil {
		t.Fatalf("Deny(nil) unexpected err: %v", err)
	}
}

func TestNavigatePageContextNotCancelledAfterCommit(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	m := router.New()
	var pageCtx context.Context
	var layoutCtx context.Context
	var loaderCtx context.Context

	m.Layout(func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		layoutCtx = ctx
		return h.Div(outlet)
	}, func(r *router.Mux) {
		r.Handle("/a", router.Loaded(
			func(ctx context.Context, _ *router.Context) (string, error) {
				loaderCtx = ctx
				return "ok", nil
			},
			func(ctx context.Context, _ *router.Context, data rx.Read[string]) h.Node {
				pageCtx = ctx
				return h.T(data.Peek())
			},
		))
	})
	m.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
		return h.T("b")
	})

	rc := m.Bind(rootCtx, "/start", nil)
	rc.Navigate("/a")

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"loader", loaderCtx},
		{"page", pageCtx},
		{"layout", layoutCtx},
	} {
		if tc.ctx == nil {
			t.Fatalf("%s ctx was nil", tc.name)
		}
		if err := tc.ctx.Err(); err != nil {
			t.Fatalf("%s ctx cancelled immediately after commit: %v", tc.name, err)
		}
		select {
		case <-tc.ctx.Done():
			t.Fatalf("%s ctx Done channel closed immediately after commit", tc.name)
		default:
		}
	}

	// Navigating away to /b disposes /a's page/layout context.
	rc.Navigate("/b")
	if pageCtx.Err() == nil {
		t.Fatal("expected /a pageCtx to be cancelled after navigating to /b")
	}
	select {
	case <-pageCtx.Done():
	default:
		t.Fatal("expected /a pageCtx.Done() to be closed after navigating to /b")
	}
}

func TestNavigateDisposesPageAndLayoutOwnersOnRouteChange(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	m := router.New()
	sig := rx.New(1)
	var watchRuns, pageCleanups, layoutCleanups, leaveCalls int

	m.Layout(func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		rx.OnCleanup(ctx, func() {
			layoutCleanups++
		})
		return h.Main(outlet)
	}, func(r *router.Mux) {
		r.Handle("/a", func(ctx context.Context, _ *router.Context) h.Node {
			rx.WatchSync(ctx, func(tr *rx.Track) {
				_ = sig.Get(tr)
				watchRuns++
			})
			rx.OnCleanup(ctx, func() {
				pageCleanups++
			})
			router.OnBeforeLeave(ctx, func(_ router.Location) bool {
				leaveCalls++
				return true
			})
			return h.T("a")
		})
	})
	m.Handle("/b", func(_ context.Context, _ *router.Context) h.Node { return h.T("b") })
	m.Handle("/c", func(_ context.Context, _ *router.Context) h.Node { return h.T("c") })

	rc := m.Bind(rootCtx, "/start", nil)
	rc.Navigate("/a")

	if watchRuns != 1 || pageCleanups != 0 || layoutCleanups != 0 {
		t.Fatalf("after /a mount: watchRuns=%d pageCleanups=%d layoutCleanups=%d", watchRuns, pageCleanups, layoutCleanups)
	}
	sig.Set(2)
	if watchRuns != 2 {
		t.Fatalf("expected watchRuns=2 while on /a, got %d", watchRuns)
	}

	// Navigate away to /b: /a's page & layout cleanups, watch, and leave guard must be disposed.
	rc.Navigate("/b")
	if pageCleanups != 1 || layoutCleanups != 1 || leaveCalls != 1 {
		t.Fatalf("after /a -> /b: pageCleanups=%d layoutCleanups=%d leaveCalls=%d, want 1,1,1", pageCleanups, layoutCleanups, leaveCalls)
	}

	// Signal updates must no longer trigger /a's disposed watch.
	sig.Set(3)
	if watchRuns != 2 {
		t.Fatalf("disposed /a watch ran after navigating to /b: watchRuns=%d, want 2", watchRuns)
	}

	// Navigating /b -> /c must not invoke /a's disposed OnBeforeLeave guard.
	rc.Navigate("/c")
	if leaveCalls != 1 {
		t.Fatalf("disposed /a leave guard ran on /b -> /c: leaveCalls=%d, want 1", leaveCalls)
	}
}

func TestDeniedGuardAndExternalRedirectDoNotCorruptLocation(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(context.Background())
	defer rootOwner.Dispose()

	m := router.New()
	m.Handle("/home", func(_ context.Context, rc *router.Context) h.Node {
		return h.T("home:" + rc.PeekQuery("q"))
	})
	m.Handle("/denied", func(context.Context, *router.Context) h.Node {
		return h.T("should-not-mount")
	}, router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.Deny(errors.New("forbidden"))
	}))
	m.Handle("/ext", func(context.Context, *router.Context) h.Node {
		return h.T("should-not-mount")
	}, router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.ExternalRedirect("https://auth.example.com/login", 302)
	}))
	m.Handle("/loop", func(context.Context, *router.Context) h.Node {
		return h.T("loop")
	}, router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.SafeLocalRedirect("/loop", "/", 302)
	}))

	rc := m.Bind(rootCtx, "/home?q=1", nil)
	rc.Navigate("/home?q=1")

	var seenPaths []string
	rx.WatchSync(rootCtx, func(tr *rx.Track) {
		seenPaths = append(seenPaths, rc.Path(tr))
	})
	if len(seenPaths) != 1 || seenPaths[0] != "/home" {
		t.Fatalf("initial seenPaths=%v, want [/home]", seenPaths)
	}

	// Standalone Resolve with denied/external routes must not mutate live rc.Location.
	if _, err := m.Resolve(router.WithContext(context.Background(), rc), "/denied"); err != nil {
		t.Fatalf("Resolve(/denied) err: %v", err)
	}
	if got := rc.Location(rx.Untracked()); got.Path != "/home" || got.RawQuery != "q=1" {
		t.Fatalf("Resolve(/denied) mutated live Location to %+v", got)
	}

	// Navigate to external redirect must not corrupt live rc.Location.
	rc.Navigate("/ext")
	if got := rc.Location(rx.Untracked()); got.Path != "/home" || got.RawQuery != "q=1" {
		t.Fatalf("Navigate(/ext) mutated live Location to %+v", got)
	}

	// Navigate to redirect loop error must not corrupt live rc.Location.
	rc.Navigate("/loop")
	if got := rc.Location(rx.Untracked()); got.Path != "/home" || got.RawQuery != "q=1" {
		t.Fatalf("Navigate(/loop) mutated live Location to %+v", got)
	}

	// Watch must never have observed /denied, /ext, or /loop.
	if len(seenPaths) != 1 {
		t.Fatalf("live Path signal emitted spurious locations: %v", seenPaths)
	}
}

func TestIndexHTMLNormalizationAndFromContext(t *testing.T) {
	m := router.New()
	m.HandleIndex(func(ctx context.Context, rc *router.Context) h.Node {
		if router.From(ctx) != rc {
			t.Fatalf("router.From(ctx) did not return active *router.Context")
		}
		return h.T("home:" + rc.PeekQuery("tab") + ":" + rc.Location(rx.Untracked()).Hash)
	})
	m.Prefix("/admin", func(r *router.Mux) {
		r.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
			return h.T("admin-home")
		})
	})
	m.Handle("/my-index.html", func(_ context.Context, _ *router.Context) h.Node {
		return h.T("custom-file")
	})

	cases := []struct {
		rawURL   string
		wantPath string
		wantText string
	}{
		{"/index.html", "/", "home::"},
		{"/INDEX.HTML?tab=1", "/", "home:1:"},
		{"/INDEX.HTML?tab=1#top", "/", "home:1:top"},
		{"/index.html/", "/", "home::"},
		{"/admin/index.html", "/admin", "admin-home"},
		{"/admin/INDEX.HTML?tab=2", "/admin", "admin-home"},
		{"/my-index.html", "/my-index.html", "custom-file"},
	}

	for _, tc := range cases {
		t.Run(tc.rawURL, func(t *testing.T) {
			res, err := m.Resolve(context.Background(), tc.rawURL)
			if err != nil {
				t.Fatalf("Resolve(%q) err: %v", tc.rawURL, err)
			}
			if res.NotFound {
				t.Fatalf("Resolve(%q) returned NotFound", tc.rawURL)
			}
			if res.Location.Path != tc.wantPath {
				t.Fatalf("Resolve(%q) path=%q, want %q", tc.rawURL, res.Location.Path, tc.wantPath)
			}
			node, err := res.Render(context.Background())
			if err != nil {
				t.Fatalf("Render(%q) err: %v", tc.rawURL, err)
			}
			if got := textOf(node); got != tc.wantText {
				t.Fatalf("Render(%q) got %q, want %q", tc.rawURL, got, tc.wantText)
			}
		})
	}

	// NewContext also normalizes initial /index.html path.
	rc := router.NewContext(m, router.Location{Path: "/admin/index.html"})
	if got := rc.Path(rx.Untracked()); got != "/admin" {
		t.Fatalf("NewContext(/admin/index.html) path=%q, want /admin", got)
	}
	if router.From(context.Background()) != nil {
		t.Fatal("router.From on bare context should return nil")
	}
	if router.From(router.WithContext(context.Background(), rc)) != rc {
		t.Fatal("router.From(WithContext) should return rc")
	}
}

func TestMatchResultPageOwnerAndHashOnlyURL(t *testing.T) {
	var nilRes *router.MatchResult
	if nilRes.PageOwner() != nil {
		t.Fatal("(*MatchResult)(nil).PageOwner() must return nil")
	}

	_, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	res := &router.MatchResult{}
	res.SetPageOwner(owner)
	if res.PageOwner() != owner {
		t.Fatalf("MatchResult.PageOwner() = %p, want %p", res.PageOwner(), owner)
	}

	// Hash-only URLs ("#section") have '#' at index 0 and must parse cleanly
	// to path="/", rawQuery="", hash="section".
	m := router.New()
	m.HandleIndex(func(_ context.Context, rc *router.Context) h.Node {
		return h.T("idx:" + rc.Location(rx.Untracked()).Hash)
	})
	matched, err := m.Resolve(context.Background(), "#section")
	if err != nil {
		t.Fatalf("Resolve(#section): %v", err)
	}
	if matched.NotFound {
		t.Fatal("Resolve(#section) returned NotFound")
	}
	if matched.Location.Path != "/" || matched.Location.RawQuery != "" || matched.Location.Hash != "section" {
		t.Fatalf("Resolve(#section) location = %+v, want path=/ query='' hash=section", matched.Location)
	}
}
