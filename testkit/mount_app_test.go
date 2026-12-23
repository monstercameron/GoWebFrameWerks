//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func wantText(t *testing.T, dom *testkit.TestDOM, want string) {
	t.Helper()
	if got := dom.Text(); got != want {
		t.Fatalf("Text() = %q, want %q", got, want)
	}
}

func textPage(s string) router.PageFunc {
	return func(context.Context, *router.Context) h.Node { return h.P(h.T(s)) }
}

// The first case of the issue: a page that loads from a local store. The server
// waits for the data and the client starts with its loading state, so hydration
// reports a mismatch for an app that never has server HTML.
func TestMountAppResourceFromLocalStoreStartsLoading(t *testing.T) {
	newApp := func(release <-chan struct{}) *app.App {
		mux := router.New()
		mux.Handle("/events", func(ctx context.Context, _ *router.Context) h.Node {
			saved := storage.LocalSignal(ctx, "event", "none")
			res := rx.NewResource(ctx, func(ctx context.Context) (string, error) {
				select {
				case <-release:
					return saved.Peek(), nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			})
			return h.Main(h.Suspense(h.P(h.T("Loading")), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Ul(h.Li(h.Text(v.Get)))
				})
			}))
		})
		return app.New(mux)
	}
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		env := testkit.New(t, testkit.InitialURL("/events"), testkit.WithApp(newApp(release)))
		env.Storage().RawSet(storage.AreaLocal, "event", "Concert")

		dom := env.MountApp()
		wantText(t, dom, "Loading")
		close(release)
		synctest.Wait()
		dom.Flush()
		wantText(t, dom, "Concert")

		// A second load, abandoned half way, stops with its page.
		pending := testkit.New(t, testkit.InitialURL("/events"), testkit.WithApp(newApp(nil)))
		wantText(t, pending.MountApp(), "Loading")
		pending.AssertNoLeaks()
		env.AssertNoLeaks()
	})
}

// TestClientStartSequenceInBrowser in package app runs the same app through
// App.MountContext on js/wasm and expects the same log.
func TestMountAppMatchesBrowserSequence(t *testing.T) {
	var log []string
	store := rx.NewKey[string]()
	page := func(name string) router.PageFunc {
		return func(ctx context.Context, _ *router.Context) h.Node {
			log = append(log, "render "+name)
			rx.OnCleanup(ctx, func() { log = append(log, "dispose "+name) })
			rx.Effect(ctx, func(context.Context, *rx.Track) { log = append(log, "effect "+name) })
			return h.If(func(*rx.Track) bool { return true }, func(ctx context.Context) h.Node {
				log = append(log, "child "+name+" "+i18n.Locale(ctx)(rx.Untracked())+" "+rx.MustUse(ctx, store))
				return h.P(h.T(name))
			})
		}
	}
	mux := router.New()
	mux.Handle("/old", page("old"), router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.SafeLocalRedirect("/new", "/", 301)
	}))
	mux.Handle("/new", page("new"))
	mux.Handle("/next", page("next"))
	a := app.New(mux,
		app.WithI18n(i18n.Config{DefaultLocale: "de"}),
		app.WithSetup(func(ctx context.Context) context.Context {
			return rx.Provide(ctx, store, "store-"+i18n.Locale(ctx)(rx.Untracked()))
		}),
		app.WithOnMount(func(context.Context) { log = append(log, "mounted") }))

	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/old/index.html"))
	dom := env.MountApp()
	dom.Router().Navigate("/next")
	wantText(t, dom, "next")
	env.AssertNoLeaks()
	want := []string{
		"render new", "effect new", "child new de store-de", "mounted",
		"render next", "effect next", "dispose new", "child next de store-de", "dispose next",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("log =\n%q\nwant\n%q", log, want)
	}
}

type mountAppStore struct{ name string }

