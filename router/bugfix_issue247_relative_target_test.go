package router

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func issue247Bind(t *testing.T, url string, opts ...MuxOption) (context.Context, *Context) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	mux := New(opts...)
	for _, p := range []string{"/{$}", "/budgets", "/accounts/{id}"} {
		mux.Handle(p, stickyTestPage)
	}
	rc := mux.Bind(ctx, url, nil)
	res, err := mux.Resolve(WithContext(ctx, rc), url)
	if err != nil {
		t.Fatal(err)
	}
	rc.CommitMatch(res)
	return WithContext(ctx, rc), rc
}

func issue247URL(rc *Context) string {
	loc := rc.Location(rx.Untracked())
	return formatURL(loc.Path, loc.RawQuery, loc.Hash)
}

// issue247Link renders a link and returns its element and its click.
func issue247Link(t *testing.T, ctx context.Context, node h.Node) (el *view.ElementNode, click func()) {
	t.Helper()
	el, ok := node.(*view.CondNode).Then(ctx).(*view.ElementNode)
	if !ok {
		t.Fatal("Link did not render an element")
	}
	for _, it := range el.Items {
		if v, ok := it.(view.EventHandler); ok && v.Event == "click" {
			return el, func() { v.Fn(view.EventData{PreventFn: func() {}}) }
		}
	}
	t.Fatal("Link has no click handler")
	return nil, nil
}

