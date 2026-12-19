//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// bugfixRawTextCases lists RAWTEXT element bodies. SSR (app/ssr.go:380
// writeSafeRAWTEXT) emits them without entity escaping and only neutralises
// a closing-tag breakout; testkit HTML() must match that byte-for-byte.
var bugfixRawTextCases = []struct {
	name string
	node func(text string) h.Node
	text string
	want string
}{
	{"style-combinators", func(s string) h.Node { return h.Style(h.T(s)) }, "a>b{}", "<style>a>b{}</style>"},
	{"script-comparison", func(s string) h.Node { return h.Script(h.T(s)) }, "if(a<b&&c>d){}", "<script>if(a<b&&c>d){}</script>"},
	{"script-breakout", func(s string) h.Node { return h.Script(h.T(s)) }, "x</script><b>", `<script>x<\/script><b></script>`},
}

func TestBugfixIssue22RawTextHTMLMatchesSSR(t *testing.T) {
	for _, tc := range bugfixRawTextCases {
		t.Run(tc.name, func(t *testing.T) {
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Div(tc.node(tc.text))
			})
			got := dom.HTML()
			if want := "<div>" + tc.want + "</div>"; got != want {
				t.Errorf("testkit HTML got %q, want %q", got, want)
			}

			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node {
				return h.Div(tc.node(tc.text))
			})
			a := app.New(mux, app.WithBuildHash("bugfix-issue22-rawtext"))
			env := testkit.New(t, testkit.WithApp(a))
			ssr := env.RenderSSR("/")
			if !strings.Contains(ssr.HTML, "<div>"+tc.want+"</div>") {
				t.Errorf("SSR HTML got %q, want it to contain %q", ssr.HTML, "<div>"+tc.want+"</div>")
			}
		})
	}
}
