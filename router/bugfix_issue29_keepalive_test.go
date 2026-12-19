package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixIssue29ParamRenders navigates /items/1, /other, /items/2 on a Mux built
// with WithKeepAliveCache() and the given route options. It returns how many
// times the page constructor ran and the id the page saw on its last render.
func bugfixIssue29ParamRenders(t *testing.T, routeOpts ...router.RouteOption) (renders int, lastID string) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	m := router.New(router.WithKeepAliveCache())
	m.Handle("/items/{id}", func(_ context.Context, rc *router.Context) h.Node {
		renders++
		lastID = rc.PeekPathValue("id")
		return h.Div(h.T("item " + lastID))
	}, routeOpts...)
	m.Handle("/other", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("other"))
	})

	rc := m.Bind(ctx, "/start", func(*router.MatchResult, h.Node) {})
	rc.Navigate("/items/1")
	rc.Navigate("/other")
	rc.Navigate("/items/2")
	return renders, lastID
}

func TestBugfixIssue29KeepAliveParamRoutes(t *testing.T) {
	cases := []struct {
		name       string
		routeOpts  []router.RouteOption
		wantRender int
		wantID     string
	}{
		{
			// A plain parameterised route is rebuilt, so the page reads id=2
			// instead of the cached id=1.
			name:       "plain parameterised route is rebuilt for a new param",
			wantRender: 2,
			wantID:     "2",
		},
		{
			// KeepAlive() is the documented opt-in that keeps the page mounted
			// across param changes (spec.md section 7), so reuse stays.
			name:       "KeepAlive route keeps its documented param reuse",
			routeOpts:  []router.RouteOption{router.KeepAlive()},
			wantRender: 1,
			wantID:     "1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			renders, lastID := bugfixIssue29ParamRenders(t, tc.routeOpts...)
			if renders != tc.wantRender || lastID != tc.wantID {
				t.Fatalf("renders=%d lastID=%q, want renders=%d lastID=%q", renders, lastID, tc.wantRender, tc.wantID)
			}
		})
	}
}

func TestBugfixIssue29KeepAliveCacheMatchesParamPatterns(t *testing.T) {
	cases := []struct {
		name    string
		opts    []router.KeepAliveCacheOption
		pattern string
		want    bool
	}{
		{name: "empty Include skips a parameterised pattern", pattern: "/items/{id}", want: false},
		{name: "empty Include skips a wildcard parameter", pattern: "/files/{path...}", want: false},
		{name: "empty Include keeps the exact root", pattern: "/{$}", want: true},
		{name: "empty Include keeps a static pattern", pattern: "/board", want: true},
		{
			name:    "explicit Include caches a parameterised pattern",
			opts:    []router.KeepAliveCacheOption{router.KeepAliveInclude("/items/*")},
			pattern: "/items/{id}",
			want:    true,
		},
		{
			name:    "Exclude still wins over an explicit Include",
			opts:    []router.KeepAliveCacheOption{router.KeepAliveInclude("/items/*"), router.KeepAliveExclude("/items/*")},
			pattern: "/items/{id}",
			want:    false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := router.NewKeepAliveCache(tc.opts...)
			if got := cache.Matches(tc.pattern); got != tc.want {
				t.Fatalf("Matches(%q) = %v, want %v", tc.pattern, got, tc.want)
			}
		})
	}
}
