//go:build !js || !wasm

package restaurant

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestScreenPanicShowsRecoveryScreen checks that a panic while a screen renders
// gives the message and the way back to the floor, not a blank page.
func TestScreenPanicShowsRecoveryScreen(t *testing.T) {
	tests := []struct {
		name string
		page func(context.Context, *router.Context) h.Node
		want string
	}{
		{"panic in the screen", func(context.Context, *router.Context) h.Node { panic("boom") }, "This screen ran into a problem"},
		{"healthy screen", func(context.Context, *router.Context) h.Node { return h.P(h.T("all good")) }, "all good"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/x", safe(tc.page))
			a := app.New(mux, app.WithI18n(i18n.Config{DefaultLocale: "en", Supported: Locales, Bundle: NewBundle()}))
			env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/x"))
			html := env.RenderSSR("/x").HTML
			if !strings.Contains(html, tc.want) {
				t.Errorf("page got %q, want it to contain %q", html, tc.want)
			}
			if tc.name == "panic in the screen" && !strings.Contains(html, `href="/floor"`) {
				t.Errorf("recovery screen has no way back to the floor: %q", html)
			}
		})
	}
}