// The second case of the issue: children of h.Key and h.If see the locale and
// the setup values. Under testkit.Mount they had neither, and rx.MustUse
// panicked with FW-RX-NO-OWNER.
func TestMountAppKeyAndIfChildrenSeeLocaleAndSetup(t *testing.T) {
	plain := rx.NewKey[string]()
	made := rx.NewKey[*mountAppStore]()
	key := rx.New("a")
	show := rx.New(false)
	child := func(ctx context.Context, label string) h.Node {
		return h.Span(h.T(label + ":" + i18n.Locale(ctx)(rx.Untracked()) + ":" + rx.MustUse(ctx, plain) + ":" + rx.MustUse(ctx, made).name + ";"))
	}
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			h.Key(key.Get, func(ctx context.Context, k string) h.Node { return child(ctx, k) }),
			h.If(show.Get, func(ctx context.Context) h.Node { return child(ctx, "if") }),
		)
	})
	a := app.New(mux,
		app.WithI18n(i18n.Config{DefaultLocale: "de", Supported: []string{"de", "fr"}}),
		app.WithProvide(plain, "val"),
		app.WithProvideFactory(made, func(ctx context.Context) *mountAppStore {
			return &mountAppStore{name: "store-" + i18n.Locale(ctx)(rx.Untracked())}
		}))

	t.Run("app default locale", func(t *testing.T) {
		env := testkit.New(t, testkit.WithApp(a))
		dom := env.MountApp()
		wantText(t, dom, "a:de:val:store-de;")
		key.Set("b")
		show.Set(true)
		dom.Flush()
		wantText(t, dom, "b:de:val:store-de;if:de:val:store-de;")
		env.AssertNoLeaks()
	})
	t.Run("WithLocale", func(t *testing.T) {
		env := testkit.New(t, testkit.WithApp(a), testkit.WithLocale("fr"))
		wantText(t, env.MountApp(), "b:fr:val:store-fr;if:fr:val:store-fr;")
		env.AssertNoLeaks()
	})
}

func TestMountAppLayoutsNavigationAndHistory(t *testing.T) {
	var log []string
	layout := func(name string) router.LayoutFunc {
		return func(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
			rx.OnCleanup(ctx, func() { log = append(log, "-"+name) })
			return h.Div(h.T(name+"["), outlet, h.T("]"))
		}
	}
	page := func(name string) router.PageFunc {
		return func(ctx context.Context, rc *router.Context) h.Node {
			rx.Effect(ctx, func(context.Context, *rx.Track) { log = append(log, "+"+name) })
			rx.OnCleanup(ctx, func() { log = append(log, "-"+name) })
			return h.Div(
				head.Title(name),
				h.Input(h.ID("field")),
				h.T(name+rc.PeekPathValue("id")+"?"),
				h.Text(func(t *rx.Track) string { return rc.Query(t, "edit") }),
				h.Button(h.T("two"), h.Click(func() { router.From(ctx).Navigate("/in/item/2") })),
			)
		}
	}
	mux := router.New()
	mux.Layout(layout("outer"), func(r *router.Mux) {
		r.Handle("/one", page("one"))
		r.Layout(layout("inner"), func(r *router.Mux) {
			r.Handle("/in/item/{id}", page("item"))
		})
	})
	mux.Handle("/bare", textPage("bare"))

	env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/one?edit=new"))
	dom := env.MountApp()
	wantText(t, dom, "outer[one?newtwo]")
	if got := dom.Title(); got != "one" {
		t.Fatalf("Title() = %q, want one", got)
	}

	// A query change keeps the page and what the user typed.
	dom.QueryAll("#field")[0].Input("typed")
	dom.Router().Navigate("/one?edit=old")
	wantText(t, dom, "outer[one?oldtwo]")
	if got := dom.QueryAll("#field")[0].Value(); got != "typed" {
		t.Fatalf("field after a query change = %q, want typed", got)
	}
	if want := []string{"+one"}; !slices.Equal(log, want) {
		t.Fatalf("log = %v, want %v", log, want)
	}

	// A click in the page swaps the outlet inside the persistent outer layout.
	dom.ByRole("button", "two").Click()
	wantText(t, dom, "outer[inner[item2?two]]")
	if fields := dom.QueryAll("#field"); len(fields) != 1 || fields[0].Value() != "" {
		t.Fatalf("the old page is still in the TestDOM: %s", dom.HTML())
	}
	for _, want := range []string{"-one", "+item"} {
		if !slices.Contains(log, want) {
			t.Fatalf("log = %v, want it to contain %s", log, want)
		}
	}
	if slices.Contains(log, "-outer") {
		t.Fatalf("outer layout must stay mounted across nested navigation; log = %v", log)
	}

	// Leaving the layout disposes it and clears the page head.
	dom.Router().Navigate("/bare")
	wantText(t, dom, "bare")
	if !slices.Contains(log, "-outer") {
		t.Fatalf("outer layout must dispose when leaving to /bare; log = %v", log)
	}
	if got := dom.Title(); got != "" {
		t.Fatalf("Title() on a page without one = %q, want empty", got)
	}

	dom.Router().Back()
	wantText(t, dom, "outer[inner[item2?two]]")
	dom.Router().Back()
	wantText(t, dom, "outer[one?oldtwo]")
	dom.Router().Back()
	wantText(t, dom, "outer[one?newtwo]")
	dom.Router().Forward()
	dom.Router().Forward()
	wantText(t, dom, "outer[inner[item2?two]]")
	if got := dom.Router().Path(rx.Untracked()); got != "/in/item/2" {
		t.Fatalf("Router().Path = %q, want /in/item/2", got)
	}

	log = nil
	env.AssertNoLeaks()
	if want := []string{"-inner", "-item", "-outer"}; !slices.Equal(slices.Sorted(slices.Values(log)), want) {
		t.Fatalf("cleanups at the end = %v, want %v once each", log, want)
	}
}

