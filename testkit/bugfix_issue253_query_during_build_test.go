//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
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
		name    string
		build   func(ctx context.Context, rc *router.Context)
		onMount func(ctx context.Context, rc *router.Context)
		query   string
		seen    []string
	}{
		{"effect", inEffect(setX), nil, "x=1", []string{"", "1"}},
		{"page function", func(_ context.Context, rc *router.Context) { setX(rc) }, nil, "x=1", []string{"", "1"}},
		{"navigate", inEffect(func(rc *router.Context) { rc.Navigate("?x=1", replace...) }), nil, "x=1", []string{"", "1"}},
		{"same path", inEffect(func(rc *router.Context) { rc.Navigate("/page?x=1", replace...) }), nil, "x=1", []string{"", "1"}},
		{"two parameters", inEffect(func(rc *router.Context) {
			rc.SetQuery("y", "2", replace...)
			setX(rc)
		}), nil, "y=2&x=1", []string{"", "1"}},
		{"last one wins", inEffect(func(rc *router.Context) {
			rc.SetQuery("x", "0", replace...)
			setX(rc)
		}), nil, "x=1", []string{"", "0", "1"}},
		{"mount hook comes later", func(_ context.Context, rc *router.Context) {
			rc.SetQuery("x", "0", replace...)
		}, func(_ context.Context, rc *router.Context) { setX(rc) }, "x=1", nil},
		{"mount hook via router.From", func(_ context.Context, rc *router.Context) {
			rc.SetQuery("x", "0", replace...)
		}, func(ctx context.Context, _ *router.Context) { setX(router.From(ctx)) }, "x=1", nil},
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
						if tc.onMount != nil {
							hook = h.OnMount(func(mCtx context.Context, _ *h.ElRef) { tc.onMount(mCtx, rc) })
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
					env.AssertNoLeaks()
				})
			}
		}
	}
}

// A page that sends the visitor elsewhere while it is built still does so at once,
// both on the first load and after a navigation, and what it wrote to its own
// address does not reach the other page.
func TestBugfixIssue253OtherPageWins(t *testing.T) {
	for _, start := range []string{"/first", "/start"} {
		t.Run(start, func(t *testing.T) {
			secondBuilds := 0
			mux := router.New()
			mux.Handle("/start", func(context.Context, *router.Context) h.Node { return h.P(h.T("start")) })
			mux.Handle("/first", func(ctx context.Context, rc *router.Context) h.Node {
				rx.Effect(ctx, func(context.Context, *rx.Track) {
					rc.SetQuery("x", "1")
					rc.Navigate("/second")
				})
				return h.P(h.T("first"))
			})
			mux.Handle("/second", func(context.Context, *router.Context) h.Node {
				secondBuilds++
				return h.P(h.T("second"))
			})
			env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL(start))
			dom := env.MountApp()
			if start == "/start" {
				dom.Router().Navigate("/first")
				env.Flush()
			}
			if secondBuilds != 1 {
				t.Fatalf("secondBuilds = %d, want 1", secondBuilds)
			}
			wantText(t, dom, "second")
			if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/second" || loc.RawQuery != "" {
				t.Fatalf("location = %q ? %q, want /second without a query", loc.Path, loc.RawQuery)
			}
			env.AssertNoLeaks()
		})
	}
}

// TestBugfixIssue253HydrateSSR checks server render followed by hydration with
// SetQuery in an effect created during render, for plain and Loaded routes.
func TestBugfixIssue253HydrateSSR(t *testing.T) {
	replace := []router.NavOption{router.WithReplace(), router.WithScroll(false)}
	for _, loaded := range []bool{false, true} {
		name := "plain"
		if loaded {
			name = "loaded"
		}
		t.Run(name, func(t *testing.T) {
			builds, loads := 0, 0
			page := func(ctx context.Context, rc *router.Context) h.Node {
				builds++
				rx.Effect(ctx, func(context.Context, *rx.Track) {
					if rc.PeekQuery("x") == "" {
						rc.SetQuery("x", "1", replace...)
					}
				})
				return h.Main(h.P(h.Text(func(t *rx.Track) string { return "x is " + rc.Query(t, "x") })))
			}
			mux := router.New()
			if loaded {
				mux.Handle("/page", router.Loaded(func(context.Context, *router.Context) (int, error) {
					loads++
					return loads, nil
				}, func(ctx context.Context, rc *router.Context, _ rx.Read[int]) h.Node { return page(ctx, rc) }))
			} else {
				mux.Handle("/page", page)
			}
			dom := testkit.RoundTripHydrate(t, app.New(mux), "/page")
			// 1 SSR render + 1 client hydration render.
			if builds != 2 {
				t.Fatalf("builds (SSR + hydrate) = %d, want 2", builds)
			}
			if loaded && loads != 1 {
				t.Fatalf("loads (SSR boot reused on hydrate) = %d, want 1", loads)
			}
			if got := dom.Router().Location(rx.Untracked()).RawQuery; got != "x=1" {
				t.Fatalf("query = %q, want x=1", got)
			}
			wantText(t, dom, "x is 1")
		})
	}
}

