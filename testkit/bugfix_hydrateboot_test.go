//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBugfixHydrateBootBindsI18nBundle uses a reactive read (BindText over
// i18n.BindT) because static h.T(i18n.T(...)) text is never re-evaluated on
// hydration and cannot observe a missing bundle.
func TestBugfixHydrateBootBindsI18nBundle(t *testing.T) {
	newApp := func() *app.App {
		bundle := i18n.NewBundle("en")
		bundle.AddMessages("en", map[string]string{"greet": "Hello"})
		bundle.AddMessages("fr", map[string]string{"greet": "Bonjour"})
		mux := router.New()
		mux.Handle("/{locale}/p", func(ctx context.Context, _ *router.Context) h.Node {
			return h.Span(h.TestID("greet"), h.BindText(i18n.BindT(ctx, "greet")))
		})
		return app.New(mux, app.WithBuildHash("bugfix-hydrateboot-i18n"), app.WithI18n(i18n.Config{
			DefaultLocale: "en",
			Supported:     []string{"en", "fr"},
			Bundle:        bundle,
		}))
	}
	tests := []struct {
		name string
		opts []testkit.Option
		path string
		want string
	}{
		{name: "boot locale fr", path: "/fr/p", want: "Bonjour"},
		{name: "boot locale wins over env locale", opts: []testkit.Option{testkit.WithLocale("en")}, path: "/fr/p", want: "Bonjour"},
		{name: "default locale en", path: "/en/p", want: "Hello"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t, append([]testkit.Option{testkit.WithApp(newApp())}, tc.opts...)...)
			dom := env.HydrateSSR(tc.path)
			if got := dom.ByTestID("greet").Text(); got != tc.want {
				t.Errorf("hydrated greeting got %q, want %q", got, tc.want)
			}
			env.AssertNoLeaks()
		})
	}
}