func TestMountAppGuardsAndRedirects(t *testing.T) {
	allowed := rx.NewKey[*rx.Signal[bool]]()
	open := rx.New(false)
	guard := router.WithGuard(func(ctx context.Context, _ *router.Context) router.GuardResult {
		if rx.MustUse(ctx, allowed).Peek() {
			return router.Allow()
		}
		return router.SafeLocalRedirect("/login?from=guard", "/", 302)
	})
	mux := router.New()
	mux.Handle("/private", textPage("private"), guard)
	mux.Handle("/login", func(_ context.Context, rc *router.Context) h.Node {
		return h.P(h.T("login " + rc.PeekQuery("from")))
	})
	mux.Handle("/out", textPage("never"), router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.ExternalRedirect("https://example.com/", 302)
	}))
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.P(h.T("error: " + err.Error()))
	})
	mux.Handle("/denied", textPage("never"), router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
		return router.Deny(errors.New("no entry"))
	}))
	a := app.New(mux, app.WithProvide(allowed, open), app.WithOnError(func(context.Context, error) {}))

	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/private"))
	dom := env.MountApp()
	wantText(t, dom, "login guard")
	if got := dom.Router().Path(rx.Untracked()); got != "/login" {
		t.Fatalf("path after the redirect = %q, want /login", got)
	}
	open.Set(true)
	dom.Router().Navigate("/private")
	wantText(t, dom, "private")
	open.Set(false)
	dom.Router().Navigate("/denied")
	wantText(t, dom, "error: no entry")
	dom.Router().Navigate("/private")
	wantText(t, dom, "login guard")
	env.AssertNoLeaks()

	for url, want := range map[string]string{"/denied": "error: no entry", "/out": ""} {
		env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL(url))
		wantText(t, env.MountApp(), want)
		env.AssertNoLeaks()
	}
}

func TestMountAppNotFoundAndErrorPages(t *testing.T) {
	var reported []string
	mux := router.New()
	mux.HandleIndex(textPage("home"))
	mux.Handle("/broken", func(context.Context, *router.Context) h.Node { panic(errors.New("boom")) })
	mux.NotFound(func(_ context.Context, rc *router.Context) h.Node {
		return h.P(h.T("nothing at " + rc.Path(rx.Untracked())))
	})
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.P(h.T("sorry: " + err.Error()))
	})
	a := app.New(mux, app.WithOnError(func(_ context.Context, err error) {
		reported = append(reported, err.Error())
	}))

	for _, tc := range []struct{ url, want string }{
		{"/missing", "nothing at /missing"},
		{"/broken", "sorry: boom"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL(tc.url))
			dom := env.MountApp()
			wantText(t, dom, tc.want)
			dom.Router().Navigate("/")
			wantText(t, dom, "home")
			dom.Router().Navigate(tc.url)
			wantText(t, dom, tc.want)
			env.AssertNoLeaks()
		})
	}
	if want := []string{"boom", "boom"}; !slices.Equal(reported, want) {
		t.Fatalf("WithOnError got %v, want %v", reported, want)
	}
}

// Work that the first page left behind ends with it: a debounced handler does
// not fire on the next page, while a new one runs on the FakeClock.
func TestMountAppFakeClock(t *testing.T) {
	var saved []string
	page := func(name string) router.PageFunc {
		return func(context.Context, *router.Context) h.Node {
			return h.Input(h.ID("q"), h.OnInput(func(ev h.Event) {
				saved = append(saved, name+"="+ev.Value())
			}, h.Debounce(time.Second)))
		}
	}
	mux := router.New()
	mux.Handle("/a", page("a"))
	mux.Handle("/b", page("b"))
	env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/a"))
	dom := env.MountApp()
	dom.QueryAll("#q")[0].Input("1")
	dom.Router().Navigate("/b")
	dom.QueryAll("#q")[0].Input("2")
	env.Clock().Advance(999 * time.Millisecond)
	if len(saved) != 0 {
		t.Fatalf("saved before the delay = %v, want none", saved)
	}
	env.Clock().Advance(time.Millisecond)
	if want := []string{"b=2"}; !slices.Equal(saved, want) {
		t.Fatalf("saved = %v, want %v", saved, want)
	}
	env.AssertNoLeaks()
}

