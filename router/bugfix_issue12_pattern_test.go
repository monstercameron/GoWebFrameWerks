//go:build !js || !wasm

package router

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// TestBugfixIssue12PatternReachability pins which spellings reach patterns that
// look unreachable at first glance. Plain "/index.html" and "?"/"#" in a request
// never reach a literal, because normalisation or the query split removes them,
// but the same literal is reachable through its percent-encoded spelling since
// literals are compared after per-segment decoding. The patterns stay accepted.
func TestBugfixIssue12PatternReachability(t *testing.T) {
	cases := []struct {
		name      string
		pattern   string
		url       string
		wantMatch bool
	}{
		{name: "index.html literal via encoded dot", pattern: "/index.html", url: "/index%2Ehtml", wantMatch: true},
		{name: "index.html literal via plain spelling is folded to root", pattern: "/index.html", url: "/index.html", wantMatch: false},
		{name: "upper INDEX.HTML via encoded dot", pattern: "/INDEX.HTML", url: "/INDEX%2EHTML", wantMatch: true},
		{name: "upper INDEX.HTML via plain spelling is folded to root", pattern: "/INDEX.HTML", url: "/INDEX.HTML", wantMatch: false},
		{name: "nested index.html literal via encoded dot", pattern: "/a/index.html", url: "/a/index%2Ehtml", wantMatch: true},
		{name: "nested index.html literal via plain spelling is folded", pattern: "/a/index.html", url: "/a/index.html", wantMatch: false},
		{name: "middle index.html literal matches plainly", pattern: "/index.html/x", url: "/index.html/x", wantMatch: true},
		{name: "question mark literal via encoded question mark", pattern: "/a?b", url: "/a%3Fb", wantMatch: true},
		{name: "question mark literal via raw question mark is a query", pattern: "/a?b", url: "/a?b", wantMatch: false},
		{name: "hash literal via encoded hash", pattern: "/a#b", url: "/a%23b", wantMatch: true},
		{name: "hash literal via raw hash is a fragment", pattern: "/a#b", url: "/a#b", wantMatch: false},
		{name: "percent-encoded question mark in pattern", pattern: "/a%3Fb", url: "/a%3Fb", wantMatch: true},
		{name: "percent-encoded hash in pattern", pattern: "/a%23b", url: "/a%23b", wantMatch: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			m.Handle(tc.pattern, func(_ context.Context, _ *Context) h.Node {
				return h.T("hit")
			})
			res, err := m.Resolve(context.Background(), tc.url)
			if err != nil {
				t.Fatalf("Resolve(%q) err: %v", tc.url, err)
			}
			if got := !res.NotFound; got != tc.wantMatch {
				t.Fatalf("pattern %q url %q matched=%v, want %v", tc.pattern, tc.url, got, tc.wantMatch)
			}
		})
	}
}
