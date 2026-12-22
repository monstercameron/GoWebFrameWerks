//go:build !js || !wasm

package router

import (
	"context"
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestReplaceRedirectUpdatesFirstHistoryEntry(t *testing.T) {
	page := func(context.Context, *Context) h.Node { return h.T("page") }
	guard := func(res GuardResult) RouteOption {
		return WithGuard(func(context.Context, *Context) GuardResult { return res })
	}
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"local redirect", "/old", "/new?view=data#section"},
		{"chain", "/older", "/new?view=data#section"},
		{"redirect to an unknown page", "/gone", "/missing"},
		{"redirect to a denied page", "/to-denied", "/denied"},
		{"sticky query", "/old?mode=dark&x=1", "/new?view=data&mode=dark#section"},
		{"no redirect", "/new?a=1#top", "/new?a=1#top"},
		{"external redirect", "/ext", "/ext"},
		{"external redirect after a local one", "/to-ext", "/to-ext"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := New(StickyQuery("mode"))
			mux.Handle("/new", page)
			mux.Handle("/next", page)
			mux.Handle("/old", page, guard(SafeLocalRedirect("/new?view=data#section", "/", 301)))
			mux.Handle("/older", page, guard(SafeLocalRedirect("/old", "/", 301)))
			mux.Handle("/gone", page, guard(SafeLocalRedirect("/missing", "/", 301)))
			mux.Handle("/denied", page, guard(Deny(nil)))
			mux.Handle("/to-denied", page, guard(SafeLocalRedirect("/denied", "/", 301)))
			mux.Handle("/ext", page, guard(ExternalRedirect("https://example.com", 302)))
			mux.Handle("/to-ext", page, guard(SafeLocalRedirect("/ext", "/", 301)))

			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()
			rc := mux.Bind(ctx, tc.url, nil)
			res, err := mux.Resolve(WithContext(ctx, rc), tc.url)
			if err != nil {
				t.Fatalf("Resolve(%q): %v", tc.url, err)
			}
			rc.ReplaceRedirect(res)
			if got, want := rc.history.entries, []string{tc.want}; !reflect.DeepEqual(got, want) {
				t.Fatalf("history = %q, want %q", got, want)
			}
		})
	}
}

func TestReplaceRedirectIgnoresMissingState(t *testing.T) {
	var none *Context
	none.ReplaceRedirect(&MatchResult{Redirected: true})
	rc := NewContext(New(), Location{Path: "/"})
	rc.ReplaceRedirect(nil)
	rc.ReplaceRedirect(&MatchResult{Redirected: true, Location: Location{Path: "/new"}})
}
