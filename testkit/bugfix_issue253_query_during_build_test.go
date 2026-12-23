//go:build !js || !wasm

package testkit_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBugfixIssue253QueryDuringBuild covers #253: a page that writes its state to
// the address while it is being built is built once, on the first load and after a
// navigation, and the address and the readers of the query end up right.
func TestBugfixIssue253QueryDuringBuild(t *testing.T) {
	replace := []router.NavOption{router.WithReplace(), router.WithScroll(false)}
	inEffect := func(write func(rc *router.Context)) func(context.Context, *router.Context) {
		return func(ctx context.Context, rc *router.Context) {
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("x") == "" {
					write(rc)
				}
			})
		}
	}
	setX := func(rc *router.Context) { rc.SetQuery("x", "1", replace...) }
	for _, tc := range []struct {
		name  string
		build func(ctx context.Context, rc *router.Context)
		query string
		seen  []string
	}{
		{"effect", inEffect(setX), "x=1", []string{"", "1"}},
		{"page function", func(_ context.Context, rc *router.Context) { setX(rc) }, "x=1", []string{"", "1"}},
		{"navigate", inEffect(func(rc *router.Context) { rc.Navigate("?x=1", replace...) }), "x=1", []string{"", "1"}},
		{"same path", inEffect(func(rc *router.Context) { rc.Navigate("/page?x=1", replace...) }), "x=1", []string{"", "1"}},
		{"two parameters", inEffect(func(rc *router.Context) {
			rc.SetQuery("y", "2", replace...)
			setX(rc)
		}), "y=2&x=1", []string{"", "1"}},
		{"last one wins", inEffect(func(rc *router.Context) {
			rc.SetQuery("x", "0", replace...)
			setX(rc)
		}), "x=1", []string{"", "0", "1"}},
		{"mount hook comes later", func(_ context.Context, rc *router.Context) {
			rc.SetQuery("x", "0", replace...)
		}, "x=1", nil},
	} {
		for _, loaded := range []bool{false, true} {
			for _, first := range []bool{false, true} {
				name := tc.name + "/after a navigation"
				if first {
					name = tc.name + "/first load"
				}
				if loaded {
					name += "/loaded"
				}
				t.Run(name, func(t *testing.T) {
					builds, loads := 0, 0
					var seen []string
					page := func(ctx context.Context, rc *router.Context) h.Node {
						builds++
						tc.build(ctx, rc)
						rx.Effect(ctx, func(_ context.Context, t *rx.Track) { seen = append(seen, rc.Query(t, "x")) })
						var hook h.Item
						if tc.seen == nil {
							hook = h.OnMount(func(context.Context, *h.ElRef) { setX(rc) })
						}
						return h.Main(hook, h.P(h.Text(func(t *rx.Track) string { return "x is " + rc.Query(t, "x") })))
					}
					mux := router.New()
					mux.Handle("/start", func(context.Context, *router.Context) h.Node { return h.P(h.T("start")) })
					if loaded {
						mux.Handle("/page", router.Loaded(func(context.Context, *router.Context) (int, error) {
							loads++
							return loads, nil
						}, func(ctx context.Context, rc *router.Context, _ rx.Read[int]) h.Node { return page(ctx, rc) }))
					} else {
						mux.Handle("/page", page)
					}
					start := "/page"
					if !first {
						start = "/start"
					}
					env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL(start))
					dom := env.MountApp()
					if !first {
						dom.Router().Navigate("/page")
						env.Flush()
					}
					if builds != 1 || loaded && loads != 1 {
						t.Fatalf("builds, loads = %d, %d, want 1, 1", builds, loads)
					}
					if got := dom.Router().Location(rx.Untracked()).RawQuery; got != tc.query {
						t.Fatalf("query = %q, want %q", got, tc.query)
					}
					wantText(t, dom, "x is 1")
					if tc.seen != nil && !slices.Equal(seen, tc.seen) {
						t.Fatalf("tracked reads = %q, want %q", seen, tc.seen)
					}
					// Later changes of the page's life are not held.
					dom.Router().SetQuery("x", "3")
					if got := dom.Router().PeekQuery("x"); got != "3" || builds != 1 {
						t.Fatalf("after a later SetQuery: x = %q, builds = %d, want 3, 1", got, builds)
					}
					dom.Router().Back()
					if got := dom.Router().PeekQuery("x"); got != "1" {
						t.Fatalf("after Back: x = %q, want 1", got)
					}
				})
			}
		}
	}
}

// A page that sends the visitor elsewhere while it is built still does so at once,
// and what it wrote to its own address does not reach the other page.
func TestBugfixIssue253OtherPageWins(t *testing.T) {
	for _, start := range []string{"/first", "/start"} {
		t.Run(start, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/start", func(context.Context, *router.Context) h.Node { return h.P(h.T("start")) })
			mux.Handle("/first", func(ctx context.Context, rc *router.Context) h.Node {
				rx.Effect(ctx, func(context.Context, *rx.Track) {
					rc.SetQuery("x", "1")
					rc.Navigate("/second")
				})
				return h.P(h.T("first"))
			})
			mux.Handle("/second", func(context.Context, *router.Context) h.Node { return h.P(h.T("second")) })
			env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL(start))
			dom := env.MountApp()
			if start == "/start" {
				dom.Router().Navigate("/first")
				env.Flush()
				wantText(t, dom, "second")
				if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/second" || loc.RawQuery != "" {
					t.Fatalf("location = %q ? %q, want /second without a query", loc.Path, loc.RawQuery)
				}
				return
			}
			t.Logf("first load: path %q", dom.Router().Path(rx.Untracked()))
		})
	}
}
