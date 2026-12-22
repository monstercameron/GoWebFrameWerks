package router

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func stickyTestPage(context.Context, *Context) h.Node { return h.None() }

func TestStickyQueryApply(t *testing.T) {
	s := &stickyQuery{keys: []string{"mode"}, prefixes: []string{"utm_"}}
	cases := []struct {
		name string
		cur  string
		to   string
		want string
	}{
		{"exact key copied", "mode=light", "/about", "/about?mode=light"},
		{"prefix keys copied in key order", "utm_source=a&utm_medium=b&mode=x", "/about", "/about?mode=x&utm_medium=b&utm_source=a"},
		{"target value wins", "mode=light", "/about?mode=dark", "/about?mode=dark"},
		{"empty target value wins", "mode=light", "/about?mode=", "/about?mode="},
		{"repeated keys kept in order", "utm_s=a&utm_s=b", "/x", "/x?utm_s=a&utm_s=b"},
		{"values encoded", "utm_c=a+b%26c", "/x", "/x?utm_c=a+b%26c"},
		{"target query kept first", "mode=l", "/x?z=1", "/x?z=1&mode=l"},
		{"fragment kept", "mode=l", "/x#top", "/x?mode=l#top"},
		{"fragment after target query", "mode=l", "/x?a=1#top", "/x?a=1&mode=l#top"},
		{"no sticky key in current", "other=1", "/x", "/x"},
		{"no current query", "", "/x", "/x"},
		{"https is external", "mode=l", "https://example.com/", "https://example.com/"},
		{"protocol relative is external", "mode=l", "//example.com/x", "//example.com/x"},
		{"mailto is another scheme", "mode=l", "mailto:a@example.com", "mailto:a@example.com"},
		{"hash only is untouched", "mode=l", "#sec", "#sec"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.apply(tc.cur, tc.to); got != tc.want {
				t.Fatalf("apply(%q, %q) = %q, want %q", tc.cur, tc.to, got, tc.want)
			}
		})
	}
}

func TestStickyQueryNilAndLiteralStar(t *testing.T) {
	var none *stickyQuery
	if got := none.apply("mode=l", "/x"); got != "/x" {
		t.Fatalf("nil set changed the target: %q", got)
	}
	// A lone "*" is an exact name, not a wildcard for every parameter.
	s := &stickyQuery{keys: []string{"*"}}
	if got := s.apply("a=1&*=2", "/x"); got != "/x?%2A=2" {
		t.Fatalf("lone star got %q, want exact-name match /x?%%2A=2", got)
	}
	// StickyQuery splits "utm_*" into a prefix and ignores empty names.
	m := New(StickyQuery("utm_*", "", "mode", "*"))
	if !m.sticky().match("utm_source") || m.sticky().match("source") || !m.sticky().match("mode") || !m.sticky().match("*") {
		t.Fatalf("StickyQuery parsed to %+v", m.root.cfg.sticky)
	}
}

// stickyHref evaluates the href a rendered Link carries, static or bound.
func stickyHref(t *testing.T, node h.Node, rCtx context.Context) string {
	t.Helper()
	el, ok := node.(*view.CondNode).Then(rCtx).(*view.ElementNode)
	if !ok {
		t.Fatalf("Link did not render an element")
	}
	for _, it := range el.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Name == "href" {
				return v.Value
			}
		case view.DynamicAttr:
			if v.Name == "href" {
				return v.Eval(rx.Untracked())
			}
		}
	}
	t.Fatalf("Link has no href")
	return ""
}

func TestStickyLinkHrefFollowsQuery(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(StickyQuery("mode", "utm_*"))
	m.HandleIndex(stickyTestPage)
	m.Handle("/about", stickyTestPage)
	rc := m.Bind(ctx, "/?mode=light&utm_source=ad", nil)
	rCtx := WithContext(ctx, rc)

	cases := []struct {
		name string
		href string
		opts LinkOptions
		want string
	}{
		{"path gets sticky keys", "/about", LinkOptions{}, "/about?mode=light&utm_source=ad"},
		{"target value wins", "/about?mode=dark", LinkOptions{}, "/about?mode=dark&utm_source=ad"},
		{"opt out", "/about", LinkOptions{NoStickyQuery: true}, "/about"},
		{"external untouched", "https://example.com/a", LinkOptions{}, "https://example.com/a"},
		{"hash only untouched", "#top", LinkOptions{}, "#top"},
		{"fragment kept", "/about#team", LinkOptions{}, "/about?mode=light&utm_source=ad#team"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stickyHref(t, LinkWith(tc.href, tc.opts, h.T("x")), rCtx)
			if got != tc.want {
				t.Fatalf("href = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStickyLinkHrefUpdatesWithQuery(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(StickyQuery("mode"))
	m.HandleIndex(stickyTestPage)
	m.Handle("/about", stickyTestPage)
	rc := m.Bind(ctx, "/?mode=light", nil)
	rCtx := WithContext(ctx, rc)

	dyn, ok := LinkWith("/about", LinkOptions{}, h.T("x")).(*view.CondNode).Then(rCtx).(*view.ElementNode)
	if !ok {
		t.Fatal("Link did not render an element")
	}
	var bound view.DynamicAttr
	for _, it := range dyn.Items {
		if v, ok := it.(view.DynamicAttr); ok && v.Name == "href" {
			bound = v
		}
	}
	if bound.Eval == nil {
		t.Fatal("href under a sticky mux is not a bound attribute")
	}

	var seen []string
	rx.WatchSync(rCtx, func(tr *rx.Track) {
		seen = append(seen, bound.Eval(tr))
	})
	rc.SetQuery("mode", "dark")
	if last := seen[len(seen)-1]; last != "/about?mode=dark" {
		t.Fatalf("href after SetQuery = %q, want /about?mode=dark (history %v)", last, seen)
	}
}

func TestStickyNavigateCarriesAndOptsOut(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(StickyQuery("mode"))
	m.HandleIndex(stickyTestPage)
	m.Handle("/about", stickyTestPage)
	m.Handle("/team", stickyTestPage)
	rc := m.Bind(ctx, "/?mode=light", nil)

	rc.Navigate("/about")
	if got := rc.PeekQuery("mode"); got != "light" {
		t.Fatalf("Navigate dropped sticky mode: got %q, want light", got)
	}
	rc.Navigate("/team", WithoutStickyQuery())
	if got := rc.PeekQuery("mode"); got != "" {
		t.Fatalf("WithoutStickyQuery still added mode=%q", got)
	}
	rc.Navigate("/about?mode=dark")
	if got := rc.PeekQuery("mode"); got != "dark" {
		t.Fatalf("target value lost: mode=%q, want dark", got)
	}
}

func TestStickyGuardRedirectKeepsKeys(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := New(StickyQuery("utm_*"))
	m.HandleIndex(stickyTestPage)
	m.Handle("/login", stickyTestPage)
	m.Handle("/private", stickyTestPage, WithGuard(func(context.Context, *Context) GuardResult {
		return SafeLocalRedirect("/login", "/", 302)
	}))
	res, err := m.Resolve(ctx, "/private?utm_source=ad")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Location.Path != "/login" || res.Location.RawQuery != "utm_source=ad" {
		t.Fatalf("redirect landed at %q?%q, want /login?utm_source=ad", res.Location.Path, res.Location.RawQuery)
	}
}
