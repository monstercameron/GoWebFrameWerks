//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// The client portals into the first element matching any CSS selector
// (app/app_globals_wasm.go jsGlobals.query via app/dom_flow_wasm.go mountPortal)
// and falls back to document.body when nothing matches. The testkit stand-in
// for body is the TestDOM root.
func TestBugfixIssue22PortalResolvesSelectorsLikeClient(t *testing.T) {
	cases := []struct {
		name     string
		selector string
		wantHost string
	}{
		{"class", ".mr", "host:in portal"},
		{"id", "#host", "host:in portal"},
		{"tag and class", "div.mr", "host:in portal"},
		{"body", "body", "host:"},
		{"missing target falls back to body", "#nope", "host:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Main(
					h.Div(h.TestID("host"), h.Attr("id", "host"), h.Attr("class", "mr"), h.T("host:")),
					h.Portal(tc.selector, func(context.Context) h.Node {
						return h.P(h.TestID("portaled"), h.T("in portal"))
					}),
				)
			})
			if got := dom.ByTestID("host").Text(); got != tc.wantHost {
				t.Errorf("host text got %q, want %q", got, tc.wantHost)
			}
			if !dom.ByTestID("portaled").Exists() {
				t.Errorf("portal content not rendered anywhere")
			}
		})
	}
}
