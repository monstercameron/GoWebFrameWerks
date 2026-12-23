//go:build !js || !wasm

package testkit_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// The client resolves an h.Portal target with document.querySelector
// (app/app_globals_wasm.go jsGlobals.query, called from app/dom_flow_wasm.go
// mountPortal), so descendant and child combinators select the first matching
// element. The testkit matcher supports the same over its simple compounds.
func TestBugfixIssue22PortalDescendantAndChildCombinators(t *testing.T) {
	cases := []struct {
		name     string
		selector string
		wantSlot string
	}{
		{"descendant", "#host .slot", "in portal"},
		{"child", "#host > .slot", "in portal"},
		{"descendant from tag", "main .slot", "in portal"},
		{"descendant with compound ancestor", "main#page .host .slot", "in portal"},
		// .deep is a grandchild of #host, so the child combinator finds no match
		// and the portal falls back to body, outside the slot.
		{"child skips grandchild and falls back", "#host > .deep", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Main(
					h.Attr("id", "page"),
					h.Div(
						h.TestID("host"),
						h.Attr("id", "host"),
						h.Attr("class", "host"),
						h.Div(h.TestID("slot"), h.Attr("class", "slot"),
							h.Div(h.Attr("class", "deep"))),
					),
					h.Portal(tc.selector, func(context.Context) h.Node {
						return h.P(h.TestID("portaled"), h.T("in portal"))
					}),
				)
			})
			if got := dom.ByTestID("slot").Text(); got != tc.wantSlot {
				t.Errorf("slot text got %q, want %q", got, tc.wantSlot)
			}
			if !dom.ByTestID("portaled").Exists() {
				t.Errorf("portal content not rendered anywhere")
			}
		})
	}
}

// recordingTB keeps the failures a testkit call reports, so a test can assert
// that an unsupported selector fails loudly.
type recordingTB struct {
	testing.TB
	errs []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

// An unsupported selector would match nothing, so the portal would render into
// the root with no signal. testkit reports it as a test error instead.
func TestBugfixIssue22PortalUnsupportedSelectorFails(t *testing.T) {
	cases := []struct {
		name     string
		selector string
	}{
		{"pseudo-class", ".slot:hover"},
		{"adjacent sibling", "#host + .slot"},
		{"general sibling", "#host ~ .slot"},
		{"unknown attribute operator", `[data-x!="a"]`},
		{"dangling child combinator", "#host >"},
		{"empty comma part", "#host,"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recordingTB{TB: t}
			dom := testkit.Mount(rec, func(context.Context) h.Node {
				return h.Main(
					h.Div(h.Attr("id", "host"), h.Div(h.Attr("class", "slot"), h.T("host:"))),
					h.Portal(tc.selector, func(context.Context) h.Node {
						return h.P(h.TestID("portaled"), h.T("in portal"))
					}),
				)
			})
			if len(rec.errs) != 1 {
				t.Fatalf("testkit errors for selector %q: got %d (%q), want 1", tc.selector, len(rec.errs), rec.errs)
			}
			if !dom.ByTestID("portaled").Exists() {
				t.Errorf("portal content not rendered anywhere")
			}
		})
	}
}
