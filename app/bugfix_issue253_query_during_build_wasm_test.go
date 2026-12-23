//go:build js && wasm

package app

import (
	"context"
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue253QueryDuringBuildWasm verifies #253 through App.MountContext
// on js/wasm for client-rendered and hydrated first loads, with both plain and
// router.Loaded routes: the page builds once, the address ends ?x=1, and the
// DOM shows the new value.
func TestBugfixIssue253QueryDuringBuildWasm(t *testing.T) {
	for _, hydrate := range []bool{false, true} {
		for _, loaded := range []bool{false, true} {
			name := "client-rendered"
			if hydrate {
				name = "hydrated"
			}
			if loaded {
				name += "/loaded"
			} else {
				name += "/plain"
			}
			t.Run(name, func(t *testing.T) {
				env := installFakeBrowserDOM(t)
				rootEl := env.newNode(1, "div", "").setAttr("id", "app")
				env.body.appendChild(rootEl)
				if hydrate {
					rootEl.setAttr("data-fw-root", "")
					mainEl := env.newNode(1, "main", "").setAttr("id", "m")
					pEl := env.newNode(1, "p", "")
					pEl.appendChild(env.newNode(8, "", "$0"))
					pEl.appendChild(env.newNode(3, "", "x is "))
					mainEl.appendChild(pEl)
					rootEl.appendChild(mainEl)
				}

				win := js.Global().Get("window")
				win.Get("location").Set("pathname", "/page")
				hist := win.Get("history")
				state := js.Global().Get("Object").New()
				state.Set("__fw_idx", 0)
				hist.Set("state", state)
				var histCalls []string
				hist.Set("replaceState", env.trackFunc(func(_ js.Value, args []js.Value) any {
					histCalls = append(histCalls, "replace "+args[2].String())
					return nil
				}))
				hist.Set("pushState", env.trackFunc(func(_ js.Value, args []js.Value) any {
					histCalls = append(histCalls, "push "+args[2].String())
					return nil
				}))

				builds, loads := 0, 0
				page := func(ctx context.Context, rc *router.Context) h.Node {
					builds++
					rx.Effect(ctx, func(context.Context, *rx.Track) {
						if rc.PeekQuery("x") == "" {
							rc.SetQuery("x", "1", router.WithReplace(), router.WithScroll(false))
						}
					})
					return h.Main(
						h.ID("m"),
						h.P(h.Text(func(tr *rx.Track) string { return "x is " + rc.Query(tr, "x") })),
					)
				}
				mux := router.New()
				if loaded {
					mux.Handle("/page", router.Loaded(
						func(context.Context, *router.Context) (int, error) {
							loads++
							return loads, nil
						},
						func(ctx context.Context, rc *router.Context, _ rx.Read[int]) h.Node {
							return page(ctx, rc)
						},
					))
				} else {
					mux.Handle("/page", page)
				}

				var mountErrs []error
				mounted := make(chan *router.Context, 1)
				a := New(mux,
					WithOnError(func(_ context.Context, err error) {
						mountErrs = append(mountErrs, err)
					}),
					WithOnMount(func(ctx context.Context) {
						mounted <- router.From(ctx)
					}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- a.MountContext(ctx, "#app") }()

				var rc *router.Context
				select {
				case rc = <-mounted:
				case err := <-done:
					cancel()
					t.Fatalf("MountContext returned early: %v", err)
				}
				defer func() {
					cancel()
					if err := <-done; err != nil {
						t.Errorf("MountContext: %v", err)
					}
				}()

				if len(mountErrs) != 0 {
					t.Fatalf("unexpected mount/hydration errors: %v", mountErrs)
				}
				if builds != 1 {
					t.Fatalf("builds = %d, want 1", builds)
				}
				if loaded && loads != 1 {
					t.Fatalf("loads = %d, want 1", loads)
				}
				if loc := rc.Location(rx.Untracked()); loc.Path != "/page" || loc.RawQuery != "x=1" {
					t.Fatalf("location = %q ? %q, want /page?x=1", loc.Path, loc.RawQuery)
				}
				if want := []string{"replace /page?x=1"}; !slices.Equal(histCalls, want) {
					t.Fatalf("history calls = %q, want %q", histCalls, want)
				}
				if got := jsString(rootEl.jsVal.Get("textContent")); got != "x is 1" {
					t.Fatalf("DOM textContent = %q, want %q", got, "x is 1")
				}
			})
		}
	}
}

// TestBugfixIssue253HydrationFallbackWasm verifies that when SSR hydration
// fails and falls back to CSR under a restarted owner, SetQuery from an effect
// during render still runs once for the recovered page, updates the DOM, and
// leaves the restarted page alive for later query changes.
func TestBugfixIssue253HydrationFallbackWasm(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "")
	wrong := env.newNode(1, "section", "")
	wrong.appendChild(env.newNode(3, "", "stale"))
	rootEl.appendChild(wrong)
	env.body.appendChild(rootEl)

	win := js.Global().Get("window")
	win.Get("location").Set("pathname", "/page")

	builds := 0
	mux := router.New()
	mux.Handle("/page", func(ctx context.Context, rc *router.Context) h.Node {
		builds++
		rx.Effect(ctx, func(context.Context, *rx.Track) {
			if rc.PeekQuery("x") == "" {
				rc.SetQuery("x", "1", router.WithReplace(), router.WithScroll(false))
			}
		})
		return h.Main(h.P(h.Text(func(tr *rx.Track) string { return "x is " + rc.Query(tr, "x") })))
	})

	mounted := make(chan *router.Context, 1)
	a := New(mux,
		WithOnError(func(context.Context, error) {}),
		WithOnMount(func(ctx context.Context) { mounted <- router.From(ctx) }),
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.MountContext(ctx, "#app") }()

	var rc *router.Context
	select {
	case rc = <-mounted:
	case err := <-done:
		cancel()
		t.Fatalf("MountContext returned early: %v", err)
	}
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("MountContext: %v", err)
		}
	}()

	// 1 failed hydration build + 1 CSR fallback build (never a 3rd build from SetQuery).
	if builds != 2 {
		t.Fatalf("builds = %d, want 2", builds)
	}
	if loc := rc.Location(rx.Untracked()); loc.Path != "/page" || loc.RawQuery != "x=1" {
		t.Fatalf("location = %q ? %q, want /page?x=1", loc.Path, loc.RawQuery)
	}
	if got := jsString(rootEl.jsVal.Get("textContent")); got != "x is 1" {
		t.Fatalf("DOM textContent = %q, want %q", got, "x is 1")
	}

	rc.SetQuery("x", "2", router.WithReplace(), router.WithScroll(false))
	if builds != 2 {
		t.Fatalf("builds after later SetQuery = %d, want 2", builds)
	}
	if got := jsString(rootEl.jsVal.Get("textContent")); got != "x is 2" {
		t.Fatalf("DOM textContent after later SetQuery = %q, want %q", got, "x is 2")
	}
}

