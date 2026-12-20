//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// bugfixProvideNavState is an app-scoped value built by WithProvideFactory.
type bugfixProvideNavState struct{ label string }

// TestBugfixProvideFactoryInAppNavigation covers in-app navigation in an app
// whose values come from app.WithProvideFactory: the destination page must
// resolve the provided key instead of panicking with FW-RX-NO-OWNER.
func TestBugfixProvideFactoryInAppNavigation(t *testing.T) {
	key := rx.NewKey[*bugfixProvideNavState]()

	var seen string
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Button(h.T("go"), h.Click(func() {
			router.From(ctx).Navigate("/next")
		}))
	})
	mux.Handle("/next", func(ctx context.Context, _ *router.Context) h.Node {
		st := rx.MustUse(ctx, key)
		seen = st.label
		return h.P(h.T("arrived " + st.label))
	})

	a := app.New(mux, app.WithProvideFactory(key, func(context.Context) *bugfixProvideNavState {
		return &bugfixProvideNavState{label: "ok"}
	}))
	env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/"))
	dom := env.HydrateSSR("/")
	dom.ByRole("button", "go").Click()
	if seen != "ok" {
		t.Fatalf("destination read provided label: got %q, want %q", seen, "ok")
	}
}
