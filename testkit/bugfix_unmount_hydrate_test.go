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

// TestBugfixHydratedElementRunsOnUnmount checks that an element adopted from SSR
// hydration runs its h.OnUnmount hook once when its h.If branch is removed, the
// same as an element the client mounted. The testkit hydrator used to drop
// UnmountHook items, so the hook never ran for adopted elements.
func TestBugfixHydratedElementRunsOnUnmount(t *testing.T) {
	runs := 0
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		show := rx.New(true)
		return h.Div(
			h.If(show.Get, func(context.Context) h.Node {
				return h.Span(h.TestID("gone"), h.OnUnmount(func(*h.ElRef) { runs++ }), h.T("x"))
			}),
			h.Button(h.TestID("hide"), h.T("Hide"), h.OnClick(func(h.Event) { show.Set(false) })),
		)
	})
	env := testkit.New(t, testkit.WithApp(app.New(mux)), testkit.InitialURL("/"))
	dom := env.HydrateSSR("/")
	env.Flush()
	if runs != 0 {
		t.Fatalf("unmount runs after hydration got %d, want 0", runs)
	}
	dom.ByTestID("hide").Click()
	env.Flush()
	if runs != 1 {
		t.Fatalf("unmount runs after removing the hydrated branch got %d, want 1", runs)
	}
}