// TestBugfixIssue253EdgeCases checks KeepAlive, modals, RevalidateOnQuery,
// hash mode, guards/redirects, view transitions, not-found/denied, and panicking
// pages when a route navigates during build.
func TestBugfixIssue253EdgeCases(t *testing.T) {
	replace := []router.NavOption{router.WithReplace(), router.WithScroll(false)}

	t.Run("KeepAlive param change and leaving on activate", func(t *testing.T) {
		builds := 0
		mux := router.New()
		mux.Handle("/items/{id}", func(ctx context.Context, rc *router.Context) h.Node {
			builds++
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("x") == "" {
					rc.SetQuery("x", "1", replace...)
				}
			})
			return h.P(h.Text(func(t *rx.Track) string {
				return rc.PathValue(t, "id") + ":" + rc.Query(t, "x")
			}))
		}, router.KeepAlive())
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/items/1"))
		dom := env.MountApp()
		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		wantText(t, dom, "1:1")
		dom.Router().Navigate("/items/2?x=2")
		env.Flush()
		if builds != 1 {
			t.Fatalf("builds after KeepAlive param change = %d, want 1", builds)
		}
		wantText(t, dom, "2:2")
		env.AssertNoLeaks()
	})

	t.Run("KeepAlive leaving on mount does not pollute target", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/a", func(ctx context.Context, rc *router.Context) h.Node {
			rc.SetQuery("x", "1", replace...)
			return h.Main(
				h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
					router.From(mCtx).Navigate("/b")
				}),
				h.P(h.T("a")),
			)
		}, router.KeepAlive())
		mux.Handle("/b", func(context.Context, *router.Context) h.Node {
			return h.P(h.T("b"))
		})
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/a"))
		dom := env.MountApp()
		wantText(t, dom, "b")
		if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/b" || loc.RawQuery != "" {
			t.Fatalf("location = %q ? %q, want /b without query", loc.Path, loc.RawQuery)
		}
		env.AssertNoLeaks()
	})

	t.Run("modal route keeps modal open and query clean", func(t *testing.T) {
		modalBuilds := 0
		mux := router.New()
		mux.Handle("/list", func(context.Context, *router.Context) h.Node { return h.P(h.T("list")) })
		mux.Handle("/task", func(ctx context.Context, rc *router.Context) h.Node {
			modalBuilds++
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("tab") == "" {
					rc.SetQuery("tab", "info", replace...)
				}
			})
			return h.P(h.Text(func(t *rx.Track) string { return "task:" + rc.Query(t, "tab") }))
		}, router.AsModalFrom("/list"))
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/list"))
		dom := env.MountApp()
		dom.Router().Navigate("/task")
		env.Flush()
		if modalBuilds != 1 {
			t.Fatalf("modalBuilds = %d, want 1", modalBuilds)
		}
		if !dom.Router().IsModal(rx.Untracked()) {
			t.Fatalf("IsModal = false, want true")
		}
		if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/task" || loc.RawQuery != "tab=info" {
			t.Fatalf("location = %q ? %q, want /task?tab=info", loc.Path, loc.RawQuery)
		}
		wantText(t, dom, "listtask:info")
		dom.Router().DismissModal()
		env.Flush()
		if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/list" || loc.RawQuery != "" {
			t.Fatalf("after dismiss: location = %q ? %q, want /list without query", loc.Path, loc.RawQuery)
		}
		env.AssertNoLeaks()
	})

	t.Run("Loaded with RevalidateOnQuery", func(t *testing.T) {
		for _, first := range []bool{true, false} {
			name := "first load"
			if !first {
				name = "after nav"
			}
			t.Run(name, func(t *testing.T) {
				builds, loads := 0, 0
				mux := router.New()
				mux.Handle("/start", func(context.Context, *router.Context) h.Node { return h.P(h.T("start")) })
				mux.Handle("/page", router.Loaded(
					func(_ context.Context, rc *router.Context) (string, error) {
						loads++
						return "data:" + rc.PeekQuery("x"), nil
					},
					func(ctx context.Context, rc *router.Context, data rx.Read[string]) h.Node {
						builds++
						rx.Effect(ctx, func(context.Context, *rx.Track) {
							if rc.PeekQuery("x") == "" {
								rc.SetQuery("x", "1", replace...)
							}
						})
						return h.P(h.Text(data.Get))
					},
				), router.RevalidateOnQuery("x"))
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
				if builds != 1 {
					t.Fatalf("builds = %d, want 1", builds)
				}
				if loads != 2 {
					t.Fatalf("loads = %d, want 2 (initial + RevalidateOnQuery)", loads)
				}
				if got := dom.Router().Location(rx.Untracked()).RawQuery; got != "x=1" {
					t.Fatalf("query = %q, want x=1", got)
				}
				wantText(t, dom, "data:1")
				env.AssertNoLeaks()
			})
		}
	})

	t.Run("hash mode", func(t *testing.T) {
		builds := 0
		mux := router.New(router.WithHashMode())
		mux.Handle("/page", func(ctx context.Context, rc *router.Context) h.Node {
			builds++
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("x") == "" {
					rc.SetQuery("x", "1", replace...)
				}
			})
			return h.P(h.Text(func(t *rx.Track) string { return "x is " + rc.Query(t, "x") }))
		})
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/index.html#/page"))
		dom := env.MountApp()
		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		if got := dom.Router().Location(rx.Untracked()).RawQuery; got != "x=1" {
			t.Fatalf("query = %q, want x=1", got)
		}
		wantText(t, dom, "x is 1")
		env.AssertNoLeaks()
	})

	t.Run("guard local redirect then SetQuery", func(t *testing.T) {
		builds := 0
		mux := router.New()
		mux.Handle("/old", func(context.Context, *router.Context) h.Node { return h.P(h.T("old")) },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.SafeLocalRedirect("/page", "/", 302)
			}))
		mux.Handle("/page", func(ctx context.Context, rc *router.Context) h.Node {
			builds++
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("x") == "" {
					rc.SetQuery("x", "1", replace...)
				}
			})
			return h.P(h.Text(func(t *rx.Track) string { return "x is " + rc.Query(t, "x") }))
		})
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/old"))
		dom := env.MountApp()
		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		if loc := dom.Router().Location(rx.Untracked()); loc.Path != "/page" || loc.RawQuery != "x=1" {
			t.Fatalf("location = %q ? %q, want /page?x=1", loc.Path, loc.RawQuery)
		}
		wantText(t, dom, "x is 1")
		env.AssertNoLeaks()
	})

	t.Run("view transition", func(t *testing.T) {
		builds := 0
		mux := router.New(router.WithViewTransition())
		mux.Handle("/start", func(context.Context, *router.Context) h.Node { return h.P(h.T("start")) })
		mux.Handle("/page", func(ctx context.Context, rc *router.Context) h.Node {
			builds++
			rx.Effect(ctx, func(context.Context, *rx.Track) {
				if rc.PeekQuery("x") == "" {
					rc.SetQuery("x", "1", replace...)
				}
			})
			return h.P(h.Text(func(t *rx.Track) string { return "x is " + rc.Query(t, "x") }))
		})
		env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/start"))
		dom := env.MountApp()
		dom.Router().Navigate("/page")
		env.Flush()
		if builds != 1 {
			t.Fatalf("builds = %d, want 1", builds)
		}
		if got := dom.Router().Location(rx.Untracked()).RawQuery; got != "x=1" {
			t.Fatalf("query = %q, want x=1", got)
		}
		wantText(t, dom, "x is 1")
		env.AssertNoLeaks()
	})

	t.Run("not-found and denied pages navigating away on first load", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			startURL string
			wantPath string
			wantBody string
		}{
			{"not found", "/missing", "/home", "home"},
			{"denied", "/secret", "/login", "login"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				targetBuilds := 0
				mux := router.New()
				mux.Handle("/home", func(context.Context, *router.Context) h.Node {
					targetBuilds++
					return h.P(h.T("home"))
				})
				mux.Handle("/login", func(context.Context, *router.Context) h.Node {
					targetBuilds++
					return h.P(h.T("login"))
				})
				mux.Handle("/secret", func(context.Context, *router.Context) h.Node { return h.P(h.T("secret")) },
					router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
						return router.Deny(errors.New("denied"))
					}))
				mux.NotFound(func(ctx context.Context, rc *router.Context) h.Node {
					rx.Effect(ctx, func(context.Context, *rx.Track) { rc.Navigate("/home") })
					return h.P(h.T("404"))
				})
				mux.ErrorPage(func(ctx context.Context, rc *router.Context, _ error) h.Node {
					rx.Effect(ctx, func(context.Context, *rx.Track) { rc.Navigate("/login") })
					return h.P(h.T("err"))
				})
				env := testkit.New(t, testkit.WithApp(app.New(mux, app.WithOnError(func(context.Context, error) {}))), testkit.InitialURL(tc.startURL))
				dom := env.MountApp()
				if targetBuilds != 1 {
					t.Fatalf("targetBuilds = %d, want 1", targetBuilds)
				}
				if got := dom.Router().Path(rx.Untracked()); got != tc.wantPath {
					t.Fatalf("path = %q, want %q", got, tc.wantPath)
				}
				wantText(t, dom, tc.wantBody)
				env.AssertNoLeaks()
			})
		}
	})

	t.Run("panicking page discards its held query before ErrorPage", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/broken", func(_ context.Context, rc *router.Context) h.Node {
			rc.SetQuery("x", "1", replace...)
			panic(errors.New("boom"))
		})
		mux.ErrorPage(func(_ context.Context, rc *router.Context, err error) h.Node {
			return h.P(h.T("err:" + err.Error() + ":" + rc.PeekQuery("x")))
		})
		env := testkit.New(t, testkit.WithApp(app.New(mux, app.WithOnError(func(context.Context, error) {}))), testkit.InitialURL("/broken"))
		dom := env.MountApp()
		if got := dom.Router().Location(rx.Untracked()).RawQuery; got != "" {
			t.Fatalf("query after panic = %q, want empty", got)
		}
		wantText(t, dom, "err:boom:")
		env.AssertNoLeaks()
	})
}
