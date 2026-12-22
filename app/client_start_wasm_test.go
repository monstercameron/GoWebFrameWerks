//go:build js && wasm

package app

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// MountContext runs the client start it shares with testkit's MountApp: locale
// and setup reach the children of h.If, a guard redirect picks the first page,
// and a navigation disposes the old page and replaces it.
// TestMountAppMatchesBrowserSequence in testkit expects the same log.
func TestClientStartSequenceInBrowser(t *testing.T) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	env.body.appendChild(rootEl)
	env.win.Get("location").Set("pathname", "/old/index.html")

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

	mounted := make(chan *router.Context, 1)
	a := New(mux,
		WithI18n(i18n.Config{DefaultLocale: "de"}),
		WithSetup(func(ctx context.Context) context.Context {
			return rx.Provide(ctx, store, "store-"+i18n.Locale(ctx)(rx.Untracked()))
		}),
		WithOnMount(func(ctx context.Context) {
			log = append(log, "mounted")
			mounted <- router.From(ctx)
		}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.MountContext(ctx, "#app") }()

	var rc *router.Context
	select {
	case rc = <-mounted:
	case err := <-done:
		t.Fatalf("MountContext returned before mounting: %v", err)
	}
	if got := rc.Path(rx.Untracked()); got != "/new" {
		t.Fatalf("path after the redirect = %q, want /new", got)
	}
	rc.Navigate("/next")
	if got := jsString(rootEl.jsVal.Get("textContent")); got != "next" {
		t.Fatalf("text after navigation = %q, want next", got)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("MountContext: %v", err)
	}
	want := []string{
		"render new", "effect new", "child new de store-de", "mounted",
		"render next", "effect next", "dispose new", "child next de store-de", "dispose next",
	}
	if !slices.Equal(log, want) {
		t.Fatalf("log =\n%q\nwant\n%q", log, want)
	}
}