// TestBugfixIssue247Targets covers #247 for Navigate and for the href of a Link,
// which must name the address the navigation leads to.
func TestBugfixIssue247Targets(t *testing.T) {
	const here = "/budgets?month=12&tag=a&tag=b#top"
	sticky := []MuxOption{StickyQuery("month")}
	for _, tc := range []struct {
		name     string
		opts     []MuxOption
		to       string
		nav      []NavOption
		link     LinkOptions
		want     string
		wantHref string // when it is not want
	}{
		{name: "query replaces the query", to: "?open=food", want: "/budgets?open=food"},
		{name: "query and fragment", to: "?open=food#row", want: "/budgets?open=food#row"},
		{name: "question mark alone clears the query", to: "?", want: "/budgets"},
		{name: "fragment keeps the query", to: "#row", want: "/budgets?month=12&tag=a&tag=b#row", wantHref: "#row"},
		{name: "empty target drops the fragment", to: "", want: "/budgets?month=12&tag=a&tag=b"},
		{name: "leading space is ignored", to: " \n?open=1", want: "/budgets?open=1"},
		{name: "question mark inside the query", to: "?next=/a?b=1", want: "/budgets?next=/a?b=1"},
		{name: "a path is not relative", to: "/?open=food", want: "/?open=food"},

		{name: "sticky keys stay", opts: sticky, to: "?open=food", want: "/budgets?open=food&month=12"},
		{name: "sticky key of the target wins", opts: sticky, to: "?month=1", want: "/budgets?month=1"},
		{name: "sticky opt-out", opts: sticky, to: "?open=food", nav: []NavOption{WithoutStickyQuery()},
			link: LinkOptions{NoStickyQuery: true}, want: "/budgets?open=food"},
		{name: "sticky opt-out with a path", opts: sticky, to: "/budgets", nav: []NavOption{WithoutStickyQuery()},
			link: LinkOptions{NoStickyQuery: true}, want: "/budgets"},

		{name: "merge adds", to: "?open=food", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&tag=a&tag=b&open=food"},
		{name: "merge replaces every value", to: "?tag=c", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&tag=c"},
		{name: "merge removes an empty value", to: "?tag=&open=1", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&open=1"},
		{name: "merge keeps a bare flag", to: "?print", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&tag=a&tag=b&print"},
		{name: "merge into another page", to: "/accounts/7?tag=c#x", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/accounts/7?month=12&tag=c#x"},
		{name: "merge with a fragment", to: "#row", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&tag=a&tag=b#row", wantHref: "#row"},

		{name: "hash mode query", opts: []MuxOption{WithHashMode()}, to: "?open=food",
			want: "/budgets?open=food", wantHref: "#/budgets?open=food"},
		// "#row" as it is would open the page /row in a new tab.
		{name: "hash mode fragment", opts: []MuxOption{WithHashMode()}, to: "#row",
			want: "/budgets?month=12&tag=a&tag=b#row", wantHref: "#/budgets?month=12&tag=a&tag=b#row"},
		{name: "hash mode merge", opts: []MuxOption{WithHashMode()}, to: "?tag=c", nav: []NavOption{WithMergeQuery()},
			link: LinkOptions{MergeQuery: true}, want: "/budgets?month=12&tag=c", wantHref: "#/budgets?month=12&tag=c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rc := issue247Bind(t, here, tc.opts...)
			wantHref := tc.wantHref
			if wantHref == "" {
				wantHref = tc.want
			}
			node := LinkWith(tc.to, tc.link, h.T("x"))
			if got := stickyHref(t, node, ctx); got != wantHref {
				t.Errorf("href: got %q, want %q", got, wantHref)
			}
			rc.Navigate(tc.to, tc.nav...)
			if got := issue247URL(rc); got != tc.want {
				t.Errorf("Navigate: got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBugfixIssue247LinkFollowsTheAddress keeps one link while the address changes.
func TestBugfixIssue247LinkFollowsTheAddress(t *testing.T) {
	ctx, rc := issue247Bind(t, "/budgets?month=1")
	el, click := issue247Link(t, ctx, LinkWith("?open=7", LinkOptions{MergeQuery: true, ActiveClass: "on"}, h.T("x")))
	var hrefs []string
	current := false
	for _, it := range el.Items {
		switch v := it.(type) {
		case view.DynamicAttr:
			if v.Name == "href" {
				rx.WatchSync(ctx, func(tr *rx.Track) { hrefs = append(hrefs, v.Eval(tr)) })
			} else if v.Name == "aria-current" {
				current = v.Eval(rx.Untracked()) == "page"
			}
		case view.DynamicStyleItem:
			if !v.When(rx.Untracked()) {
				t.Error("active class is off, want it on: the link is on this page")
			}
		}
	}
	if !current {
		t.Error("aria-current is off, want page: the link is on this page")
	}
	rc.Navigate("/accounts/3?month=2")
	if want := []string{"/budgets?month=1&open=7", "/accounts/3?month=2&open=7"}; !slices.Equal(hrefs, want) {
		t.Fatalf("href: got %q, want %q", hrefs, want)
	}
	done := make(chan struct{})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if rc.Query(tr, "open") == "7" {
			close(done)
		}
	})
	click()
	<-done
	if got, want := issue247URL(rc), "/accounts/3?month=2&open=7"; got != want {
		t.Fatalf("after the click: got %q, want %q as in the href", got, want)
	}
}

// TestBugfixIssue247NoStickyLinkClick covers a link that opts out of the sticky
// parameters: its click must lead to the address that its href shows.
func TestBugfixIssue247NoStickyLinkClick(t *testing.T) {
	ctx, rc := issue247Bind(t, "/budgets?month=1", StickyQuery("month"))
	_, click := issue247Link(t, ctx, LinkWith("/accounts/3", LinkOptions{NoStickyQuery: true}, h.T("x")))
	done := make(chan struct{})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if rc.Path(tr) == "/accounts/3" {
			close(done)
		}
	})
	click()
	<-done
	if got := issue247URL(rc); got != "/accounts/3" {
		t.Fatalf("after the click: got %q, want /accounts/3", got)
	}
}

// TestBugfixIssue247PageBeingBuilt resolves against the page that is being built,
// while the live location is still the previous one.
func TestBugfixIssue247PageBeingBuilt(t *testing.T) {
	for name, tc := range map[string]struct {
		call func(ctx context.Context, rc *Context)
		want string
	}{
		"Navigate": {func(_ context.Context, rc *Context) { rc.Navigate("?month=1") }, "/new?month=1"},
		"Go":       {func(ctx context.Context, _ *Context) { Go(ctx, "?month=1") }, "/new?month=1"},
		"Replace":  {func(ctx context.Context, _ *Context) { Replace(ctx, "?month=1", WithMergeQuery()) }, "/new?x=1&month=1"},
		"SetQuery": {func(_ context.Context, rc *Context) { rc.SetQuery("month", "1") }, "/new?x=1&month=1"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			var hrefs []string
			mux := New()
			mux.Handle("/old", stickyTestPage)
			mux.Handle("/new", func(ctx context.Context, rc *Context) h.Node {
				hrefs = append(hrefs, stickyHref(t, Link("?open=7", h.T("x")), ctx))
				if rc.PeekQuery("month") == "" {
					tc.call(ctx, rc)
				}
				return h.None()
			})
			rc := mux.Bind(ctx, "/old?y=1", nil)
			rc.Navigate("/new?x=1")
			if got := issue247URL(rc); got != tc.want {
				t.Errorf("address: got %q, want %q", got, tc.want)
			}
			if hrefs[0] != "/new?open=7" {
				t.Errorf("href in the page function: got %q, want /new?open=7", hrefs[0])
			}
		})
	}
}

// TestBugfixIssue247GuardTarget covers a guard result made by hand. The target of
// SafeLocalRedirect must still start with a slash.
func TestBugfixIssue247GuardTarget(t *testing.T) {
	mux := New()
	mux.Handle("/list", stickyTestPage, WithGuard(func(_ context.Context, rc *Context) GuardResult {
		if rc.PeekQuery("month") == "" {
			return GuardResult{Action: GuardRedirectLocal, Target: "?month=1", Status: 302}
		}
		return Allow()
	}))
	res, err := mux.Resolve(context.Background(), "/list")
	if err != nil {
		t.Fatal(err)
	}
	if got := formatURL(res.Location.Path, res.Location.RawQuery, ""); got != "/list?month=1" {
		t.Fatalf("redirect: got %q, want /list?month=1", got)
	}
	if got := SafeLocalRedirect("?month=1", "/home", 302).Target; got != "/home" {
		t.Fatalf("SafeLocalRedirect: got %q, want the fallback /home", got)
	}
}

// TestBugfixIssue247Prefetch checks which address the prefetch hook of a route sees.
func TestBugfixIssue247Prefetch(t *testing.T) {
	for _, tc := range []struct {
		to   string
		want []string
	}{
		{"?month=2", []string{"/budgets?month=2&mode=dark"}},
		{"/budgets?month=3", []string{"/budgets?month=3&mode=dark"}},
		{"", nil},
		{"#row", nil},
	} {
		t.Run(tc.to, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			var got []string
			hook := WithPrefetch(func(_ context.Context, rc *Context) error {
				got = append(got, issue247URL(rc))
				return nil
			})
			mux := New(StickyQuery("mode"))
			mux.Handle("/{$}", stickyTestPage, hook)
			mux.Handle("/budgets", stickyTestPage, hook)
			rc := mux.Bind(ctx, "/budgets?month=1&mode=dark", nil)
			Prefetch(WithContext(ctx, rc), tc.to)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("prefetched: got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBugfixIssue247Active covers Active for targets without a path.
func TestBugfixIssue247Active(t *testing.T) {
	ctx, _ := issue247Bind(t, "/budgets")
	for path, want := range map[string]bool{"?a=1": true, "#x": true, "": true, "/": false, "/budgets": true} {
		if got := Active(ctx, path, true)(rx.Untracked()); got != want {
			t.Errorf("Active(%q): got %v, want %v", path, got, want)
		}
	}
}