// TestBugfixIssue253OtherPageWinsWasm verifies that on js/wasm a page that
// navigates to another page from an effect during the first load (client or
// hydrated) lands on the other page, builds it once, and renders it in the DOM.
func TestBugfixIssue253OtherPageWinsWasm(t *testing.T) {
	for _, hydrate := range []bool{false, true} {
		name := "client-rendered"
		if hydrate {
			name = "hydrated"
		}
		t.Run(name, func(t *testing.T) {
			env := installFakeBrowserDOM(t)
			rootEl := env.newNode(1, "div", "").setAttr("id", "app")
			env.body.appendChild(rootEl)
			if hydrate {
				rootEl.setAttr("data-fw-root", "")
				pEl := env.newNode(1, "p", "")
				pEl.appendChild(env.newNode(3, "", "first"))
				rootEl.appendChild(pEl)
			}

			win := js.Global().Get("window")
			win.Get("location").Set("pathname", "/first")

			secondBuilds := 0
			mux := router.New()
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

			mounted := make(chan *router.Context, 1)
			a := New(mux, WithOnMount(func(ctx context.Context) { mounted <- router.From(ctx) }))
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- a.MountContext(ctx, "#app") }()

			var rc *router.Context
			select {
			case rc = <-mounted:
			case err := <-done:
				cancel()
				t.Fatalf("MountContext returned early: %v", err)
			}
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("MountContext: %v", err)
				}
			}()

			if secondBuilds != 1 {
				t.Fatalf("secondBuilds = %d, want 1", secondBuilds)
			}
			if loc := rc.Location(rx.Untracked()); loc.Path != "/second" || loc.RawQuery != "" {
				t.Fatalf("location = %q ? %q, want /second without query", loc.Path, loc.RawQuery)
			}
			if got := jsString(rootEl.jsVal.Get("textContent")); got != "second" {
				t.Fatalf("DOM textContent = %q, want second", got)
			}
		})
	}
}
