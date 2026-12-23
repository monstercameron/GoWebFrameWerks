//go:build js && wasm

package router

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue248QueryScroll covers #248: SetQuery keeps the scroll position,
// with a fragment in the address too, unless WithScroll(true) is given. Other
// navigations on the open page scroll as they did.
func TestBugfixIssue248QueryScroll(t *testing.T) {
	cases := []struct {
		name          string
		start         string
		uncommitted   bool // the first match was not committed, so SetQuery commits the page
		nav           func(rc *Context)
		wantURL       string
		wantScrollTo  int
		wantScrollInt int
	}{
		{
			name:    "SetQuery",
			start:   "/list?sort=up",
			nav:     func(rc *Context) { rc.SetQuery("sort", "down") },
			wantURL: "/list?sort=down",
		},
		{
			name:        "SetQuery that commits the page",
			start:       "/list?sort=up",
			uncommitted: true,
			nav:         func(rc *Context) { rc.SetQuery("sort", "down") },
			wantURL:     "/list?sort=down",
		},
		{
			name:    "SetQuery with a fragment in the address",
			start:   "/list?sort=up#sec-2",
			nav:     func(rc *Context) { rc.SetQuery("sort", "down") },
			wantURL: "/list?sort=down#sec-2",
		},
		{
			name:    "SetQuery with another option",
			start:   "/list#sec-2",
			nav:     func(rc *Context) { rc.SetQuery("sort", "down", WithReplace()) },
			wantURL: "/list?sort=down#sec-2",
		},
		{
			name:         "SetQuery WithScroll(true) goes to the top",
			start:        "/list",
			nav:          func(rc *Context) { rc.SetQuery("sort", "down", WithScroll(true)) },
			wantURL:      "/list?sort=down",
			wantScrollTo: 1,
		},
		{
			name:          "SetQuery WithScroll(true) goes to the fragment",
			start:         "/list#sec-2",
			nav:           func(rc *Context) { rc.SetQuery("sort", "down", WithScroll(true)) },
			wantURL:       "/list?sort=down#sec-2",
			wantScrollInt: 1,
		},
		{
			name:    "Navigate to the open page",
			start:   "/list",
			nav:     func(rc *Context) { rc.Navigate("?sort=down") },
			wantURL: "/list?sort=down",
		},
		{
			name:         "Navigate WithScroll(true) to the open page",
			start:        "/list",
			nav:          func(rc *Context) { rc.Navigate("?sort=down", WithScroll(true)) },
			wantURL:      "/list?sort=down",
			wantScrollTo: 1,
		},
		{
			name:         "Navigate to another page",
			start:        "/list",
			nav:          func(rc *Context) { rc.Navigate("/other") },
			wantURL:      "/other",
			wantScrollTo: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)
			page := func(context.Context, *Context) h.Node { return h.P() }
			mux := New()
			mux.Handle("/list", page)
			mux.Handle("/other", page)
			rc := mux.Bind(ctx, tc.start, nil)
			if !tc.uncommitted {
				res, err := mux.Resolve(ctx, tc.start)
				if err != nil {
					t.Fatal(err)
				}
				rc.CommitMatch(res)
			}
			host := &bugfixIssue29Host{}
			rc.history.window = bugfixIssue29Window(t, host, true)
			rc.history.historyObj = js.Undefined()

			tc.nav(rc)

			loc := rc.Location(rx.Untracked())
			if got := formatURL(loc.Path, loc.RawQuery, loc.Hash); got != tc.wantURL {
				t.Errorf("address = %q, want %q", got, tc.wantURL)
			}
			host.mu.Lock()
			defer host.mu.Unlock()
			if got := len(host.scrollTo); got != tc.wantScrollTo {
				t.Errorf("scrollTo calls = %d, want %d", got, tc.wantScrollTo)
			}
			if got := len(host.scrollIntos); got != tc.wantScrollInt {
				t.Errorf("scrollIntoView calls = %d, want %d", got, tc.wantScrollInt)
			}
		})
	}
}