func TestMountAppFlagsOnMountHashModeAndFocus(t *testing.T) {
	mux := router.New(router.WithHashMode(), router.WithA11yFocus())
	mux.Handle("/", textPage("home"))
	mux.Handle("/inbox", func(ctx context.Context, rc *router.Context) h.Node {
		state := "off"
		if flags.Enabled(ctx, "beta") {
			state = "on"
		}
		return h.Main(h.ID("main"), h.T("inbox "+rc.PeekQuery("n")+" beta "+state))
	})
	var mounts []string
	a := app.New(mux,
		app.WithFlags(flags.NewStatic(map[string]bool{"beta": true}, nil)),
		app.WithOnMount(func(ctx context.Context) { mounts = append(mounts, router.From(ctx).Path(rx.Untracked())) }))

	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/index.html#/inbox?n=1"))
	dom := env.MountApp()
	wantText(t, dom, "inbox 1 beta on")
	if got := dom.FocusedID(); got != "" {
		t.Fatalf("FocusedID() after the first load = %q, want none", got)
	}
	dom.Router().Navigate("/")
	wantText(t, dom, "home")
	dom.Router().Navigate("/inbox?n=2")
	if got := dom.FocusedID(); got != "main" {
		t.Fatalf("FocusedID() after a navigation = %q, want main", got)
	}
	if want := []string{"/inbox"}; !slices.Equal(mounts, want) {
		t.Fatalf("WithOnMount runs = %v, want %v", mounts, want)
	}
	env.AssertNoLeaks()
}

// Two mounts in one Env are two tabs: they share the Env's fakes and nothing else.
func TestMountAppTwiceIsIsolated(t *testing.T) {
	mux := router.New()
	mux.Handle("/", textPage("home"))
	mux.Handle("/next", textPage("next"))
	env := testkit.New(t, testkit.WithApp(app.New(mux)))
	first, second := env.MountApp(), env.MountApp()
	first.Router().Navigate("/next")
	wantText(t, first, "next")
	wantText(t, second, "home")
	env.AssertNoLeaks()
}

// HydrateSSR binds the same context as MountApp. It used to leave out the
// feature flags, so a page that reads one did not match its own server HTML.
func TestHydrateSSRBindsFlags(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		if flags.Enabled(ctx, "beta") {
			return h.Main(h.T("beta"))
		}
		return h.P(h.T("stable"))
	})
	a := app.New(mux, app.WithFlags(flags.NewStatic(map[string]bool{"beta": true}, nil)))
	dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/", nil)
	if len(warns) != 0 {
		t.Fatalf("hydration mismatches:\n%s", strings.Join(warns, "\n"))
	}
	wantText(t, dom, "beta")
	if got := dom.Router().Path(rx.Untracked()); got != "/" {
		t.Fatalf("Router().Path = %q, want /", got)
	}
}

type mountAppRunner struct{ closed int }

type mountAppRunnerKey struct{}

func (r *mountAppRunner) BindRuntime(ctx context.Context) context.Context {
	return context.WithValue(ctx, mountAppRunnerKey{}, r)
}
func (r *mountAppRunner) ServeWorker(context.Context) error { return nil }
func (r *mountAppRunner) Close() error                      { r.closed++; return nil }

// The parallel runner is bound before the page renders and closed with the app.
func TestMountAppParallelRunnerLifetime(t *testing.T) {
	runner := &mountAppRunner{}
	var bound bool
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		bound = ctx.Value(mountAppRunnerKey{}) == runner
		return h.P(h.T("home"))
	})
	env := testkit.New(t, testkit.WithApp(app.New(mux, app.WithParallel(runner))))
	env.MountApp()
	if !bound || runner.closed != 0 {
		t.Fatalf("after mount: bound = %v, closed = %d, want true and 0", bound, runner.closed)
	}
	env.AssertNoLeaks()
	if runner.closed != 1 {
		t.Fatalf("Close calls after disposal = %d, want 1", runner.closed)
	}
}
